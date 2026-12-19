package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"termlink/backend/crypto"
	"termlink/backend/model"
	"termlink/backend/store"
)

// newAIApp 构造仅含 store + crypto 的 App 用于 AI 绑定测试。
func newAIApp(t *testing.T) (*App, *store.Store) {
	t.Helper()
	st, err := store.Open(store.Options{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	return &App{store: st, crypto: crypto.NewManager()}, st
}

func TestMaskAIKey(t *testing.T) {
	cases := map[string]string{
		"":                 "",
		"short":            "****",
		"12345678":         "****",
		"123456789":        "12****89",
		"123456789012":     "12****12",
		"sk-1234567890abcd": "sk-****abcd",
	}
	for in, want := range cases {
		if got := MaskAIKey(in); got != want {
			t.Errorf("MaskAIKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanModels(t *testing.T) {
	got := cleanModels([]string{" b ", "a", "", "b", "a ", "c"})
	if strings.Join(got, ",") != "b,a,c" {
		t.Errorf("cleanModels = %v, want [b a c]", got)
	}
}

func TestAIProviderSaveListMask(t *testing.T) {
	a, st := newAIApp(t)
	saved, err := a.AIProviderSave(model.AIProvider{
		Name: "测试", BaseURL: "https://example.com/v1", Model: "m1",
		APIKey: "sk-1234567890abcdef", Models: []string{"m1", "m2"},
	})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if saved.ID == "" {
		t.Fatal("应自动生成 ID")
	}
	if !saved.HasKey || saved.APIKey != "" || !strings.Contains(saved.KeyMasked, "****") {
		t.Errorf("保存返回未脱敏: %+v", saved)
	}
	if !saved.IsDefault {
		t.Error("首条 Provider 应自动设为默认")
	}
	// 存储中的密钥不为空(明文或密文), 且列表不回传明文。
	raw, _ := st.AIProviderByID(saved.ID)
	if raw.APIKey == "" || raw.APIKey == "sk-1234567890abcdef" && a.crypto.IsUnlocked() {
		t.Errorf("存储的 APIKey 异常: %q", raw.APIKey)
	}
	list := a.AIProviderList()
	if len(list) != 1 || list[0].APIKey != "" || list[0].KeyMasked != saved.KeyMasked {
		t.Errorf("列表未脱敏: %+v", list)
	}

	// 编辑时 APIKey 留空应保留原密钥。
	edited, err := a.AIProviderSave(model.AIProvider{
		ID: saved.ID, Name: "改名", BaseURL: "https://example.com/v1", Model: "m2",
	})
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if edited.Name != "改名" || !edited.HasKey {
		t.Errorf("编辑后状态异常: %+v", edited)
	}
	raw2, _ := st.AIProviderByID(saved.ID)
	if raw2.APIKey != raw.APIKey {
		t.Errorf("APIKey 应保留原值: %q -> %q", raw.APIKey, raw2.APIKey)
	}

	// 第二条设为默认后第一条应取消默认。
	second, err := a.AIProviderSave(model.AIProvider{
		Name: "第二个", BaseURL: "http://127.0.0.1:11434/v1", Model: "local", IsDefault: true,
	})
	if err != nil {
		t.Fatalf("save second: %v", err)
	}
	first, _ := st.AIProviderByID(saved.ID)
	if first.IsDefault {
		t.Error("新默认 Provider 保存后, 原默认标记应清除")
	}
	if !second.IsDefault {
		t.Error("第二个 Provider 应为默认")
	}

	if err := a.AIProviderDelete(saved.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(a.AIProviderList()) != 1 {
		t.Errorf("删除后应剩余 1 条")
	}
}

func TestAIProviderSaveWithLockedMaster(t *testing.T) {
	a, st := newAIApp(t)
	meta, err := a.crypto.SetupMasterPassword("12345678")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := st.SaveCryptoMeta(meta); err != nil {
		t.Fatalf("save meta: %v", err)
	}
	// 解锁态保存: 密钥应加密存储, 且可解密还原。
	saved, err := a.AIProviderSave(model.AIProvider{
		Name: "加密", BaseURL: "https://example.com/v1", Model: "m", APIKey: "sk-secret-key-123456",
	})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	raw, _ := st.AIProviderByID(saved.ID)
	if raw.APIKey == "sk-secret-key-123456" || raw.APIKey == "" {
		t.Fatalf("解锁态保存应存密文, got %q", raw.APIKey)
	}
	if plain, err := a.decryptAIKey(raw); err != nil || plain != "sk-secret-key-123456" {
		t.Errorf("解密失败: %q, %v", plain, err)
	}

	// 锁定态: 保存新密钥应拒绝(不落明文)。
	a.crypto.Lock()
	if _, err := a.AIProviderSave(model.AIProvider{
		ID: saved.ID, Name: "加密", BaseURL: "https://example.com/v1", Model: "m", APIKey: "sk-new-key-999999",
	}); err == nil || !strings.Contains(err.Error(), "主密码已锁定") {
		t.Errorf("锁定态保存新密钥应报错, got %v", err)
	}
	// 锁定态编辑其他字段(不传密钥)应允许; 列表密钥显示 **** 且仍标记 hasKey。
	edited, err := a.AIProviderSave(model.AIProvider{
		ID: saved.ID, Name: "锁定下改名", BaseURL: "https://example.com/v1", Model: "m",
	})
	if err != nil {
		t.Fatalf("锁定态编辑非密钥字段不应报错: %v", err)
	}
	if !edited.HasKey || edited.APIKey != "" {
		t.Errorf("锁定态列表脱敏异常: %+v", edited)
	}
}

func TestAISqlAssistValidation(t *testing.T) {
	a, _ := newAIApp(t)
	if _, err := a.AISqlAssist(model.AISqlAssistRequest{Action: "bad"}); err == nil {
		t.Error("非法 action 应报错")
	}
	if _, err := a.AISqlAssist(model.AISqlAssistRequest{Action: "generate", Prompt: " "}); err == nil {
		t.Error("空需求应报错")
	}
	if _, err := a.AISqlAssist(model.AISqlAssistRequest{Action: "optimize", SQL: ""}); err == nil {
		t.Error("优化模式空 SQL 应报错")
	}
	if _, err := a.AISqlAssist(model.AISqlAssistRequest{Action: "generate", Prompt: "查询用户"}); err == nil ||
		!strings.Contains(err.Error(), "尚未配置 AI Provider") {
		t.Errorf("无 Provider 应提示配置, got %v", err)
	}
}

func TestCryptoChangePasswordReencryptsAIProviderKey(t *testing.T) {
	a, st := newAIApp(t)
	meta, err := a.crypto.SetupMasterPassword("oldpass123")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := st.SaveCryptoMeta(meta); err != nil {
		t.Fatalf("save meta: %v", err)
	}
	saved, err := a.AIProviderSave(model.AIProvider{
		Name: "加密", BaseURL: "https://example.com/v1", Model: "m", APIKey: "sk-secret-abcdef",
	})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := a.CryptoChangePassword("oldpass123", "newpass456"); err != nil {
		t.Fatalf("CryptoChangePassword: %v", err)
	}
	raw, _ := st.AIProviderByID(saved.ID)
	if raw.APIKey == "sk-secret-abcdef" || raw.APIKey == "" {
		t.Fatalf("换主密码后应仍为密文, got %q", raw.APIKey)
	}
	if plain, err := a.decryptAIKey(raw); err != nil || plain != "sk-secret-abcdef" {
		t.Errorf("换主密码后解密失败: %q, %v", plain, err)
	}

	if err := a.CryptoRemove(); err != nil {
		t.Fatalf("CryptoRemove: %v", err)
	}
	raw2, _ := st.AIProviderByID(saved.ID)
	if raw2.APIKey != "sk-secret-abcdef" {
		t.Errorf("移除主密码后应明文存储, got %q", raw2.APIKey)
	}
}

func TestAIProviderMockServerEndToEnd(t *testing.T) {
	var chatReq string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"mock-a"},{"id":"mock-b"}]}`))
		case "/v1/chat/completions":
			raw, _ := io.ReadAll(r.Body)
			chatReq = string(raw)
			_, _ = w.Write([]byte("{\"model\":\"mock-a\",\"choices\":[{\"message\":{\"content\":\"说明\\n```sql\\nSELECT id FROM users WHERE status = 1;\\n```\"}}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":7,\"total_tokens\":12}}"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	a, _ := newAIApp(t)
	saved, err := a.AIProviderSave(model.AIProvider{
		Name: "Mock", BaseURL: srv.URL + "/v1", Model: "mock-a", APIKey: "sk-mock-key-123456",
	})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	res := a.AIProviderTest(saved.ID)
	if !res.OK || res.ModelCount != 2 {
		t.Fatalf("AIProviderTest = %+v", res)
	}
	fetched := a.AIProviderFetchModels(saved.ID)
	if !fetched.OK || strings.Join(fetched.Models, ",") != "mock-a,mock-b" {
		t.Fatalf("AIProviderFetchModels = %+v", fetched)
	}

	out, err := a.AISqlAssist(model.AISqlAssistRequest{
		Action: model.AISqlActionGenerate, Prompt: "查询启用状态用户", Protocol: "mysql",
	})
	if err != nil {
		t.Fatalf("AISqlAssist: %v", err)
	}
	if !strings.Contains(out.SQL, "SELECT id FROM users") {
		t.Errorf("提取 SQL 失败: %q", out.SQL)
	}
	if out.ProviderName != "Mock" || out.Model != "mock-a" || out.Usage == nil || out.Usage.TotalTokens != 12 {
		t.Errorf("结果元信息异常: %+v", out)
	}
	if !strings.Contains(chatReq, "查询启用状态用户") || !strings.Contains(chatReq, "MySQL") {
		t.Errorf("请求未携带上下文: %s", chatReq)
	}
}
