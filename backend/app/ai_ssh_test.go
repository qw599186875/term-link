package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"termlink/backend/aix"
	"termlink/backend/model"
)

// sshMockProvider 保存一个指向 mock 服务的默认 AI Provider 供 SSH 助手测试使用。
func sshMockProvider(t *testing.T, a *App, srvURL string) model.AIProvider {
	t.Helper()
	p, err := a.AIProviderSave(model.AIProvider{
		Name: "MockSSH", BaseURL: srvURL + "/v1", Model: "mock-model", APIKey: "sk-mock-1234567890",
	})
	if err != nil {
		t.Fatalf("AIProviderSave: %v", err)
	}
	return p
}

func TestAISshChatSuggestMode(t *testing.T) {
	var mu sync.Mutex
	var reqBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqBody = string(raw)
		mu.Unlock()
		content := "先查看磁盘：\n```bash\ndf -h\n```\n清理旧日志：\n```bash\nrm -rf /tmp/demo\n```\n危险操作：\n```bash\nrm -rf /\n```"
		body, _ := json.Marshal(map[string]any{
			"model": "mock-model",
			"choices": []any{map[string]any{
				"message": map[string]any{"role": "assistant", "content": content},
			}},
			"usage": map[string]any{"total_tokens": 20},
		})
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	execCalled := false
	a.aiSshExec = func(ctx context.Context, connID, command string) (string, error) {
		execCalled = true
		return "", nil
	}

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-1", Mode: model.AISshModeSuggest, Prompt: "查看磁盘并清理日志",
		Context: "root@host:~# ", IncludeContext: true,
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if execCalled {
		t.Error("建议模式不应执行任何命令")
	}
	if res.Pending != nil {
		t.Errorf("建议模式不应产生 Pending: %+v", res.Pending)
	}
	if len(res.Commands) != 3 {
		t.Fatalf("应提取 3 条命令, got %+v", res.Commands)
	}
	wantRisk := []string{model.AISshRiskNormal, model.AISshRiskDestructive, model.AISshRiskDeny}
	for i, want := range wantRisk {
		if res.Commands[i].Risk != want {
			t.Errorf("命令 %d 风险等级 = %s, want %s (%q)", i, res.Commands[i].Risk, want, res.Commands[i].Command)
		}
	}
	if res.Commands[1].Note == "" || res.Commands[2].Note == "" {
		t.Errorf("危险命令应带风险说明: %+v", res.Commands)
	}
	mu.Lock()
	body := reqBody
	mu.Unlock()
	if !strings.Contains(body, "查看磁盘并清理日志") || !strings.Contains(body, "root@host:~#") {
		t.Errorf("请求未携带需求或终端上下文: %s", body)
	}
	if strings.Contains(body, `"tools"`) {
		t.Errorf("建议模式不应携带 tools: %s", body)
	}
}

func TestAISshChatStandardLoop(t *testing.T) {
	var calls int32
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"先查看内核版本","tool_calls":[{"id":"call_1","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"uname -a\"}"}}]}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"内核版本为 5.10。"}}],"usage":{"total_tokens":30}}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	var muRan sync.Mutex
	var ran []string
	a.aiSshExec = func(ctx context.Context, connID, command string) (string, error) {
		muRan.Lock()
		ran = append(ran, connID+":"+command)
		muRan.Unlock()
		return "Linux host 5.10.0", nil
	}

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-2", ConnID: "conn-2", Mode: model.AISshModeStandard, Prompt: "看下内核版本",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if len(ran) != 1 || ran[0] != "conn-2:uname -a" {
		t.Fatalf("应执行一次 uname -a, got %v", ran)
	}
	if len(res.Steps) != 1 || res.Steps[0].Status != model.AISshStepDone || !strings.Contains(res.Steps[0].Output, "5.10.0") {
		t.Fatalf("步骤记录异常: %+v", res.Steps)
	}
	if res.Content != "内核版本为 5.10。" {
		t.Errorf("最终回复异常: %q", res.Content)
	}
	if res.Pending != nil || res.Usage == nil || res.Usage.TotalTokens != 30 {
		t.Errorf("结果元信息异常: %+v", res)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("应调用模型 2 次, got %d", len(bodies))
	}
	if !strings.Contains(bodies[0], `"tools"`) || !strings.Contains(bodies[0], aix.SSHExecToolName) {
		t.Errorf("标准模式请求应携带工具定义: %s", bodies[0])
	}
	if !strings.Contains(bodies[1], `"role":"tool"`) || !strings.Contains(bodies[1], "5.10.0") || !strings.Contains(bodies[1], "call_1") {
		t.Errorf("第二次请求应携带工具结果: %s", bodies[1])
	}
}

