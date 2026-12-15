package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"termlink/backend/model"
)

// newTestEditorWindowManager 构造带桩回调的编辑器窗口管理器并启动本机 RPC 服务。
func newTestEditorWindowManager(t *testing.T) (*editorWindowManager, *[][]string) {
	t.Helper()
	var calls [][]string
	m := newEditorWindowManager(
		func() model.AppSettings {
			return model.AppSettings{Theme: "light", Skin: "blue-light", SftpEditorAutoSave: true}
		},
		func(connID, remotePath string, maxBytes int64) (model.SftpTextFile, error) {
			calls = append(calls, []string{"read", connID, remotePath})
			if remotePath == "/deny.txt" {
				return model.SftpTextFile{}, errors.New("权限不足")
			}
			return model.SftpTextFile{
				Content:     "远端内容",
				Size:        12,
				Modified:    "2026-01-01T00:00:00Z",
				Permissions: "-rw-r--r--",
				MaxBytes:    maxBytes,
			}, nil
		},
		func(req model.SftpSaveRequest) (model.SftpSaveResult, error) {
			calls = append(calls, []string{"save", req.ConnID, req.RemotePath, req.Content})
			if req.RemotePath == "/ro.txt" {
				return model.SftpSaveResult{}, errors.New("只读文件系统")
			}
			return model.SftpSaveResult{OK: true, Modified: "2026-01-02T00:00:00Z", Size: int64(len(req.Content))}, nil
		},
	)
	if err := m.startServerLocked(); err != nil {
		t.Fatalf("启动测试 RPC 服务失败: %v", err)
	}
	t.Cleanup(func() {
		if m.server != nil {
			_ = m.server.Close()
		}
	})
	return m, &calls
}

