// Package keysx 托管 SSH 密钥: 生成/导入/删除/公钥部署。
package keysx

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"termlink/backend/model"
)

// Manager 密钥管理器。密钥与 keys.json 固定存放于 <configDir>/keys。
type Manager struct {
	mu       sync.Mutex
	dir      string
	metaFile string
	// knownHostsPath 用于公钥部署时的服务端主机校验, 与 SSH 连接共用同一份 known_hosts。
	knownHostsPath string
	keys           []model.KeyMeta
}

// NewManager 创建管理器并加载元数据。
func NewManager(configDir, knownHostsPath string) (*Manager, error) {
	dir := filepath.Join(configDir, "keys")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	m := &Manager{dir: dir, metaFile: filepath.Join(dir, "keys.json"), knownHostsPath: knownHostsPath}
	if err := m.load(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) load() error {
	m.keys = nil
	data, err := os.ReadFile(m.metaFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	// 兼容 "[]" 与对象包装
	return unmarshalMeta(data, &m.keys)
}

func (m *Manager) save() error {
	data, err := marshalMeta(m.keys)
	if err != nil {
		return err
	}
	return atomicWrite(m.metaFile, data)
}

// List 返回密钥元数据(过滤私钥文件丢失项)。
func (m *Manager) List() []model.KeyMeta {
	m.mu.Lock()
	defer m.mu.Unlock()
	valid := m.keys[:0]
	for _, k := range m.keys {
		if _, err := os.Stat(filepath.Join(m.dir, k.Filename)); err == nil {
			valid = append(valid, k)
		}
	}
	out := append([]model.KeyMeta(nil), valid...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Generate 生成密钥对并写入。
func (m *Manager) Generate(req model.KeyGenerateRequest) (*model.KeyMeta, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var privPEM, pubKey []byte
	var fingerprint, keyType string
	var bits uint32
	switch req.KeyType {
	case model.KeyEd25519:
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		privBytes, err := x509.MarshalPKCS8PrivateKey(priv)
		if err != nil {
			return nil, err
		}
		privPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privBytes})
		sshPub, err := ssh.NewPublicKey(pub)
		if err != nil {
			return nil, err
		}
		pubKey = ssh.MarshalAuthorizedKey(sshPub)
		fingerprint = ssh.FingerprintSHA256(sshPub)
		keyType = model.KeyEd25519
		bits = 256
	case model.KeyRSA:
		key, err := rsa.GenerateKey(rand.Reader, int(req.Bits))
		if err != nil {
			return nil, err
		}
		privPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
		sshPub, err := ssh.NewPublicKey(key.Public())
		if err != nil {
			return nil, err
		}
		pubKey = ssh.MarshalAuthorizedKey(sshPub)
		fingerprint = ssh.FingerprintSHA256(sshPub)
		keyType = model.KeyRSA
		bits = req.Bits
	default:
		return nil, errors.New("keysx: 不支持的密钥类型, 支持 ed25519/rsa")
	}
	return m.storeGenerated(req, privPEM, pubKey, fingerprint, keyType, bits)
}

func (m *Manager) storeGenerated(req model.KeyGenerateRequest, privPEM, pubKey []byte, fp, keyType string, bits uint32) (*model.KeyMeta, error) {
	meta := model.KeyMeta{
		ID:          newUUID(),
		Name:        req.Name,
		KeyType:     keyType,
		Bits:        bits,
		Comment:     req.Comment,
		Fingerprint: fp,
		PublicKey:   strings.TrimSpace(string(pubKey)),
		Filename:    sanitize(req.Name) + ".pem",
		CreatedAt:   nowUnix(),
	}
	privPath := filepath.Join(m.dir, meta.Filename)
	if err := os.WriteFile(privPath, privPEM, 0o600); err != nil {
		return nil, err
	}
	_ = os.WriteFile(filepath.Join(m.dir, meta.Filename+".pub"), pubKey, 0o644)

	m.keys = append(m.keys, meta)
	if err := m.save(); err != nil {
		return nil, err
	}
	return &meta, nil
}

// Import 导入 PEM 私钥。
func (m *Manager) Import(name, content string) (*model.KeyMeta, error) {
	signer, err := ssh.ParsePrivateKey([]byte(content))
	if err != nil {
		return nil, fmt.Errorf("keysx: 私钥解析失败: %w", err)
	}
	sshPub := signer.PublicKey()
	pub := ssh.MarshalAuthorizedKey(sshPub)
	meta := model.KeyMeta{
		ID:          newUUID(),
		Name:        name,
		KeyType:     signer.PublicKey().Type(),
		Bits:        0,
		Comment:     "",
		Fingerprint: ssh.FingerprintSHA256(sshPub),
		PublicKey:   strings.TrimSpace(string(pub)),
		Filename:    sanitize(name) + ".pem",
		CreatedAt:   nowUnix(),
	}
	if err := os.WriteFile(filepath.Join(m.dir, meta.Filename), []byte(content), 0o600); err != nil {
		return nil, err
	}
	_ = os.WriteFile(filepath.Join(m.dir, meta.Filename+".pub"), pub, 0o644)
	m.keys = append(m.keys, meta)
	if err := m.save(); err != nil {
		return nil, err
	}
	return &meta, nil
}

// Delete 删除密钥。
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, k := range m.keys {
		if k.ID == id {
			_ = os.Remove(filepath.Join(m.dir, k.Filename))
			_ = os.Remove(filepath.Join(m.dir, k.Filename+".pub"))
			m.keys = append(m.keys[:i], m.keys[i+1:]...)
			return m.save()
		}
	}
	return nil
}

func (m *Manager) find(id string) *model.KeyMeta {
	for i := range m.keys {
		if m.keys[i].ID == id {
			return &m.keys[i]
		}
	}
	return nil
}

// GetPublic 公钥内容。
func (m *Manager) GetPublic(id string) (string, error) {
	k := m.find(id)
	if k == nil {
		return "", errors.New("keysx: 密钥不存在")
	}
	return k.PublicKey, nil
}

// GetPrivate 私钥内容。
func (m *Manager) GetPrivate(id string) (string, error) {
	k := m.find(id)
	if k == nil {
		return "", errors.New("keysx: 密钥不存在")
	}
	data, err := os.ReadFile(filepath.Join(m.dir, k.Filename))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// GetPath 私钥文件路径。
func (m *Manager) GetPath(id string) (string, error) {
	k := m.find(id)
	if k == nil {
		return "", errors.New("keysx: 密钥不存在")
	}
	return filepath.Join(m.dir, k.Filename), nil
}

// Deploy 一键部署公钥到服务器 authorized_keys。
func (m *Manager) Deploy(req model.KeyDeployRequest) error {
	pub, err := m.GetPublic(req.KeyID)
	if err != nil {
		return err
	}
	// 主机密钥校验与全局设置一致: 默认跳过, 开启时要求目标主机已在 known_hosts 中。
	var hostKeyCb ssh.HostKeyCallback = ssh.InsecureIgnoreHostKey()
	if req.VerifyHostKey {
		if m.knownHostsPath == "" {
			return errors.New("keysx: known_hosts 不可用, 请先在终端连接一次并确认主机指纹")
		}
		cb, err := knownhosts.New(m.knownHostsPath)
		if err != nil {
			return fmt.Errorf("keysx: 读取 known_hosts 失败: %w", err)
		}
		hostKeyCb = cb
	}
	cfg := &ssh.ClientConfig{
		User:            req.Username,
		Auth:            []ssh.AuthMethod{ssh.Password(req.Password)},
		HostKeyCallback: hostKeyCb,
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort(req.Host, fmt.Sprintf("%d", req.Port)), cfg)
	if err != nil {
		return err
	}
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	// mkdir -p ~/.ssh 并追加公钥(幂等)
	cmd := fmt.Sprintf(`mkdir -p ~/.ssh && chmod 700 ~/.ssh && touch ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys && grep -qF %q ~/.ssh/authorized_keys || echo %q >> ~/.ssh/authorized_keys`,
		pub, pub)
	return sess.Run(cmd)
}

// --- helpers ---

func newUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	s := hex.EncodeToString(b)
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}

func nowUnix() uint64 {
	return uint64(time.Now().Unix())
}

func sanitize(name string) string {
	var sb strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	if sb.Len() == 0 {
		return "key"
	}
	return strings.ToLower(sb.String())
}

func unmarshalMeta(data []byte, out *[]model.KeyMeta) error {
	trim := strings.TrimSpace(string(data))
	if strings.HasPrefix(trim, "{") {
		var wrap struct {
			Keys []model.KeyMeta `json:"keys"`
		}
		if err := json.Unmarshal(data, &wrap); err != nil {
			return err
		}
		*out = wrap.Keys
		return nil
	}
	return json.Unmarshal(data, out)
}

func marshalMeta(keys []model.KeyMeta) ([]byte, error) {
	return json.MarshalIndent(keys, "", "  ")
}

func atomicWrite(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
