package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"termlink/backend/aix"
	"termlink/backend/model"
)

func TestAISkillsListBinding(t *testing.T) {
	a, st := newAIApp(t)
	list := a.AISkillsList()
	if len(list) != len(aix.BuiltinSkills()) {
		t.Fatalf("初始技能数 = %d, want %d", len(list), len(aix.BuiltinSkills()))
	}
	foundDisk := false
	for _, s := range list {
		if s.ID == "disk-space" {
			foundDisk = true
			if s.Source != aix.SkillSourceBuiltin || s.Name == "" || s.Description == "" {
				t.Errorf("内置技能信息异常: %+v", s)
			}
		}
	}
	if !foundDisk {
		t.Fatal("缺少内置技能 disk-space")
	}

	// 数据目录下添加用户技能(目录形式 <id>/SKILL.md, 不写 id 用目录名兜底)。
	userDir := filepath.Join(st.DataDir(), "skills")
	if err := os.MkdirAll(filepath.Join(userDir, "custom-check"), 0o755); err != nil {
		t.Fatal(err)
	}
	custom := "---\nname: 自定义检查\ndescription: 用户目录技能\ntags: 自定义\ntriggers: 自定义检查\n---\n## 步骤\n执行自定义检查"
	if err := os.WriteFile(filepath.Join(userDir, "custom-check", "SKILL.md"), []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	// 同 ID 覆盖内置技能。
	override := "---\nid: disk-space\nname: 自定义磁盘技能\ndescription: 覆盖内置\ntriggers: 磁盘\n---\n覆盖后的正文"
	if err := os.WriteFile(filepath.Join(userDir, "disk-space.md"), []byte(override), 0o644); err != nil {
		t.Fatal(err)
	}

	list = a.AISkillsList()
	var customSkill, diskSkill *model.AISkillInfo
	for i := range list {
		switch list[i].ID {
		case "custom-check":
			customSkill = &list[i]
		case "disk-space":
			diskSkill = &list[i]
		}
	}
	if customSkill == nil || customSkill.Source != aix.SkillSourceUser || customSkill.Name != "自定义检查" {
		t.Errorf("未加载用户技能: %+v", customSkill)
	}
	if diskSkill == nil || diskSkill.Source != aix.SkillSourceUser || diskSkill.Name != "自定义磁盘技能" {
		t.Errorf("用户技能应覆盖内置技能: %+v", diskSkill)
	}
	if len(list) != len(aix.BuiltinSkills())+1 {
		t.Errorf("合并后技能数 = %d, want %d", len(list), len(aix.BuiltinSkills())+1)
	}
	// 列表接口不下发完整步骤文本。
	if customSkill != nil && strings.Contains(customSkill.Description, "执行自定义检查") {
		t.Error("列表项不应包含步骤正文")
	}
}

func TestResolveAndAutoMatchSSHSkills(t *testing.T) {
	skills := aix.BuiltinSkills()
	got := resolveSSHSkills(skills, []string{"disk-space", " DISK-SPACE ", "nope", "log-triage", "service-diagnose", "network-diagnose"})
	if len(got) != maxSSHSelectedSkills {
		t.Fatalf("显式技能数量 = %d, want %d", len(got), maxSSHSelectedSkills)
	}
	if got[0].ID != "disk-space" || got[1].ID != "log-triage" || got[2].ID != "service-diagnose" {
		t.Errorf("显式技能去重/上限处理异常: %+v", got)
	}
	if r := resolveSSHSkills(skills, nil); r != nil {
		t.Errorf("空列表应返回 nil: %+v", r)
	}
	if r := resolveSSHSkills(skills, []string{"nope"}); len(r) != 0 {
		t.Errorf("未知技能应被忽略: %+v", r)
	}
	auto := autoMatchSSHSkills(skills, "服务器磁盘空间满了，帮我处理")
	if len(auto) == 0 || auto[0].ID != "disk-space" {
		t.Errorf("自动匹配应优先磁盘技能: %+v", auto)
	}
	if len(autoMatchSSHSkills(skills, "帮我做安全巡检，顺便看下磁盘空间")) > maxSSHAutoSkills {
		t.Errorf("自动匹配数量应受限")
	}
}

func TestAISshSuggestModeSkillLoadTool(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		switch atomic.AddInt32(&calls, 1) {
		case 1:
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"先加载磁盘排查技能","tool_calls":[{"id":"call_skill","type":"function","function":{"name":"skill_load","arguments":"{\"id\":\"disk-space\"}"}}]}}]}`))
		case 2:
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"查看磁盘使用","tool_calls":[{"id":"call_df","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"df -h\"}"}}]}}]}`))
		default:
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"磁盘使用率 85%，主要是 /var/log 占用。"}}],"usage":{"total_tokens":40}}`))
		}
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)

	var muExec sync.Mutex
	var ran []string
	a.aiSshExec = func(ctx context.Context, connID, command string) (string, error) {
		muExec.Lock()
		ran = append(ran, connID+":"+command)
		muExec.Unlock()
		return "Filesystem Size Used Avail Use% Mounted on\n/dev/sda1 100G 85G 15G 85% /", nil
	}

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-skill", ConnID: "conn-skill",
		Mode: model.AISshModeSuggest, Prompt: "磁盘满了，帮我看看",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if len(ran) != 1 || ran[0] != "conn-skill:df -h" {
		t.Errorf("仅应执行只读 df -h, got %v", ran)
	}
	if len(res.Steps) != 2 {
		t.Fatalf("步骤数 = %d, want 2: %+v", len(res.Steps), res.Steps)
	}
	sk := res.Steps[0]
	if sk.Kind != model.AISshStepKindSkill || sk.SkillID != "disk-space" || sk.Command != "磁盘空间排查与清理" || sk.Status != model.AISshStepDone {
		t.Errorf("技能步骤记录异常: %+v", sk)
	}
	ro := res.Steps[1]
	if ro.Command != "df -h" || !ro.ReadOnly || ro.Status != model.AISshStepDone || !strings.Contains(ro.Output, "85%") {
		t.Errorf("只读步骤记录异常: %+v", ro)
	}
	if res.Content != "磁盘使用率 85%，主要是 /var/log 占用。" {
		t.Errorf("最终回复异常: %q", res.Content)
	}
	if len(res.Commands) != 0 {
		t.Errorf("不应生成脚本卡片: %+v", res.Commands)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 3 {
		t.Fatalf("模型请求次数 = %d, want 3", len(bodies))
	}
	if !strings.Contains(bodies[0], `"skill_load"`) || !strings.Contains(bodies[0], "【可用技能（操作手册）】") ||
		!strings.Contains(bodies[0], "disk-space | 磁盘空间排查与清理") {
		t.Errorf("首轮请求未携带技能目录/工具定义: %s", bodies[0])
	}
	if !strings.Contains(bodies[1], "已加载技能「磁盘空间排查与清理」") || !strings.Contains(bodies[1], "## 目标") {
		t.Errorf("次轮请求未回传技能步骤: %s", bodies[1])
	}
	if !strings.Contains(bodies[2], "磁盘使用率") && !strings.Contains(bodies[2], "85%") {
		t.Errorf("第三轮请求未携带只读输出: %s", bodies[2])
	}
}

func TestAISshStandardModeSkillLoadTool(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"加载服务排查技能","tool_calls":[{"id":"call_s","type":"function","function":{"name":"skill_load","arguments":"{\"id\":\"service-diagnose\"}"}}]}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"请先执行 systemctl status --no-pager nginx 查看状态。"}}]}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	a.aiSshExec = func(ctx context.Context, connID, command string) (string, error) {
		t.Errorf("不应执行任何服务器命令, got %s", command)
		return "", nil
	}

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-std-skill", ConnID: "conn-std",
		Mode: model.AISshModeStandard, Prompt: "nginx 服务起不来",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if len(res.Steps) != 1 || res.Steps[0].Kind != model.AISshStepKindSkill || res.Steps[0].SkillID != "service-diagnose" ||
		res.Steps[0].Status != model.AISshStepDone {
		t.Errorf("标准模式技能步骤异常: %+v", res.Steps)
	}
	if res.Content == "" || res.Pending != nil {
		t.Errorf("结果异常: %+v", res)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || !strings.Contains(bodies[1], "已加载技能「服务异常排查」") || !strings.Contains(bodies[1], "systemctl status --no-pager") {
		t.Errorf("标准模式未把技能步骤回传模型: %v", bodies)
	}
}

func TestAISshSkillLoadErrors(t *testing.T) {
	var mu sync.Mutex
	var secondBody string
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"加载技能","tool_calls":[{"id":"call_a","type":"function","function":{"name":"skill_load","arguments":"{\"id\":\"no-such\"}"}},{"id":"call_b","type":"function","function":{"name":"skill_load","arguments":"{}"}}]}}]}`))
			return
		}
		mu.Lock()
		secondBody = string(raw)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"未能加载技能，改用通用排查。"}}]}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)

	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-skill-err", ConnID: "conn-1",
		Mode: model.AISshModeStandard, Prompt: "帮我看看",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if len(res.Steps) != 2 {
		t.Fatalf("步骤数 = %d, want 2: %+v", len(res.Steps), res.Steps)
	}
	if res.Steps[0].Kind != model.AISshStepKindSkill || res.Steps[0].SkillID != "no-such" ||
		res.Steps[0].Status != model.AISshStepBlocked || res.Steps[0].Error != "未找到技能" {
		t.Errorf("未知技能步骤异常: %+v", res.Steps[0])
	}
	if res.Steps[1].Kind != model.AISshStepKindSkill || res.Steps[1].Status != model.AISshStepBlocked || res.Steps[1].Error == "" {
		t.Errorf("缺少参数步骤异常: %+v", res.Steps[1])
	}
	mu.Lock()
	body := secondBody
	mu.Unlock()
	if !strings.Contains(body, "未找到技能") || !strings.Contains(body, "缺少 id 参数") ||
		!strings.Contains(body, "可用技能 ID: ") || !strings.Contains(body, "disk-space") {
		t.Errorf("错误提示未回传模型: %s", body)
	}
}

