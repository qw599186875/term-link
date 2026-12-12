package sshx

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// testRemote knownhosts 校验会读取远端地址, 测试中提供固定值。
func testRemote() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 22}
}

// testHostKey 生成一对公钥/私钥, 返回可用的 ssh.PublicKey。
func testHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成测试主机密钥失败: %v", err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("构造 ssh.PublicKey 失败: %v", err)
	}
	return key
}

// TestUnknownHostKeyPendingAndTrust 首次连接: 返回未知主机错误并缓存; 信任后校验通过。
func TestUnknownHostKeyPendingAndTrust(t *testing.T) {
	dir := t.TempDir()
	m := NewConnManager(nil, dir)
	key := testHostKey(t)
	cb := m.hostKeyCallback("conn-1")

	err := cb("example.com:22", testRemote(), key)
	var hke *HostKeyError
	if !errors.As(err, &hke) {
		t.Fatalf("应返回 HostKeyError, 实际: %v", err)
	}
	if hke.Changed {
		t.Fatal("首次未知主机不应标记为密钥变更")
	}
	if !strings.HasPrefix(hke.Fingerprint, "SHA256:") {
		t.Fatalf("指纹格式不符: %s", hke.Fingerprint)
	}
	if m.pendingCount() != 1 {
		t.Fatalf("应缓存 1 个待确认密钥, 实际 %d", m.pendingCount())
	}
	info, err := m.PendingHostKey("conn-1")
	if err != nil {
		t.Fatalf("读取待确认密钥失败: %v", err)
	}
	if info.Fingerprint != hke.Fingerprint || info.Host != "example.com:22" {
		t.Fatalf("待确认信息不符: %+v", info)
	}

	if err := m.TrustHostKey("conn-1"); err != nil {
		t.Fatalf("信任主机失败: %v", err)
	}
	if m.pendingCount() != 0 {
		t.Fatal("信任后应清除待确认缓存")
	}
	raw, err := os.ReadFile(filepath.Join(dir, KnownHostsFile))
	if err != nil {
		t.Fatalf("读取 known_hosts 失败: %v", err)
	}
	if !strings.Contains(string(raw), "example.com") {
		t.Fatalf("known_hosts 内容不符: %s", raw)
	}
	if err := cb("example.com:22", testRemote(), key); err != nil {
		t.Fatalf("信任后校验应通过: %v", err)
	}
}

// TestChangedHostKeyRejected 已记录主机换钥: 直接拒绝且不进入可信任缓存。
func TestChangedHostKeyRejected(t *testing.T) {
	dir := t.TempDir()
	m := NewConnManager(nil, dir)
	first := testHostKey(t)
	second := testHostKey(t)
	cb := m.hostKeyCallback("conn-2")

	if err := cb("host.example:22", testRemote(), first); err == nil {
		t.Fatal("首次应返回未知主机错误")
	}
	if err := m.TrustHostKey("conn-2"); err != nil {
		t.Fatalf("信任首次密钥失败: %v", err)
	}

	err := cb("host.example:22", testRemote(), second)
	var hke *HostKeyError
	if !errors.As(err, &hke) {
		t.Fatalf("换钥应返回 HostKeyError, 实际: %v", err)
	}
	if !hke.Changed {
		t.Fatal("换钥应标记 Changed=true")
	}
	if m.pendingCount() != 0 {
		t.Fatal("换钥不应进入可信任缓存")
	}
	if err := m.TrustHostKey("conn-2"); err == nil {
		t.Fatal("换钥场景不应允许 TrustHostKey")
	}
}

// TestTrustWithoutPending 无待确认密钥时信任应报错。
func TestTrustWithoutPending(t *testing.T) {
	m := NewConnManager(nil, t.TempDir())
	if err := m.TrustHostKey("nope"); err == nil {
		t.Fatal("无待确认密钥时应报错")
	}
	if _, err := m.PendingHostKey("nope"); err == nil {
		t.Fatal("无待确认密钥时查询应报错")
	}
}
