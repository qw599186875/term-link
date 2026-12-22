// Package keysx 托管 SSH 密钥: 生成/导入/删除/公钥部署。
package keysx

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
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
	if err := unmarshalMeta(data, &m.keys); err != nil {
		return err
	}
	// 旧 keys.json 无 sortOrder: 按原列表展示顺序(名称升序)补齐连续序号并落盘迁移。
	if m.normalizeOrderLocked() {
		if err := m.save(); err != nil {
			slog.Warn("keysx: 迁移密钥顺序落盘失败", "err", err)
		} else {
			slog.Info("keysx: 已迁移密钥顺序", "count", len(m.keys))
		}
	}
	return nil
}

// normalizeOrderLocked 迁移旧数据并保证顺序连续:
// 已带 sortOrder 的条目按字段升序在前, 缺失(0)的旧条目按名称升序(原展示顺序)排在其后, 统一写为 1..N。
func (m *Manager) normalizeOrderLocked() bool {
	if len(m.keys) == 0 {
		return false
	}
	valid := true
	for i := range m.keys {
		if m.keys[i].SortOrder != uint32(i+1) {
			valid = false
			break
		}
	}
	if valid {
		return false
	}
	slices.SortStableFunc(m.keys, func(a, b model.KeyMeta) int {
		switch {
		case a.SortOrder == 0 && b.SortOrder == 0:
			return strings.Compare(a.Name, b.Name)
		case a.SortOrder == 0:
			return 1
		case b.SortOrder == 0:
			return -1
		default:
			return int(a.SortOrder) - int(b.SortOrder)
		}
	})
	for i := range m.keys {
		m.keys[i].SortOrder = uint32(i + 1)
	}
	return true
}

// nextSortOrder 返回追加到末尾时应写入的序号(调用方已持有 m.mu)。
func (m *Manager) nextSortOrder() uint32 {
	var max uint32
	for _, k := range m.keys {
		if k.SortOrder > max {
			max = k.SortOrder
		}
	}
	return max + 1
}

func (m *Manager) save() error {
	data, err := marshalMeta(m.keys)
	if err != nil {
		return err
	}
	return atomicWrite(m.metaFile, data)
}

// List 返回密钥元数据(过滤密钥文件丢失项, 按用户排序展示)。
func (m *Manager) List() []model.KeyMeta {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.KeyMeta, 0, len(m.keys))
	for _, k := range m.keys {
		name := k.Filename
		if k.PublicOnly {
			name += ".pub"
		}
		if _, err := os.Stat(filepath.Join(m.dir, name)); err == nil {
			out = append(out, k)
		}
	}
	return out
}

// Reorder 按给定 id 顺序重排密钥并写入连续的 sortOrder(1..N)。
// 未出现在 ids 中的密钥保持原相对顺序排在末尾; 未知 id 与重复 id 忽略。
func (m *Manager) Reorder(ids []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	order := make(map[string]int, len(ids))
	for i, id := range ids {
		if _, exists := order[id]; !exists {
			order[id] = i
		}
	}
	slices.SortStableFunc(m.keys, func(a, b model.KeyMeta) int {
		ia, oka := order[a.ID]
		ib, okb := order[b.ID]
		switch {
		case oka && okb:
			return ia - ib
		case oka:
			return -1
		case okb:
			return 1
		default:
			return 0
		}
	})
	for i := range m.keys {
		m.keys[i].SortOrder = uint32(i + 1)
	}
	if err := m.save(); err != nil {
		slog.Error("keysx: 保存密钥顺序失败", "err", err)
		return err
	}
	slog.Info("keysx: 密钥顺序已保存", "count", len(m.keys))
	return nil
}