// newDestructiveServer 第一次返回 rm -rf /tmp/demo 的工具调用, 第二次返回收尾文本。
func newDestructiveServer(t *testing.T) *httptest.Server {
	t.Helper()
	var calls int32
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"清理临时目录","tool_calls":[{"id":"call_del","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"rm -rf /tmp/demo\"}"}}]}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"清理完成。"}}]}`))
	}))
}

func TestAISshStandardDestructiveApprove(t *testing.T) {
	srv := newDestructiveServer(t)
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	var ran []string
	a.aiSshExec = func(ctx context.Context, connID, command string) (string, error) {
		ran = append(ran, command)
		return "", nil
	}

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-3", ConnID: "conn-3", Mode: model.AISshModeStandard, Prompt: "清理 /tmp/demo",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if res.Pending == nil || res.Pending.Command != "rm -rf /tmp/demo" || res.Pending.Reason == "" {
		t.Fatalf("危险命令应暂停等待确认: %+v", res)
	}
	if len(ran) != 0 {
		t.Fatalf("确认前不应执行命令: %v", ran)
	}
	// 待确认期间再次发送新消息应被拒绝。
	if _, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-3", ConnID: "conn-3", Mode: model.AISshModeStandard, Prompt: "继续",
	}); err == nil || !strings.Contains(err.Error(), "等待确认") {
		t.Errorf("待确认时发起新对话应报错, got %v", err)
	}

	res2, err := a.AISshConfirm(model.AISshConfirmRequest{SessionKey: "pane-3", Approve: true})
	if err != nil {
		t.Fatalf("AISshConfirm: %v", err)
	}
	if len(ran) != 1 || ran[0] != "rm -rf /tmp/demo" {
		t.Fatalf("确认后应执行一次命令, got %v", ran)
	}
	if res2.Pending != nil || res2.Content != "清理完成。" {
		t.Errorf("确认后继续流程异常: %+v", res2)
	}
	if len(res2.Steps) != 1 || res2.Steps[0].Status != model.AISshStepDone || res2.Steps[0].Risk != model.AISshRiskDestructive {
		t.Errorf("确认后步骤记录异常: %+v", res2.Steps)
	}
	// 已无待确认命令时再次确认应报错。
	if _, err := a.AISshConfirm(model.AISshConfirmRequest{SessionKey: "pane-3", Approve: true}); err == nil {
		t.Error("无待确认命令时确认应报错")
	}
}

func TestAISshStandardDestructiveReject(t *testing.T) {
	var mu sync.Mutex
	var secondBody string
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		raw, _ := io.ReadAll(r.Body)
		if n == 1 {
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"清理临时目录","tool_calls":[{"id":"call_del","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"rm -rf /tmp/demo\"}"}}]}}]}`))
			return
		}
		mu.Lock()
		secondBody = string(raw)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"好的，已放弃删除。"}}]}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	execCalled := false
	a.aiSshExec = func(ctx context.Context, connID, command string) (string, error) {
		execCalled = true
		return "", nil
	}

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-4", ConnID: "conn-4", Mode: model.AISshModeStandard, Prompt: "清理 /tmp/demo",
	})
	if err != nil || res.Pending == nil {
		t.Fatalf("应返回待确认: %+v, %v", res, err)
	}
	res2, err := a.AISshConfirm(model.AISshConfirmRequest{SessionKey: "pane-4", Approve: false})
	if err != nil {
		t.Fatalf("AISshConfirm: %v", err)
	}
	if execCalled {
		t.Error("用户拒绝后不应执行命令")
	}
	if len(res2.Steps) != 1 || res2.Steps[0].Status != model.AISshStepRejected {
		t.Errorf("拒绝步骤记录异常: %+v", res2.Steps)
	}
	if res2.Content != "好的，已放弃删除。" {
		t.Errorf("拒绝后应继续对话: %q", res2.Content)
	}
	mu.Lock()
	body := secondBody
	mu.Unlock()
	if !strings.Contains(body, "用户拒绝") {
		t.Errorf("拒绝结果应写回模型: %s", body)
	}
}

