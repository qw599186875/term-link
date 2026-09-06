package crypto

import (
	"encoding/base64"
	"testing"
)

func TestSetupUnlockFlow(t *testing.T) {
	m := NewManager()
	meta, err := m.SetupMasterPassword("secret123")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	if !m.IsUnlocked() {
		t.Fatal("setup 后应处于解锁态")
	}
	m.Lock()
	if m.IsUnlocked() {
		t.Fatal("lock 后不应解锁")
	}
	if err := m.Unlock("wrong", meta); err == nil {
		t.Fatal("错误主密码应失败")
	}
	if err := m.Unlock("secret123", meta); err != nil {
		t.Fatalf("正确主密码应成功: %v", err)
	}
}

func TestEncryptDecryptField(t *testing.T) {
	m := NewManager()
	meta, err := m.SetupMasterPassword("secret123")
	if err != nil {
		t.Fatal(err)
	}
	// 锁定状态下加密应报错
	m.Lock()
	if _, err := m.EncryptField("p@ss"); err == nil {
		t.Fatal("锁定态加密应报错")
	}
	if err := m.Unlock("secret123", meta); err != nil {
		t.Fatal(err)
	}
	ct, err := m.EncryptField("p@ssw0rd")
	if err != nil {
		t.Fatal(err)
	}
	if ct == "" || ct == "p@ssw0rd" {
		t.Fatal("密文不应为空或等于明文")
	}
	raw, _ := base64.StdEncoding.DecodeString(ct)
	if len(raw) < NonceSize+16 {
		t.Fatal("密文格式应为 nonce+ciphertext")
	}
	pt, err := m.DecryptField(ct)
	if err != nil || pt != "p@ssw0rd" {
		t.Fatalf("解密失败: %v %q", err, pt)
	}
	// 空串往返
	if s, _ := m.EncryptField(""); s != "" {
		t.Fatal("空串应原样返回")
	}
	// 同一明文两次加密 nonce 不同
	ct2, _ := m.EncryptField("p@ssw0rd")
	if ct == ct2 {
		t.Fatal("nonce 应随机")
	}
}

func TestRememberAutoUnlock(t *testing.T) {
	m := NewManager()
	meta, err := m.SetupMasterPassword("secret123")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RememberPassword("secret123", meta, PolicyEveryLaunch); err != nil {
		t.Fatal(err)
	}
	if !m.IsRemembered(meta) {
		t.Fatal("remember 标志应生效")
	}
	if meta.DeviceSalt == "" || meta.RememberToken == "" {
		t.Fatal("remember token/deviceSalt 应写入")
	}
	m.Lock()
	if err := m.AutoUnlock(meta, PolicyEveryLaunch); err != nil {
		t.Fatalf("auto unlock: %v", err)
	}
	if !m.IsUnlocked() {
		t.Fatal("auto unlock 后应解锁")
	}
	m.ForgetPassword(meta)
	if m.IsRemembered(meta) {
		t.Fatal("forget 后不应再记住")
	}
}

func TestAutoUnlockBootPolicy(t *testing.T) {
	m := NewManager()
	meta, err := m.SetupMasterPassword("secret123")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RememberPassword("secret123", meta, PolicyEveryBoot); err != nil {
		t.Fatal(err)
	}
	if meta.RememberBootID == "" {
		t.Fatal("bootID 应已记录")
	}
	// 篡改 bootID 模拟系统重启
	meta.RememberBootID = "stale-boot-id"
	m.Lock()
	if err := m.AutoUnlock(meta, PolicyEveryBoot); err == nil {
		t.Fatal("bootID 不一致时应拒绝自动解锁")
	}
	if m.IsRemembered(meta) {
		t.Fatal("bootID 不一致时 remember 凭据应被清除")
	}
}

func TestVerifyPassword(t *testing.T) {
	m := NewManager()
	meta, _ := m.SetupMasterPassword("abcdef")
	m.Lock()
	ok, err := m.VerifyPassword("abcdef", meta)
	if err != nil || !ok {
		t.Fatalf("verify ok: %v %v", ok, err)
	}
	ok, _ = m.VerifyPassword("badpwd", meta)
	if ok {
		t.Fatal("错误密码不应通过 verify")
	}
}
