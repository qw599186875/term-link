package sshx

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// KnownHostsFile 已知主机文件在数据目录中的固定名称。
const KnownHostsFile = "known_hosts"

// HostKeyError 主机密钥校验失败(未知主机或密钥变更)。
// Changed=true 表示该主机已在 known_hosts 中但密钥不同, 属于高风险场景, 不提供一键信任。
type HostKeyError struct {
	Host        string
	Fingerprint string
	KeyType     string
	Changed     bool
	Err         error
}

func (e *HostKeyError) Error() string {
	if e.Changed {
		return fmt.Sprintf("主机 %s 的密钥已变更(%s %s), 可能存在中间人攻击, 已拒绝连接",
			e.Host, e.KeyType, e.Fingerprint)
	}
	return fmt.Sprintf("未知主机 %s(%s %s), 请在弹窗中确认指纹后信任", e.Host, e.KeyType, e.Fingerprint)
}

func (e *HostKeyError) Unwrap() error { return e.Err }

// HostKeyInfo 待确认的主机密钥信息(前端弹窗展示用)。
type HostKeyInfo struct {
	Host        string `json:"host"`
	Fingerprint string `json:"fingerprint"`
	KeyType     string `json:"keyType"`
	Changed     bool   `json:"changed"`
}

// pendingHostKey 一次待确认的未知主机密钥; 仅在用户确认后写入 known_hosts。
type pendingHostKey struct {
	info HostKeyInfo
	key  ssh.PublicKey
	addr string
}

// knownHostsPath 返回数据目录下的 known_hosts 路径。
func knownHostsPath(dataDir string) string {
	return filepath.Join(dataDir, KnownHostsFile)
}

// ensureKnownHosts 确保 known_hosts 文件存在(权限 0600), 便于 knownhosts.New 读取。
func ensureKnownHosts(path string) error {
	if path == "" {
		return errors.New("sshx: known_hosts 路径为空")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// hostKeyCallback 生成带 TOFU 支持的主机密钥校验回调。
// 未知主机: 缓存密钥供前端确认; 密钥变更: 直接拒绝且不缓存(防止一键覆盖)。
func (m *ConnManager) hostKeyCallback(connID string) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if m.knownHostsPath == "" {
			return &HostKeyError{
				Host: hostname, Fingerprint: ssh.FingerprintSHA256(key), KeyType: key.Type(),
				Err: errors.New("known_hosts 不可用"),
			}
		}
		cb, err := knownhosts.New(m.knownHostsPath)
		if err != nil {
			slog.Error("sshx: 读取 known_hosts 失败", "path", m.knownHostsPath, "err", err)
			return &HostKeyError{
				Host: hostname, Fingerprint: ssh.FingerprintSHA256(key), KeyType: key.Type(),
				Err: err,
			}
		}
		if err := cb(hostname, remote, key); err != nil {
			var ke *knownhosts.KeyError
			if errors.As(err, &ke) {
				changed := len(ke.Want) > 0
				info := HostKeyInfo{
					Host: hostname, Fingerprint: ssh.FingerprintSHA256(key),
					KeyType: key.Type(), Changed: changed,
				}
				if changed {
					m.clearPendingHostKey(connID)
					slog.Warn("sshx: 主机密钥已变更, 拒绝连接", "conn", connID, "host", hostname,
						"fingerprint", info.Fingerprint)
				} else {
					m.setPendingHostKey(connID, pendingHostKey{info: info, key: key, addr: hostname})
				}
				return &HostKeyError{
					Host: hostname, Fingerprint: info.Fingerprint, KeyType: info.KeyType,
					Changed: changed, Err: err,
				}
			}
			return err
		}
		m.clearPendingHostKey(connID)
		return nil
	}
}

func (m *ConnManager) setPendingHostKey(connID string, p pendingHostKey) {
	m.pendingMu.Lock()
	m.pending[connID] = p
	m.pendingMu.Unlock()
}

func (m *ConnManager) clearPendingHostKey(connID string) {
	m.pendingMu.Lock()
	delete(m.pending, connID)
	m.pendingMu.Unlock()
}

// PendingHostKey 返回某连接待确认的未知主机密钥; 无则返回错误。
func (m *ConnManager) PendingHostKey(connID string) (HostKeyInfo, error) {
	m.pendingMu.Lock()
	p, ok := m.pending[connID]
	m.pendingMu.Unlock()
	if !ok {
		return HostKeyInfo{}, errors.New("sshx: 没有待确认的主机密钥")
	}
	return p.info, nil
}

// TrustHostKey 将当前连接待确认的主机密钥追加到 known_hosts。
// 仅接受连接上下文中缓存的服务端密钥, 不接受前端传入的公钥内容。
func (m *ConnManager) TrustHostKey(connID string) error {
	m.pendingMu.Lock()
	p, ok := m.pending[connID]
	m.pendingMu.Unlock()
	if !ok {
		return errors.New("sshx: 没有待确认的主机密钥")
	}
	if m.knownHostsPath == "" {
		return errors.New("sshx: known_hosts 不可用")
	}
	line := knownhosts.Line([]string{p.addr}, p.key)
	m.knownHostsMu.Lock()
	defer m.knownHostsMu.Unlock()
	f, err := os.OpenFile(m.knownHostsPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("sshx: 写入 known_hosts 失败: %w", err)
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("sshx: 写入 known_hosts 失败: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("sshx: 写入 known_hosts 失败: %w", err)
	}
	m.clearPendingHostKey(connID)
	slog.Info("sshx: 已信任主机密钥", "conn", connID, "host", p.info.Host, "fingerprint", p.info.Fingerprint)
	return nil
}

// 用于测试: 让 pending 快照不依赖内部结构。
func (m *ConnManager) pendingCount() int {
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	return len(m.pending)
}