func TestAISshStandardDenyCommand(t *testing.T) {
	var calls int32
	var mu sync.Mutex
	var secondBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		raw, _ := io.ReadAll(r.Body)
		if n == 1 {
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"删除根目录","tool_calls":[{"id":"call_deny","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"rm -rf /\"}"}}]}}]}`))
			return
		}
		mu.Lock()
		secondBody = string(raw)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"该操作被强制拒绝，无法执行。"}}]}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	execCalled := false
	a.aiSshExec = func(ctx context.Context, connID, command string) (string, error) {
		execCalled = true
		return "", nil
	}

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-5", ConnID: "conn-5", Mode: model.AISshModeStandard, Prompt: "删除根目录",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if execCalled {
		t.Error("deny 命令不应执行")
	}
	if res.Pending != nil {
		t.Errorf("deny 命令应直接拒绝而非等待确认: %+v", res.Pending)
	}
	if len(res.Steps) != 1 || res.Steps[0].Status != model.AISshStepDenied || res.Steps[0].Risk != model.AISshRiskDeny {
		t.Errorf("deny 步骤记录异常: %+v", res.Steps)
	}
	if res.Content != "该操作被强制拒绝，无法执行。" {
		t.Errorf("拒绝后应继续对话: %q", res.Content)
	}
	mu.Lock()
	body := secondBody
	mu.Unlock()
	if !strings.Contains(body, "强制拒绝") {
		t.Errorf("拒绝结果应写回模型: %s", body)
	}
}

func TestAISshChatHistoryAndNewSession(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"第一次回复标记XYZ"}}]}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)

	req := model.AISshRequest{SessionKey: "pane-6", Mode: model.AISshModeSuggest, Prompt: "问题一"}
	if _, err := a.AISshChat(req); err != nil {
		t.Fatalf("第一轮: %v", err)
	}
	req.Prompt = "问题二"
	if _, err := a.AISshChat(req); err != nil {
		t.Fatalf("第二轮: %v", err)
	}
	req.NewSession = true
	req.Prompt = "问题三"
	if _, err := a.AISshChat(req); err != nil {
		t.Fatalf("第三轮: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 3 {
		t.Fatalf("应调用模型 3 次, got %d", len(bodies))
	}
	if strings.Contains(bodies[0], "第一次回复标记XYZ") {
		t.Error("第一轮请求不应包含历史回复")
	}
	if !strings.Contains(bodies[1], "第一次回复标记XYZ") || !strings.Contains(bodies[1], "问题一") {
		t.Errorf("第二轮请求应携带历史: %s", bodies[1])
	}
	if strings.Contains(bodies[2], "第一次回复标记XYZ") || strings.Contains(bodies[2], "问题一") {
		t.Errorf("NewSession 后应清空历史: %s", bodies[2])
	}
	if !strings.Contains(bodies[2], "问题三") {
		t.Errorf("新对话未携带当前问题: %s", bodies[2])
	}
}

func TestAISshChatValidation(t *testing.T) {
	a, _ := newAIApp(t)
	if _, err := a.AISshChat(model.AISshRequest{Mode: model.AISshModeSuggest, Prompt: "x"}); err == nil {
		t.Error("缺少 sessionKey 应报错")
	}
	if _, err := a.AISshChat(model.AISshRequest{SessionKey: "k", Mode: "bad", Prompt: "x"}); err == nil {
		t.Error("非法模式应报错")
	}
	if _, err := a.AISshChat(model.AISshRequest{SessionKey: "k", Mode: model.AISshModeSuggest, Prompt: " "}); err == nil {
		t.Error("空内容应报错")
	}
	if _, err := a.AISshChat(model.AISshRequest{SessionKey: "k", Mode: model.AISshModeSuggest, Prompt: "x"}); err == nil ||
		!strings.Contains(err.Error(), "尚未配置 AI Provider") {
		t.Errorf("无 Provider 应提示配置, got %v", err)
	}
}

func TestAISshCancel(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 先读完请求体, 否则服务端无法及时感知连接被客户端取消。
		_, _ = io.ReadAll(r.Body)
		once.Do(func() { close(started) })
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer func() {
		close(release)
		srv.Close()
	}()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)

	done := make(chan struct{})
	var res model.AISshResult
	var err error
	go func() {
		res, err = a.AISshChat(model.AISshRequest{SessionKey: "pane-cancel", Mode: model.AISshModeSuggest, Prompt: "你好"})
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("请求未到达 mock 服务")
	}
	if e := a.AISshCancel("pane-cancel"); e != nil {
		t.Fatalf("AISshCancel: %v", e)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("取消后请求未返回")
	}
	if err != nil {
		t.Fatalf("取消不应返回错误: %v", err)
	}
	if !res.Cancelled {
		t.Errorf("应返回 Cancelled: %+v", res)
	}
}

func TestAISshSuggestModeReadOnlyAutoExec(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"先检查磁盘与文件","tool_calls":[
				{"id":"call_ro","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"df -h\"}"}},
				{"id":"call_w","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"touch /tmp/marker\"}"}},
				{"id":"call_rm","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"rm -rf /tmp/demo\"}"}}
			]}}],"usage":{"total_tokens":10}}`))
			return
		}
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"磁盘使用正常。\n` + "```bash\\nmkdir -p /tmp/legacy\\n```" + `"}}],"usage":{"total_tokens":15}}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	var muRan sync.Mutex
	var ran []string
	a.aiSshExec = func(ctx context.Context, connID, command string) (string, error) {
		muRan.Lock()
		ran = append(ran, connID+":"+command)
		muRan.Unlock()
		return "Filesystem Size Used Avail Use% Mounted on\n/dev/vda1 40G 10G 30G 25% /", nil
	}

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-ro", ConnID: "conn-ro", Mode: model.AISshModeSuggest, Prompt: "看看磁盘并清理临时文件",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if len(ran) != 1 || ran[0] != "conn-ro:df -h" {
		t.Fatalf("建议模式应只自动执行只读命令 df -h, got %v", ran)
	}
	if res.Pending != nil {
		t.Errorf("建议模式不应返回待确认 Pending: %+v", res.Pending)
	}
	if len(res.Steps) != 1 || !res.Steps[0].ReadOnly || res.Steps[0].Status != model.AISshStepDone || !strings.Contains(res.Steps[0].Output, "/dev/vda1") {
		t.Fatalf("只读步骤记录异常: %+v", res.Steps)
	}
	if len(res.Commands) != 3 {
		t.Fatalf("应生成 3 条待确认脚本(写操作+危险操作+回复脚本), got %+v", res.Commands)
	}
	want := map[string]string{
		"touch /tmp/marker":    model.AISshRiskWrite,
		"rm -rf /tmp/demo":     model.AISshRiskDestructive,
		"mkdir -p /tmp/legacy": model.AISshRiskWrite,
	}
	for _, c := range res.Commands {
		if want[c.Command] != c.Risk {
			t.Errorf("命令 %q 风险 = %s, want %s", c.Command, c.Risk, want[c.Command])
		}
		delete(want, c.Command)
	}
	if len(want) != 0 {
		t.Errorf("缺少命令卡片: %v", want)
	}
	if !strings.Contains(res.Content, "磁盘使用正常") {
		t.Errorf("最终回复异常: %q", res.Content)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("应调用模型 2 次, got %d", len(bodies))
	}
	if !strings.Contains(bodies[0], `"tools"`) || !strings.Contains(bodies[0], aix.SSHExecToolName) {
		t.Errorf("建议模式带连接应携带工具定义: %s", bodies[0])
	}
	if !strings.Contains(bodies[1], "Filesystem Size Used") || !strings.Contains(bodies[1], "写操作或危险操作") {
		t.Errorf("工具结果应回传只读输出与写操作提示: %s", bodies[1])
	}
}

