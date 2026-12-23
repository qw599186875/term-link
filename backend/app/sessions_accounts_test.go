package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"termlink/backend/model"
	"termlink/backend/store"
)

// 多账号会话加解密往返: 所有账号的密码/私钥/口令都要加密存储,
// 解密后各账号数据完整保留(含当前认证方式未用到的另一套凭据), 且默认账号镜像到顶层字段。
func TestSessionAccountsEncryptRoundTrip(t *testing.T) {
	a, st, _ := newTestApp(t, true)
	sess := model.SessionConfig{
		ID:       "s-multi",
		Name:     "multi-account",
		Protocol: model.ProtoSSH,
		Host:     "10.0.0.1",
		Port:     22,
		Accounts: []model.SessionAccount{
			{
				Username:   "root",
				AuthMethod: model.AuthPassword,
				Password:   "root-password-1",
				PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nkey-one\n-----END OPENSSH PRIVATE KEY-----",
				Passphrase: "key-pass-1",
			},
			{
				Username:   "ops",
				AuthMethod: model.AuthPublicKey,
				Password:   "ops-password-2",
				PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nkey-two\n-----END OPENSSH PRIVATE KEY-----",
				Passphrase: "key-pass-2",
			},
		},
		FolderPath: "",
		CreatedAt:  "2026-01-01T00:00:00Z",
		UpdatedAt:  "2026-01-01T00:00:00Z",
	}
	if err := a.AddSession(sess); err != nil {
		t.Fatalf("保存多账号会话失败: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(st.DataDir(), store.SessionsFile))
	if err != nil {
		t.Fatalf("读取 sessions.json 失败: %v", err)
	}
	rawText := string(raw)
	for _, plain := range []string{
		"root-password-1", "ops-password-2", "key-pass-1", "key-pass-2",
		"key-one", "key-two",
	} {
		if strings.Contains(rawText, plain) {
			t.Fatalf("sessions.json 不应包含明文 %q", plain)
		}
	}
	list, err := a.GetSessions()
	if err != nil {
		t.Fatalf("读取会话失败: %v", err)
	}
	if len(list) != 1 || len(list[0].Accounts) != 2 {
		t.Fatalf("账号数量不正确: %+v", list)
	}
	acc1, acc2 := list[0].Accounts[0], list[0].Accounts[1]
	if acc1.Password != "root-password-1" || !strings.Contains(acc1.PrivateKey, "key-one") || acc1.Passphrase != "key-pass-1" {
		t.Fatalf("默认账号密码/私钥数据解密不完整: %+v", acc1)
	}
	if acc2.Password != "ops-password-2" || !strings.Contains(acc2.PrivateKey, "key-two") || acc2.Passphrase != "key-pass-2" {
		t.Fatalf("第二账号密码/私钥数据解密不完整: %+v", acc2)
	}
	// 顶层字段应镜像默认账号(first account), 供后台链路与旧读取方使用。
	if list[0].Username != "root" || list[0].AuthMethod != model.AuthPassword || list[0].Password != "root-password-1" {
		t.Fatalf("顶层字段未镜像默认账号: %+v", list[0])
	}
}

// 旧数据无 accounts 字段时保持原有顶层字段加解密行为。
func TestSessionLegacyWithoutAccountsStillWorks(t *testing.T) {
	a, st, _ := newTestApp(t, true)
	sess := model.SessionConfig{
		ID:         "s-legacy",
		Name:       "legacy",
		Protocol:   model.ProtoSSH,
		Host:       "10.0.0.2",
		Port:       22,
		Username:   "root",
		AuthMethod: model.AuthPassword,
		Password:   "legacy-password",
		FolderPath: "",
		CreatedAt:  "2026-01-01T00:00:00Z",
		UpdatedAt:  "2026-01-01T00:00:00Z",
	}
	if err := a.AddSession(sess); err != nil {
		t.Fatalf("保存旧格式会话失败: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(st.DataDir(), store.SessionsFile))
	if err != nil {
		t.Fatalf("读取 sessions.json 失败: %v", err)
	}
	if strings.Contains(string(raw), "legacy-password") {
		t.Fatal("sessions.json 不应包含明文密码")
	}
	list, err := a.GetSessions()
	if err != nil {
		t.Fatalf("读取会话失败: %v", err)
	}
	if len(list) != 1 || list[0].Password != "legacy-password" || list[0].Username != "root" {
		t.Fatalf("旧格式会话解密结果异常: %+v", list)
	}
}
