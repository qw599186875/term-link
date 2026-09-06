// Package crypto 实现主密码锁与凭据字段加密。
// 算法与旧版 TermLink 完全兼容以便解密存量数据：
//   - 密钥派生 PBKDF2-HMAC-SHA256, 600_000 次迭代, 32B 盐(base64 存), 输出 32B
//   - 字段加密 AES-256-GCM, 12B 随机 nonce, 密文格式 base64(nonce||ciphertext)
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"

	"golang.org/x/crypto/pbkdf2"
)

// 与旧版一致的常量。
const (
	PBKDF2Iterations = 600_000
	SaltSize         = 32
	NonceSize        = 12

	// RememberSalt 固定"密码"，用于派生记住主密码的固定密钥。
	RememberSalt = "TERMLINK_REMEMBER_SALT_V1___2024"
	// VerifyToken 校验主密码正确的明文常量。
	VerifyToken = "TERMLINK_MASTER_KEY_VERIFY_V1"
	// RememberVerify remember_token 明文前缀。
	RememberVerify = "TERMLINK_REMEMBER_VERIFY_V1_2024"
)

// Meta 主密码元数据(crypto.json)。
type Meta struct {
	Salt          string `json:"salt"`
	VerifyToken   string `json:"verifyToken"`
	Version       uint32 `json:"version"`
	Remember      bool   `json:"remember"`
	RememberToken string `json:"rememberToken,omitempty"`
	DeviceSalt    string `json:"deviceSalt,omitempty"`
	// RememberBootID 仅在「每次系统开机首次」策略下记录; 与当前 BootID 不一致即视为开机重启, 须重新输入。
	RememberBootID string `json:"rememberBootID,omitempty"`
}

// 主密码提示策略。
const (
	PolicyEveryLaunch = "every-launch" // 每次启动软件都自动解锁(默认)
	PolicyEveryBoot   = "every-boot"   // 仅在系统未重启时自动解锁
)

// NewMeta 返回初始化后的空元数据(version=1)。
func NewMeta() *Meta {
	return &Meta{Version: 1}
}

var (
	ErrLocked      = errors.New("主密码已锁定, 请先解锁")
	ErrWrongMaster = errors.New("主密码错误")
	ErrNoMaster    = errors.New("尚未设置主密码")
)

// Manager 管理内存中的主密钥(32B)。仅持有解锁态密钥。
type Manager struct {
	mu  sync.RWMutex
	key []byte // nil = 锁定
}

// NewManager 创建加密管理器。
func NewManager() *Manager {
	return &Manager{}
}

// IsUnlocked 是否已解锁。
func (m *Manager) IsUnlocked() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.key != nil
}

// Lock 锁定: 释放内存密钥。
func (m *Manager) Lock() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.key != nil {
		clear(m.key)
		m.key = nil
	}
}

// SetupMasterPassword 设置主密码并返回元数据(解锁态)。
func (m *Manager) SetupMasterPassword(password string) (*Meta, error) {
	if len(password) < 6 {
		return nil, errors.New("主密码长度至少 6 位")
	}
	salt := randomBytes(SaltSize)
	key := deriveKey([]byte(password), salt)
	defer clear(key)

	token, err := encryptAES(key, []byte(VerifyToken))
	if err != nil {
		return nil, err
	}
	meta := NewMeta()
	meta.Salt = base64.StdEncoding.EncodeToString(salt)
	meta.VerifyToken = token
	meta.Version = 1
	meta.Remember = false

	m.mu.Lock()
	m.key = append([]byte(nil), key...)
	m.mu.Unlock()
	return meta, nil
}

// Unlock 使用主密码解锁。
func (m *Manager) Unlock(password string, meta *Meta) error {
	key, err := metaKey(password, meta)
	if err != nil {
		return err
	}
	defer clear(key)
	plain, err := decryptAES(key, meta.VerifyToken)
	if err != nil || string(plain) != VerifyToken {
		return ErrWrongMaster
	}
	m.mu.Lock()
	if m.key != nil {
		clear(m.key)
	}
	m.key = key
	m.key = append([]byte(nil), key...)
	m.mu.Unlock()
	return nil
}

// VerifyPassword 仅校验密码是否正确(不解锁、不改状态)。
func (m *Manager) VerifyPassword(password string, meta *Meta) (bool, error) {
	key, err := metaKey(password, meta)
	if err != nil {
		return false, err
	}
	defer clear(key)
	plain, err := decryptAES(key, meta.VerifyToken)
	if err != nil {
		return false, nil // 密文损坏按校验失败处理, 不视为内部错误
	}
	return string(plain) == VerifyToken, nil
}