func TestAISshSuggestModeDenyNotScripted(t *testing.T) {
	var calls int32
	var mu sync.Mutex
	var secondBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"尝试删除根目录","tool_calls":[{"id":"call_deny","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"rm -rf /\"}"}}]}}]}`))
			return
		}
		mu.Lock()
		secondBody = string(raw)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"该操作被强制拒绝，无法执行。"}}]}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	execCalled := false
	a.aiSshExec = func(ctx context.Context, connID, command string) (string, error) {
		execCalled = true
		return "", nil
	}

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-deny", ConnID: "conn-deny", Mode: model.AISshModeSuggest, Prompt: "删除根目录",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if execCalled {
		t.Error("deny 命令不应执行")
	}
	if res.Pending != nil {
		t.Errorf("建议模式不应产生 Pending: %+v", res.Pending)
	}
	if len(res.Commands) != 0 {
		t.Errorf("deny 命令不应生成可执行脚本卡片: %+v", res.Commands)
	}
	if len(res.Steps) != 1 || res.Steps[0].Status != model.AISshStepDenied || res.Steps[0].Risk != model.AISshRiskDeny {
		t.Errorf("deny 步骤记录异常: %+v", res.Steps)
	}
	if res.Content != "该操作被强制拒绝，无法执行。" {
		t.Errorf("拒绝后应继续对话: %q", res.Content)
	}
	mu.Lock()
	body := secondBody
	mu.Unlock()
	if !strings.Contains(body, "强制拒绝") {
		t.Errorf("拒绝结果应写回模型: %s", body)
	}
}

func TestAISshModeSwitchKeepsHistory(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"历史标记XYZ"}}]}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)

	req := model.AISshRequest{SessionKey: "pane-mode", Mode: model.AISshModeSuggest, Prompt: "第一问"}
	if _, err := a.AISshChat(req); err != nil {
		t.Fatalf("第一轮: %v", err)
	}
	// 切换模式并连接 SSH: 历史应保留, 系统提示词切换为标准模式并携带工具。
	req.Prompt = "第二问"
	req.Mode = model.AISshModeStandard
	req.ConnID = "conn-mode"
	if _, err := a.AISshChat(req); err != nil {
		t.Fatalf("第二轮: %v", err)
	}
	// 主动开启新对话后才清空历史。
	req.NewSession = true
	req.Mode = model.AISshModeSuggest
	req.ConnID = ""
	req.Prompt = "第三问"
	if _, err := a.AISshChat(req); err != nil {
		t.Fatalf("第三轮: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 3 {
		t.Fatalf("应调用模型 3 次, got %d", len(bodies))
	}
	if strings.Contains(bodies[0], `"tools"`) {
		t.Errorf("无连接的纯建议模式不应携带工具: %s", bodies[0])
	}
	if !strings.Contains(bodies[0], "建议模式") {
		t.Errorf("第一轮系统提示应为建议模式: %s", bodies[0])
	}
	if !strings.Contains(bodies[1], "历史标记XYZ") || !strings.Contains(bodies[1], "第一问") {
		t.Errorf("切换模式后应保留多轮历史: %s", bodies[1])
	}
	if !strings.Contains(bodies[1], "标准模式") || !strings.Contains(bodies[1], `"tools"`) {
		t.Errorf("切换模式后系统提示词与工具应更新: %s", bodies[1])
	}
	if strings.Contains(bodies[2], "历史标记XYZ") || strings.Contains(bodies[2], "第一问") {
		t.Errorf("NewSession 后应清空历史: %s", bodies[2])
	}
	if !strings.Contains(bodies[2], "第三问") {
		t.Errorf("新对话未携带当前问题: %s", bodies[2])
	}
}

func TestPlainSSHChatMessages(t *testing.T) {
	msgs := []aix.ChatMessage{
		{Role: "system", Content: "s"},
		{Role: "user", Content: "u"},
		{Role: "assistant", ToolCalls: []aix.ToolCall{{ID: "c1", Type: "function"}}},
		{Role: "tool", ToolCallID: "c1", Content: "out"},
		{Role: "assistant", Content: "结论"},
	}
	got := plainSSHChatMessages(msgs)
	if len(got) != 3 || got[0].Role != "system" || got[2].Role != "assistant" || got[2].Content != "结论" {
		t.Fatalf("纯文本建议历史清理异常: %+v", got)
	}
	plain := []aix.ChatMessage{{Role: "user", Content: "hi"}}
	if same := plainSSHChatMessages(plain); len(same) != 1 || same[0].Content != "hi" {
		t.Errorf("无工具消息的历史应原样返回: %+v", same)
	}
}

func TestAISshMaxStepsFromSettings(t *testing.T) {
	a, st := newAIApp(t)
	if got := a.aiSSHMaxSteps(); got != 30 {
		t.Errorf("默认最大轮次 = %d, want 30", got)
	}
	if aiSSHMaxStepsFor(0) != 30 || aiSSHMaxStepsFor(500) != 200 || aiSSHMaxStepsFor(25) != 25 {
		t.Errorf("最大轮次规范化异常: %d %d %d", aiSSHMaxStepsFor(0), aiSSHMaxStepsFor(500), aiSSHMaxStepsFor(25))
	}
	s := st.Settings()
	s.AISshMaxSteps = 2
	if err := st.SaveSettings(s); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if got := a.aiSSHMaxSteps(); got != 2 {
		t.Errorf("设置后最大轮次 = %d, want 2", got)
	}

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"继续查","tool_calls":[{"id":"call_x","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"uname -a\"}"}}]}}]}`))
	}))
	defer srv.Close()
	sshMockProvider(t, a, srv.URL)
	a.aiSshExec = func(ctx context.Context, connID, command string) (string, error) {
		return "Linux host 5.10", nil
	}

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-max", ConnID: "conn-max", Mode: model.AISshModeSuggest, Prompt: "反复检查",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("模型调用次数 = %d, want 2(达到配置轮次)", got)
	}
	if !strings.Contains(res.Content, "（2 轮）") {
		t.Errorf("达到轮次上限应返回说明: %q", res.Content)
	}
	if len(res.Steps) != 1 || !res.Steps[0].ReadOnly {
		t.Errorf("步骤数异常: %+v", res.Steps)
	}
	conv := a.getSSHConv("pane-max", false)
	if conv == nil {
		t.Fatal("缺少会话")
	}
	conv.mu.Lock()
	msgs := append([]aix.ChatMessage(nil), conv.messages...)
	conv.mu.Unlock()
	if len(msgs) < 2 {
		t.Fatalf("历史消息过少: %+v", msgs)
	}
	last := msgs[len(msgs)-1]
	prev := msgs[len(msgs)-2]
	if last.Role != "assistant" || !strings.Contains(last.Content, "最大执行轮次") {
		t.Errorf("末条应为轮次上限说明: %+v", last)
	}
	if prev.Role != "tool" || !strings.Contains(prev.Content, "最大执行轮次") {
		t.Errorf("悬空 tool_calls 应补齐 tool 消息: %+v", prev)
	}
}