func TestAISshSkillInjection(t *testing.T) {
	run := func(t *testing.T, req model.AISshRequest) string {
		t.Helper()
		var mu sync.Mutex
		var body string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			body = string(raw)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"好的，按步骤检查。"}}]}`))
		}))
		defer srv.Close()
		a, _ := newAIApp(t)
		sshMockProvider(t, a, srv.URL)
		if _, err := a.AISshChat(req); err != nil {
			t.Fatalf("AISshChat: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		return body
	}

	t.Run("显式选择技能(带连接注入完整步骤)", func(t *testing.T) {
		body := run(t, model.AISshRequest{
			SessionKey: "pane-exp", ConnID: "conn-exp", Mode: model.AISshModeSuggest,
			Prompt: "帮我看看这个服务", Skills: []string{"service-diagnose", "nope"},
		})
		if !strings.Contains(body, "【已启用技能：服务异常排查（service-diagnose）】") ||
			!strings.Contains(body, "systemctl status --no-pager") ||
			!strings.Contains(body, "【用户请求】") {
			t.Errorf("显式技能步骤未注入用户消息: %s", body)
		}
		if !strings.Contains(body, `"tools"`) || !strings.Contains(body, "skill_load") {
			t.Errorf("带连接的请求应同时携带技能目录与工具定义: %s", body)
		}
	})

	t.Run("显式选择技能(无连接纯建议)", func(t *testing.T) {
		body := run(t, model.AISshRequest{
			SessionKey: "pane-exp-offline", Mode: model.AISshModeSuggest,
			Prompt: "帮我看看日志", Skills: []string{"log-triage"},
		})
		if !strings.Contains(body, "【已启用技能：系统日志异常排查（log-triage）】") ||
			!strings.Contains(body, "journalctl -p err -n 50") {
			t.Errorf("离线显式技能未注入: %s", body)
		}
		if strings.Contains(body, `"tools"`) {
			t.Errorf("无连接不应携带工具定义: %s", body)
		}
		if !strings.Contains(body, "无法调用工具") {
			t.Errorf("无连接技能目录应说明无法调用工具: %s", body)
		}
	})

	t.Run("无连接未选技能时按关键词自动匹配", func(t *testing.T) {
		body := run(t, model.AISshRequest{
			SessionKey: "pane-auto", Mode: model.AISshModeSuggest, Prompt: "磁盘空间满了怎么办",
		})
		if !strings.Contains(body, "【已启用技能：磁盘空间排查与清理（disk-space）】") ||
			!strings.Contains(body, "df -hT") {
			t.Errorf("应自动匹配磁盘技能并注入步骤: %s", body)
		}
	})

	t.Run("无连接无匹配不注入步骤", func(t *testing.T) {
		body := run(t, model.AISshRequest{
			SessionKey: "pane-none", Mode: model.AISshModeSuggest, Prompt: "今天天气怎么样",
		})
		if strings.Contains(body, "【已启用技能") {
			t.Errorf("无关请求不应注入技能步骤: %s", body)
		}
		if !strings.Contains(body, "【可用技能（操作手册）】") {
			t.Errorf("系统提示词应始终带技能目录: %s", body)
		}
	})

	t.Run("带连接但未选技能时不由关键词自动注入", func(t *testing.T) {
		body := run(t, model.AISshRequest{
			SessionKey: "pane-conn-auto", ConnID: "conn-auto", Mode: model.AISshModeSuggest,
			Prompt: "磁盘空间满了怎么办",
		})
		if strings.Contains(body, "【已启用技能") {
			t.Errorf("带连接时应由模型按需调用 skill_load, 不应自动注入步骤: %s", body)
		}
		if !strings.Contains(body, "当用户任务与下列技能匹配时，先调用 skill_load 工具") {
			t.Errorf("带连接目录应提示调用 skill_load: %s", body)
		}
	})
}

func TestAISshSkillArgsParsing(t *testing.T) {
	// 兼容模型直接传 JSON 字符串形式参数。
	var mu sync.Mutex
	var secondBody string
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"skill_load","arguments":"\"log-triage\""}}]}}]}`))
			return
		}
		mu.Lock()
		secondBody = string(raw)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"已加载日志技能。"}}]}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "pane-args", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "看日志",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if len(res.Steps) != 1 || res.Steps[0].SkillID != "log-triage" || res.Steps[0].Status != model.AISshStepDone {
		t.Errorf("字符串形式参数应解析成功: %+v", res.Steps)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(secondBody, "已加载技能「系统日志异常排查」") {
		t.Errorf("技能步骤未回传: %s", secondBody)
	}
	// 确认回传内容是合法 JSON 请求体。
	var req map[string]any
	if err := json.Unmarshal([]byte(secondBody), &req); err != nil {
		t.Errorf("请求体不是合法 JSON: %v", err)
	}
}