// Generate 生成密钥对并写入。
func (m *Manager) Generate(req model.KeyGenerateRequest) (*model.KeyMeta, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var privPEM, pubKey []byte
	var fingerprint, keyType string
	var bits uint32
	var rawKey any
	var err error
	switch req.KeyType {
	case model.KeyEd25519:
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		rawKey = priv
		sshPub, err := ssh.NewPublicKey(pub)
		if err != nil {
			return nil, err
		}
		pubKey = ssh.MarshalAuthorizedKey(sshPub)
		fingerprint = ssh.FingerprintSHA256(sshPub)
		keyType = model.KeyEd25519
		bits = 256
	case model.KeyRSA:
		if req.Bits < 2048 {
			req.Bits = 3072
		}
		key, err := rsa.GenerateKey(rand.Reader, int(req.Bits))
		if err != nil {
			return nil, err
		}
		rawKey = key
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
	// 支持口令加密私钥(OpenSSH 格式)并写入注释。
	var block *pem.Block
	if req.Passphrase != "" {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(rawKey, req.Comment, []byte(req.Passphrase))
	} else {
		block, err = ssh.MarshalPrivateKey(rawKey, req.Comment)
	}
	if err != nil {
		return nil, fmt.Errorf("keysx: 编码私钥失败: %w", err)
	}
	privPEM = pem.EncodeToMemory(block)
	if strings.TrimSpace(req.Comment) != "" {
		pubKey = []byte(strings.TrimSpace(string(pubKey)) + " " + strings.TrimSpace(req.Comment) + "\n")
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
		Filename:    m.uniqueFilename(req.Name, ".pem"),
		CreatedAt:   nowUnix(),
		UpdatedAt:   nowUnix(),
		SortOrder:   m.nextSortOrder(),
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

// uniqueFilename 生成不冲突的密钥文件名(调用方已持有 m.mu)。
func (m *Manager) uniqueFilename(name, ext string) string {
	base := sanitize(name)
	if ext == ".pem" {
		cand := base + ".pem"
		exists := func(c string) bool {
			for _, k := range m.keys {
				if k.Filename == c {
					return true
				}
			}
			_, err := os.Stat(filepath.Join(m.dir, c))
			return err == nil
		}
		if !exists(cand) {
			return cand
		}
		for i := 2; i < 1000; i++ {
			c := base + "_" + fmt.Sprintf("%d", i) + ".pem"
			if !exists(c) {
				return c
			}
		}
		return base + "_" + fmt.Sprintf("%d", time.Now().UnixNano()) + ".pem"
	}
	return base + ext
}

// Import 导入 PEM/OpenSSH 私钥(兼容旧调用)。
func (m *Manager) Import(name, content string) (*model.KeyMeta, error) {
	return m.ImportWithOptions(model.KeyImportRequest{Name: name, Content: content})
}

// ImportWithOptions 导入私钥(支持口令与注释)或公钥文本(仅公钥)。
func (m *Manager) ImportWithOptions(req model.KeyImportRequest) (*model.KeyMeta, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return nil, errors.New("密钥内容不能为空")
	}
	comment := strings.TrimSpace(req.Comment)
	if strings.Contains(content, "-----BEGIN") {
		var signer ssh.Signer
		var err error
		if req.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(content), []byte(req.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(content))
		}
		if err != nil {
			if _, ok := err.(*ssh.PassphraseMissingError); ok {
				return nil, errors.New("私钥已加密, 请输入正确的私钥口令")
			}
			return nil, fmt.Errorf("keysx: 私钥解析失败: %w", err)
		}
		sshPub := signer.PublicKey()
		pub := ssh.MarshalAuthorizedKey(sshPub)
		line := strings.TrimSpace(string(pub))
		if comment != "" {
			line += " " + comment
		}
		meta := model.KeyMeta{
			ID:          newUUID(),
			Name:        req.Name,
			KeyType:     sshPub.Type(),
			Bits:        keyBits(sshPub),
			Comment:     comment,
			Fingerprint: ssh.FingerprintSHA256(sshPub),
			PublicKey:   line,
			Filename:    m.uniqueFilename(req.Name, ".pem"),
			CreatedAt:   nowUnix(),
			UpdatedAt:   nowUnix(),
			SortOrder:   m.nextSortOrder(),
		}
		if err := os.WriteFile(filepath.Join(m.dir, meta.Filename), []byte(content+"\n"), 0o600); err != nil {
			return nil, err
		}
		_ = os.WriteFile(filepath.Join(m.dir, meta.Filename+".pub"), []byte(line+"\n"), 0o644)
		m.keys = append(m.keys, meta)
		if err := m.save(); err != nil {
			return nil, err
		}
		return &meta, nil
	}
	// 尝试按公钥文本解析(可多行, 取第一条)
	pub, cmt, _, _, err := ssh.ParseAuthorizedKey([]byte(content))
	if err != nil {
		return nil, fmt.Errorf("keysx: 无法识别的密钥内容(需为 PEM/OpenSSH 私钥或 authorized_keys 公钥): %w", err)
	}
	if comment == "" {
		comment = strings.TrimSpace(cmt)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
	if comment != "" {
		line += " " + comment
	}
	meta := model.KeyMeta{
		ID:          newUUID(),
		Name:        req.Name,
		KeyType:     pub.Type(),
		Bits:        keyBits(pub),
		Comment:     comment,
		Fingerprint: ssh.FingerprintSHA256(pub),
		PublicKey:   line,
		Filename:    m.uniqueFilename(req.Name, ".pubonly"),
		CreatedAt:   nowUnix(),
		UpdatedAt:   nowUnix(),
		PublicOnly:  true,
		SortOrder:   m.nextSortOrder(),
	}
	// 仅公钥: 保存 .pubonly.pub 文件作为存在性校验
	if err := os.WriteFile(filepath.Join(m.dir, meta.Filename+".pub"), []byte(line+"\n"), 0o644); err != nil {
		return nil, err
	}
	m.keys = append(m.keys, meta)
	if err := m.save(); err != nil {
		return nil, err
	}
	return &meta, nil
}

func keyBits(pub ssh.PublicKey) uint32 {
	switch pub.Type() {
	case ssh.KeyAlgoED25519:
		return 256
	case ssh.KeyAlgoRSA:
		if cp, ok := pub.(ssh.CryptoPublicKey); ok {
			if k, ok := cp.CryptoPublicKey().(interface{ Size() int }); ok {
				return uint32(k.Size() * 8)
			}
		}
	}
	return 0
}

// UpdateMeta 更新名称与注释(不改动密钥文件与指针)。
func (m *Manager) UpdateMeta(id, name, comment string) (*model.KeyMeta, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.find(id)
	if k == nil {
		return nil, errors.New("keysx: 密钥不存在")
	}
	if strings.TrimSpace(name) != "" {
		k.Name = strings.TrimSpace(name)
	}
	k.Comment = strings.TrimSpace(comment)
	// 同步公钥行末尾注释(仅替换注释部分, 不破坏 type base64)
	fields := strings.Fields(k.PublicKey)
	if len(fields) >= 2 {
		base := fields[0] + " " + fields[1]
		if k.Comment != "" {
			k.PublicKey = base + " " + k.Comment
		} else {
			k.PublicKey = base
		}
	}
	k.UpdatedAt = nowUnix()
	_ = os.WriteFile(filepath.Join(m.dir, k.Filename+".pub"), []byte(k.PublicKey+"\n"), 0o644)
	if err := m.save(); err != nil {
		return nil, err
	}
	out := *k
	return &out, nil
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
			// 删除后重新编号, 保持 sortOrder 连续。
			for j := range m.keys {
				m.keys[j].SortOrder = uint32(j + 1)
			}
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
	if k.PublicOnly {
		return "", errors.New("该条目仅包含公钥, 没有托管私钥")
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