func TestAISshModelOverride(t *testing.T) {
	var mu sync.Mutex
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		body = string(raw)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"model":"custom-model","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-model", Mode: model.AISshModeSuggest, Model: "custom-model", Prompt: "你好",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if res.Model != "custom-model" || res.ProviderName != "MockSSH" {
		t.Errorf("结果模型信息异常: %+v", res)
	}
	mu.Lock()
	got := body
	mu.Unlock()
	if !strings.Contains(got, `"model":"custom-model"`) || strings.Contains(got, `"model":"mock-model"`) {
		t.Errorf("请求应使用临时指定模型: %s", got)
	}
}

func TestCloseDanglingSSHToolCalls(t *testing.T) {
	conv := &sshAIConversation{
		key: "k",
		messages: []aix.ChatMessage{
			{Role: "user", Content: "u"},
			{Role: "assistant", ToolCalls: []aix.ToolCall{{ID: "a", Type: "function"}, {ID: "b", Type: "function"}, {ID: "c", Type: "function"}}},
			{Role: "tool", ToolCallID: "a", Content: "ok"},
		},
	}
	closeDanglingSSHToolCalls(conv, "stopped")
	if len(conv.messages) != 5 {
		t.Fatalf("应补齐剩余 2 条 tool 消息, got %d 条", len(conv.messages))
	}
	if conv.messages[3].ToolCallID != "b" || conv.messages[4].ToolCallID != "c" || conv.messages[3].Content != "stopped" {
		t.Errorf("补齐的 tool 消息异常: %+v", conv.messages[3:])
	}
	// 已配对的调用不应重复补齐。
	closeDanglingSSHToolCalls(conv, "stopped")
	if len(conv.messages) != 5 {
		t.Errorf("重复调用不应追加消息, got %d", len(conv.messages))
	}
}

func TestTrimSSHMessages(t *testing.T) {
	msgs := []aix.ChatMessage{{Role: "system", Content: "s"}}
	msgs = append(msgs,
		aix.ChatMessage{Role: "user", Content: "u1"},
		aix.ChatMessage{Role: "assistant", Content: "a1"},
		aix.ChatMessage{Role: "user", Content: "u2"},
		aix.ChatMessage{Role: "assistant", Content: "", ToolCalls: []aix.ToolCall{{ID: "c1", Type: "function"}}},
		aix.ChatMessage{Role: "tool", ToolCallID: "c1", Content: "r1"},
		aix.ChatMessage{Role: "user", Content: "u3"},
	)
	got := trimSSHMessages(msgs, 4)
	if len(got) != 4 || got[0].Role != "system" {
		t.Fatalf("裁剪结果异常: %+v", got)
	}
	// 起点不应是孤立的 tool 消息。
	if got[1].Role == "tool" {
		t.Errorf("裁剪后不应以 tool 消息开头: %+v", got)
	}
	// 未超限时原样返回。
	if same := trimSSHMessages(msgs, 30); len(same) != len(msgs) {
		t.Errorf("未超限不应裁剪: %d != %d", len(same), len(msgs))
	}
}
