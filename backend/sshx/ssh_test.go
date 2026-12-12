package sshx

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newTestKeyPEM 生成一份未加密的 ed25519 私钥 PEM(PKCS#8), 供路径/内容两种入参测试。
func newTestKeyPEM(t *testing.T) []byte {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成测试私钥失败: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("编码测试私钥失败: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// TestParsePrivateKeyFromContent 私钥内容(PEM)可直接解析。
func TestParsePrivateKeyFromContent(t *testing.T) {
	content := string(newTestKeyPEM(t))
	signer, err := parsePrivateKey(content, "")
	if err != nil {
		t.Fatalf("解析 PEM 内容失败: %v", err)
	}
	if signer == nil {
		t.Fatal("解析 PEM 内容返回空 signer")
	}
}

// TestParsePrivateKeyFromFile 私钥路径(含空格)按文件读取并解析。
func TestParsePrivateKeyFromFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "my key.pem")
	if err := os.WriteFile(p, newTestKeyPEM(t), 0o600); err != nil {
		t.Fatalf("写入测试私钥文件失败: %v", err)
	}
	signer, err := parsePrivateKey("  "+p+"\n", "")
	if err != nil {
		t.Fatalf("按路径解析私钥失败: %v", err)
	}
	if signer == nil {
		t.Fatal("按路径解析返回空 signer")
	}
}

// TestParsePrivateKeyMissingFile 路径不存在时给出可读的读取失败错误。
func TestParsePrivateKeyMissingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "not-exist.pem")
	_, err := parsePrivateKey(p, "")
	if err == nil {
		t.Fatal("期望路径不存在时报错")
	}
	if !strings.Contains(err.Error(), "读取私钥文件失败") {
		t.Fatalf("错误信息未说明读取私钥文件失败: %v", err)
	}
}

// TestParsePrivateKeyEmpty 空入参保持原有报错。
func TestParsePrivateKeyEmpty(t *testing.T) {
	if _, err := parsePrivateKey("   ", ""); err == nil {
		t.Fatal("期望空私钥报错")
	}
}