// RememberPassword 记住主密码(使用固定盐派生的密钥加密)。
// policy 决定是否同步记录当前 bootID 以支持「每次开机首次」策略。
func (m *Manager) RememberPassword(password string, meta *Meta, policy string) error {
	// 先校验主密码正确。
	ok, err := m.VerifyPassword(password, meta)
	if err != nil || !ok {
		return ErrWrongMaster
	}
	deviceSalt := meta.DeviceSalt
	if deviceSalt == "" {
		deviceSalt = base64.StdEncoding.EncodeToString(randomBytes(SaltSize))
	}
	devSalt, err := base64.StdEncoding.DecodeString(deviceSalt)
	if err != nil {
		return err
	}
	key := deriveKey([]byte(RememberSalt), devSalt)
	defer clear(key)

	payload := append([]byte(RememberVerify), []byte(password)...)
	token, err := encryptAES(key, payload)
	if err != nil {
		return err
	}
	meta.DeviceSalt = deviceSalt
	meta.RememberToken = token
	meta.Remember = true
	if policy == PolicyEveryBoot {
		meta.RememberBootID = BootID()
	} else {
		meta.RememberBootID = ""
	}
	return nil
}

// ForgetPassword 清除记住状态。
func (m *Manager) ForgetPassword(meta *Meta) {
	meta.Remember = false
	meta.RememberToken = ""
	meta.DeviceSalt = ""
}

// IsRemembered meta 是否记住了主密码。
func (m *Manager) IsRemembered(meta *Meta) bool {
	return meta != nil && meta.Remember && meta.RememberToken != ""
}

// AutoUnlock 用记住的 token 自动解锁。
// policy 决定是否校验 RememberBootID 与当前 bootID 一致: 不一致视为系统已重启, 自动清除记住并返回错误。
func (m *Manager) AutoUnlock(meta *Meta, policy string) error {
	if !m.IsRemembered(meta) {
		return ErrNoMaster
	}
	if policy == PolicyEveryBoot {
		if meta.RememberBootID == "" || meta.RememberBootID != BootID() {
			// 系统重启过或未记录, 清掉记住凭据并要求手动输入
			m.ForgetPassword(meta)
			return ErrNoMaster
		}
	}
	devSalt, err := base64.StdEncoding.DecodeString(meta.DeviceSalt)
	if err != nil {
		return err
	}
	key := deriveKey([]byte(RememberSalt), devSalt)
	defer clear(key)
	plain, err := decryptAES(key, meta.RememberToken)
	if err != nil {
		return err
	}
	prefixLen := len(RememberVerify)
	if len(plain) <= prefixLen || string(plain[:prefixLen]) != RememberVerify {
		return errors.New("记住的凭据无效")
	}
	masterPwd := string(plain[prefixLen:])
	return m.Unlock(masterPwd, meta)
}

// EncryptField 加密一个敏感字段(空串原样返回; 未解锁报错)。
func (m *Manager) EncryptField(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	m.mu.RLock()
	key := append([]byte(nil), m.key...)
	m.mu.RUnlock()
	if key == nil {
		return "", ErrLocked
	}
	defer clear(key)
	out, err := encryptAES(key, []byte(plain))
	if err != nil {
		return "", err
	}
	return out, nil
}

// DecryptField 解密一个敏感字段(空串原样返回; 未解锁报错)。
func (m *Manager) DecryptField(cipherText string) (string, error) {
	if cipherText == "" {
		return "", nil
	}
	m.mu.RLock()
	key := append([]byte(nil), m.key...)
	m.mu.RUnlock()
	if key == nil {
		return "", ErrLocked
	}
	defer clear(key)
	plain, err := decryptAES(key, cipherText)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// ---- 内部工具 ----

func metaKey(password string, meta *Meta) ([]byte, error) {
	if meta == nil || meta.Salt == "" {
		return nil, ErrNoMaster
	}
	salt, err := base64.StdEncoding.DecodeString(meta.Salt)
	if err != nil {
		return nil, fmt.Errorf("crypto: 无效 salt: %w", err)
	}
	return deriveKey([]byte(password), salt), nil
}

func deriveKey(password, salt []byte) []byte {
	return pbkdf2.Key(password, salt, PBKDF2Iterations, 32, sha256.New)
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand 失败属致命环境问题
	}
	return b
}

func encryptAES(key, plain []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := randomBytes(NonceSize)
	out := gcm.Seal(nil, nonce, plain, nil)
	return base64.StdEncoding.EncodeToString(append(nonce, out...)), nil
}

func decryptAES(key []byte, data string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, err
	}
	if len(raw) < NonceSize+16 {
		return nil, errors.New("crypto: 密文长度不足")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce, cipherText := raw[:NonceSize], raw[NonceSize:]
	plain, err := gcm.Open(nil, nonce, cipherText, nil)
	if err != nil {
		return nil, err
	}
	return plain, nil
}
