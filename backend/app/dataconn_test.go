package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"termlink/backend/crypto"
	"termlink/backend/model"
	"termlink/backend/sqlx"
	"termlink/backend/store"
)

func newTestApp(t *testing.T, unlocked bool) (*App, *store.Store, *crypto.Manager) {
	t.Helper()
	st, err := store.Open(store.Options{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatalf("打开测试存储失败: %v", err)
	}
	mgr := crypto.NewManager()
	if unlocked {
		meta, err := mgr.SetupMasterPassword("master123")
		if err != nil {
			t.Fatalf("初始化主密码失败: %v", err)
		}
		if err := st.SaveCryptoMeta(meta); err != nil {
			t.Fatalf("保存主密码元数据失败: %v", err)
		}
	}
	return &App{store: st, crypto: mgr, sql: sqlx.NewManager()}, st, mgr
}

func TestSessionExtraSecretsEncryptRoundTrip(t *testing.T) {
	a, st, mgr := newTestApp(t, true)
	sess := model.SessionConfig{
		ID:           "s1",
		Name:         "mysql-prod",
		Protocol:     model.ProtoMySQL,
		Host:         "127.0.0.1",
		Port:         3306,
		Username:     "root",
		Password:     "secret-password",
		Extra:        map[string]string{"database": "app", "props": `{"tlsMode":"disable"}`},
		ExtraSecrets: map[string]string{"apiToken": "tok-123", "emptyKey": ""},
		FolderPath:   "",
		CreatedAt:    "2026-01-01T00:00:00Z",
		UpdatedAt:    "2026-01-01T00:00:00Z",
	}
	if err := a.AddSession(sess); err != nil {
		t.Fatalf("保存会话失败: %v", err)
	}
	// 原始文件中的密文不应包含明文密码/Token。
	raw, err := os.ReadFile(filepath.Join(st.DataDir(), store.SessionsFile))
	if err != nil {
		t.Fatalf("读取 sessions.json 失败: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, "secret-password") || strings.Contains(text, "tok-123") {
		t.Fatalf("sessions.json 含明文敏感字段: %s", text)
	}
	if !strings.Contains(text, "apiToken") || !strings.Contains(text, "extraSecrets") {
		t.Fatalf("extraSecrets 键未持久化: %s", text)
	}
	if !mgr.IsUnlocked() {
		t.Fatal("主密码应保持解锁")
	}

	// 读取返回明文。
	list, err := a.GetSessions()
	if err != nil || len(list) != 1 {
		t.Fatalf("读取会话失败: %v len=%d", err, len(list))
	}
	got := list[0]
	if got.Password != "secret-password" || got.ExtraSecrets["apiToken"] != "tok-123" || got.ExtraSecrets["emptyKey"] != "" {
		t.Fatalf("解密结果异常: pwd=%q secrets=%#v", got.Password, got.ExtraSecrets)
	}
	if got.Extra["database"] != "app" || !strings.Contains(got.Extra["props"], "tlsMode") {
		t.Fatalf("普通扩展属性不应被加密: %#v", got.Extra)
	}

	// 重复保存(解密态再加密)不应双重加密。
	if err := a.SaveSessions(list); err != nil {
		t.Fatalf("重新保存会话失败: %v", err)
	}
	list2, err := a.GetSessions()
	if err != nil || len(list2) != 1 {
		t.Fatalf("再次读取失败: %v", err)
	}
	if list2[0].ExtraSecrets["apiToken"] != "tok-123" || list2[0].Password != "secret-password" {
		t.Fatalf("二次加解密异常: %#v", list2[0])
	}

	// 旧会话(无 extraSecrets 字段)兼容读取。
	legacy := `[{"id":"old","name":"old-ssh","protocol":"ssh","host":"1.2.3.4","port":22,"username":"root","authMethod":"password","password":"","folderPath":"","createdAt":"2025-01-01T00:00:00Z","updatedAt":"2025-01-01T00:00:00Z"}]`
	if err := os.WriteFile(filepath.Join(st.DataDir(), store.SessionsFile), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	st2, err := store.Open(store.Options{ConfigDir: st.ConfigDir()})
	if err != nil {
		t.Fatal(err)
	}
	a2 := &App{store: st2, crypto: mgr}
	oldList, err := a2.GetSessions()
	if err != nil || len(oldList) != 1 || oldList[0].ID != "old" || len(oldList[0].ExtraSecrets) != 0 {
		t.Fatalf("旧会话兼容读取失败: %v %#v", err, oldList)
	}
}

func TestResolveSessionConnPasswordPriority(t *testing.T) {
	a, _, mgr := newTestApp(t, true)
	if err := a.CredentialAdd(model.Credential{ID: "c1", Name: "pwd", Type: "password", Value: "from-credential"}); err != nil {
		t.Fatalf("保存凭据失败: %v", err)
	}
	base := model.SessionConfig{
		ID: "s1", Name: "mysql", Protocol: model.ProtoMySQL, Host: "db.local", Port: 3306, Username: "u",
		Extra:        map[string]string{"database": "app"},
		ExtraSecrets: map[string]string{"token": "t"},
	}
	// 情形 1: 会话明文优先于引用凭据。
	s1 := base
	s1.Password = "inline-pwd"
	s1.PasswordCredentialID = "c1"
	if err := a.AddSession(s1); err != nil {
		t.Fatal(err)
	}
	conn, err := a.resolveSessionConn("s1")
	if err != nil {
		t.Fatalf("解析连接失败: %v", err)
	}
	if conn.Password != "inline-pwd" || conn.Extra["database"] != "app" || conn.Secrets["token"] != "t" {
		t.Fatalf("明文密码优先解析错误: %+v", conn)
	}

	// 情形 2: 会话密码为空时使用引用凭据(后台需解密凭据)。
	s2 := base
	s2.ID = "s2"
	s2.PasswordCredentialID = "c1"
	if err := a.AddSession(s2); err != nil {
		t.Fatal(err)
	}
	conn, err = a.resolveSessionConn("s2")
	if err != nil {
		t.Fatalf("解析引用凭据失败: %v", err)
	}
	if conn.Password != "from-credential" {
		t.Fatalf("引用凭据解析错误: %q", conn.Password)
	}

	// 情形 3: 均无密码时为空, 不报错。
	s3 := base
	s3.ID = "s3"
	if err := a.AddSession(s3); err != nil {
		t.Fatal(err)
	}
	conn, err = a.resolveSessionConn("s3")
	if err != nil || conn.Password != "" {
		t.Fatalf("无密码解析错误: %v %q", err, conn.Password)
	}

	// 情形 4: 不存在会话报错。
	if _, err := a.resolveSessionConn("missing"); err == nil {
		t.Fatal("不存在的会话应报错")
	}

	// 情形 5: 已设置主密码但锁定时应拒绝连接。
	meta, err := a.Store().LoadCryptoMeta()
	if err != nil || meta == nil {
		t.Fatalf("读取主密码元数据失败: %v", err)
	}
	mgr.Lock()
	if _, err := a.resolveSessionConn("s1"); err == nil || !strings.Contains(err.Error(), "主密码") {
		t.Fatalf("锁定主密码应拒绝解析, got %v", err)
	}
	if err := mgr.Unlock("master123", meta); err != nil {
		t.Fatalf("重新解锁失败: %v", err)
	}
	if _, err := a.resolveSessionConn("s1"); err != nil {
		t.Fatalf("解锁后应可解析: %v", err)
	}
}

func TestSqlConnectRejectsMissingSession(t *testing.T) {
	a, _, _ := newTestApp(t, false)
	if err := a.SqlConnect("conn-1", "not-exist"); err == nil {
		t.Fatal("SqlConnect 对不存在的会话应报错")
	}
	if _, err := a.SqlListDatabases("conn-1"); err == nil {
		t.Fatal("未连接时应报错")
	}
	a.ShutdownDataServices()
}