// doEditorReq 向测试 RPC 服务发请求, token 为空时不带令牌请求头。
func doEditorReq(t *testing.T, m *editorWindowManager, method, path, token string, body []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, m.rpcURL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	if token != "" {
		req.Header.Set(editorTokenHeader, token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求 %s %s 失败: %v", method, path, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func TestEditorWindowRPCUsesRandomToken(t *testing.T) {
	a, _ := newTestEditorWindowManager(t)
	b, _ := newTestEditorWindowManager(t)
	if a.token == "" || len(a.token) != 64 {
		t.Fatalf("令牌应为 32 字节 hex(64 字符), got %q", a.token)
	}
	if a.token == b.token {
		t.Fatal("两次启动的令牌不应相同")
	}
	if a.rpcURL == b.rpcURL {
		t.Fatal("两次启动应监听不同随机端口")
	}
}

func TestEditorWindowRPCAuth(t *testing.T) {
	m, _ := newTestEditorWindowManager(t)
	requests := []struct{ method, path string }{
		{http.MethodGet, "/ping"},
		{http.MethodGet, "/settings"},
		{http.MethodPost, "/read"},
		{http.MethodPost, "/save"},
	}
	for _, r := range requests {
		for _, token := range []string{"", "wrong-token"} {
			resp := doEditorReq(t, m, r.method, r.path, token, []byte("{}"))
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s %s token=%q: status=%d, want 401", r.method, r.path, token, resp.StatusCode)
			}
			var eb struct {
				Error string `json:"error"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&eb); err != nil || eb.Error == "" {
				t.Errorf("%s %s: 应返回 JSON 错误信息, err=%v body=%+v", r.method, r.path, err, eb)
			}
		}
	}
}

func TestEditorWindowRPCPing(t *testing.T) {
	m, _ := newTestEditorWindowManager(t)
	resp := doEditorReq(t, m, http.MethodGet, "/ping", m.token, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status=%d, want 204", resp.StatusCode)
	}
}

func TestEditorWindowRPCSettings(t *testing.T) {
	m, _ := newTestEditorWindowManager(t)
	resp := doEditorReq(t, m, http.MethodGet, "/settings", m.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d, want 200", resp.StatusCode)
	}
	var s model.AppSettings
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatalf("解析设置响应失败: %v", err)
	}
	if s.Theme != "light" || s.Skin != "blue-light" || !s.SftpEditorAutoSave {
		t.Fatalf("设置响应不符: %+v", s)
	}
}

func TestEditorWindowRPCRead(t *testing.T) {
	m, calls := newTestEditorWindowManager(t)
	body, _ := json.Marshal(editorReadRequest{ConnID: "conn-1", RemotePath: "/etc/hosts", MaxBytes: 2048})
	resp := doEditorReq(t, m, http.MethodPost, "/read", m.token, body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d, want 200", resp.StatusCode)
	}
	var f model.SftpTextFile
	if err := json.NewDecoder(resp.Body).Decode(&f); err != nil {
		t.Fatalf("解析读取响应失败: %v", err)
	}
	if f.Content != "远端内容" || f.MaxBytes != 2048 || f.Permissions != "-rw-r--r--" {
		t.Fatalf("读取响应不符: %+v", f)
	}
	if len(*calls) != 1 || (*calls)[0][0] != "read" || (*calls)[0][1] != "conn-1" || (*calls)[0][2] != "/etc/hosts" {
		t.Fatalf("读取回调参数不符: %v", *calls)
	}

	// 回调返回错误: 400 + error 文案
	denyBody, _ := json.Marshal(editorReadRequest{ConnID: "conn-1", RemotePath: "/deny.txt"})
	denyResp := doEditorReq(t, m, http.MethodPost, "/read", m.token, denyBody)
	if denyResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("错误路径 status=%d, want 400", denyResp.StatusCode)
	}
	var eb struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(denyResp.Body).Decode(&eb); err != nil || eb.Error != "权限不足" {
		t.Fatalf("错误文案不符: err=%v body=%+v", err, eb)
	}

	// 方法/请求体校验
	if r := doEditorReq(t, m, http.MethodGet, "/read", m.token, nil); r.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /read status=%d, want 405", r.StatusCode)
	}
	if r := doEditorReq(t, m, http.MethodPost, "/read", m.token, []byte("{bad")); r.StatusCode != http.StatusBadRequest {
		t.Errorf("非法 JSON status=%d, want 400", r.StatusCode)
	}
}

func TestEditorWindowRPCSave(t *testing.T) {
	m, calls := newTestEditorWindowManager(t)
	req := model.SftpSaveRequest{
		ConnID:     "conn-1",
		RemotePath: "/tmp/a.txt",
		Content:    "new-content",
		Force:      true,
	}
	body, _ := json.Marshal(req)
	resp := doEditorReq(t, m, http.MethodPost, "/save", m.token, body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d, want 200", resp.StatusCode)
	}
	var res model.SftpSaveResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("解析保存响应失败: %v", err)
	}
	if !res.OK || res.Size != int64(len("new-content")) {
		t.Fatalf("保存响应不符: %+v", res)
	}
	if len(*calls) != 1 || (*calls)[0][0] != "save" || (*calls)[0][1] != "conn-1" || (*calls)[0][2] != "/tmp/a.txt" || (*calls)[0][3] != "new-content" {
		t.Fatalf("保存回调参数不符: %v", *calls)
	}

	ro := model.SftpSaveRequest{ConnID: "conn-1", RemotePath: "/ro.txt", Content: "x"}
	roBody, _ := json.Marshal(ro)
	roResp := doEditorReq(t, m, http.MethodPost, "/save", m.token, roBody)
	if roResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("错误路径 status=%d, want 400", roResp.StatusCode)
	}
	if r := doEditorReq(t, m, http.MethodGet, "/save", m.token, nil); r.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /save status=%d, want 405", r.StatusCode)
	}
	if r := doEditorReq(t, m, http.MethodPost, "/save", m.token, []byte("{bad")); r.StatusCode != http.StatusBadRequest {
		t.Errorf("非法 JSON status=%d, want 400", r.StatusCode)
	}
}

func TestSftpOpenEditorWindowValidation(t *testing.T) {
	a := &App{}
	if _, err := a.SftpOpenEditorWindow("conn-1", "sess-1", "/a.txt"); err == nil {
		t.Fatal("未初始化编辑器管理器时应返回错误")
	}

	a.editorWin = newEditorWindowManager(
		func() model.AppSettings { return model.AppSettings{} },
		func(string, string, int64) (model.SftpTextFile, error) { return model.SftpTextFile{}, nil },
		func(model.SftpSaveRequest) (model.SftpSaveResult, error) { return model.SftpSaveResult{}, nil },
	)
	if _, err := a.SftpOpenEditorWindow("", "sess-1", "/a.txt"); err == nil {
		t.Fatal("连接 id 为空时应返回错误")
	}
	if _, err := a.SftpOpenEditorWindow("conn-1", "sess-1", ""); err == nil {
		t.Fatal("远端路径为空时应返回错误")
	}
}
