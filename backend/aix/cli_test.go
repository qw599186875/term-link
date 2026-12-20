package aix

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"termlink/backend/model"
)

// TestCLIHelperProcess 作为被 CLIClient 启动的假 CLI 子进程(仅在环境变量标记时生效)。
func TestCLIHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_CLI_HELPER") != "1" {
		return
	}
	data, _ := io.ReadAll(os.Stdin)
	switch os.Getenv("CLI_HELPER_SCENARIO") {
	case "text":
		fmt.Print("收到:" + string(data))
	case "echo":
		fmt.Print("args=" + strings.Join(os.Args[1:], "|") + "\nstdin=" + string(data))
	case "json":
		fmt.Print(`{"content":"先看磁盘","tool_calls":[{"name":"ssh_exec","arguments":{"command":"df -h"}},` +
			`{"name":"skill_load","arguments":"{\"id\":\"disk-space\"}"},{"name":"unknown_tool","arguments":{}}]}`)
	case "fenced":
		fmt.Print("```json\n{\"content\":\"最终答复\"}\n```")
	case "rawjson":
		fmt.Print(`{"foo":1}`)
	case "nojson":
		fmt.Print("普通文本回答")
	case "pwd":
		wd, _ := os.Getwd()
		fmt.Print(wd)
	case "fail":
		fmt.Fprint(os.Stderr, "登录已过期，请先运行 agent login")
		os.Exit(3)
	case "empty":
		fmt.Fprint(os.Stderr, "429 使用量已超出频率限制")
		os.Exit(0)
	case "sleep":
		time.Sleep(10 * time.Second)
		fmt.Print("迟到的回答")
	case "modellines":
		fmt.Print("Warning: read only header\nMODEL     DISPLAY NAME\nmodel-a   Model A\nmodel-b   Model B\nmodel-a   Model A dup\n")
	case "modelhelp":
		fmt.Print("  --model <model>  Model for the current session. Currently supported: (hy4std, deepseek-v4-pro, glm-5.4)\n")
	case "modelnone":
		fmt.Fprint(os.Stderr, "Warning: no models available for your account.\nMODEL\n")
	default:
		fmt.Print("helper ok")
	}
	os.Exit(0)
}

// helperProvider 构造以测试二进制自身作为假 CLI 的 Provider 配置。
func helperProvider(t *testing.T, scenario string, tpl ...string) model.AIProvider {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("GO_WANT_CLI_HELPER", "1")
	t.Setenv("CLI_HELPER_SCENARIO", scenario)
	args := append([]string{"-test.run=TestCLIHelperProcess", "--"}, tpl...)
	return model.AIProvider{
		ID: "cli-test", Name: "假 CLI", Kind: model.AIKindCLI,
		CLIAdapter: CLIAdapterCustom, CLICommand: exe, CLIArgs: args,
	}
}

func TestCLIAdaptersAndPresets(t *testing.T) {
	adapters := CLIAdapters()
	if len(adapters) != 13 {
		t.Fatalf("适配器数量 = %d, want 13", len(adapters))
	}
	seen := map[string]bool{}
	required := []string{"codebuddy", "qoder", "dsh", "doubao", "qwen", "kimi", "zcode", "traecli", "mcode", "step", "mimo", "codearts", "custom"}
	for _, a := range adapters {
		if a.ID == "" || a.Name == "" {
			t.Errorf("适配器缺少 ID/名称: %+v", a)
		}
		if seen[a.ID] {
			t.Errorf("适配器 ID 重复: %s", a.ID)
		}
		seen[a.ID] = true
		if a.ID != CLIAdapterCustom && (len(a.Commands) == 0 || len(a.Args) == 0) {
			t.Errorf("内置适配器应包含默认命令与参数: %+v", a)
		}
	}
	for _, id := range required {
		if !seen[id] {
			t.Errorf("缺少必需适配器: %s", id)
		}
	}
	if got, ok := CLIAdapterByID(""); !ok || got.ID != CLIAdapterCustom {
		t.Errorf("空适配器标识应回落 custom: %+v ok=%v", got, ok)
	}
	if _, ok := CLIAdapterByID("not-exist"); ok {
		t.Error("未知适配器应返回 false")
	}

	// 每个适配器都应有对应预设, 且预设参数与适配器默认参数一致。
	presets := Presets()
	byID := map[string]model.AIProviderPreset{}
	for _, p := range presets {
		byID[p.ID] = p
	}
	for _, a := range adapters {
		p, ok := byID["cli-"+a.ID]
		if !ok {
			t.Errorf("缺少本地 Agent 预设: cli-%s", a.ID)
			continue
		}
		if p.Kind != model.AIKindCLI || p.CLIAdapter != a.ID {
			t.Errorf("预设 cli-%s 类型/适配器错误: %+v", a.ID, p)
		}
		if len(p.Args) != len(a.Args) {
			t.Errorf("预设 cli-%s 参数与适配器不一致: %v vs %v", a.ID, p.Args, a.Args)
		}
		if strings.Join(p.ModelsArgs, "|") != strings.Join(a.ListModelsArgs, "|") {
			t.Errorf("预设 cli-%s 模型探测参数与适配器不一致: %v vs %v", a.ID, p.ModelsArgs, a.ListModelsArgs)
		}
	}
	// 内置模型探测参数: CodeBuddy 从 --help 的 Currently supported 解析, Qoder 用 --list-models。
	if got, _ := CLIAdapterByID(CLIAdapterCodeBuddy); strings.Join(got.ListModelsArgs, " ") != "--help" {
		t.Errorf("CodeBuddy 模型探测参数 = %v, want [--help]", got.ListModelsArgs)
	}
	if got, _ := CLIAdapterByID(CLIAdapterQoder); strings.Join(got.ListModelsArgs, " ") != "--list-models" {
		t.Errorf("Qoder 模型探测参数 = %v, want [--list-models]", got.ListModelsArgs)
	}
	// 原有 HTTP 预设保持不变。
	if p, ok := byID["deepseek"]; !ok || p.Kind != model.AIKindOpenAI {
		t.Errorf("原有 deepseek 预设异常: %+v ok=%v", p, ok)
	}
}

func TestExpandCLIArgs(t *testing.T) {
	cbArgs := []string{
		"-p", "--output-format", "text", "--tools", "", "--system-prompt-file", "{systemFile}", "--model", "{model}",
	}
	got, err := expandCLIArgs(cbArgs, cliArgValues{Prompt: "ignored", SystemFile: "/tmp/sys.txt"})
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	want := []string{"-p", "--output-format", "text", "--tools", "", "--system-prompt-file", "/tmp/sys.txt"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("模型为空时应省略 --model 及占位符:\n got=%q\nwant=%q", got, want)
	}
	got, err = expandCLIArgs(cbArgs, cliArgValues{Prompt: "p", Model: "deepseek-v4", SystemFile: "/tmp/sys.txt"})
	if err != nil {
		t.Fatalf("expand with model: %v", err)
	}
	if got[len(got)-2] != "--model" || got[len(got)-1] != "deepseek-v4" {
		t.Errorf("模型参数未正确追加: %q", got)
	}

	qwen := []string{"-p", "{prompt}", "--approval-mode", "plan", "-m", "{model}"}
	got, err = expandCLIArgs(qwen, cliArgValues{Prompt: "你好"})
	if err != nil {
		t.Fatalf("expand qwen: %v", err)
	}
	want = []string{"-p", "你好", "--approval-mode", "plan"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("qwen 参数展开错误:\n got=%q\nwant=%q", got, want)
	}

	// 过长参数应报错并提示改用 stdin 适配器。
	_, err = expandCLIArgs([]string{"-p", "{prompt}"}, cliArgValues{Prompt: strings.Repeat("长", cliMaxArgBytes)})
	if err == nil || !strings.Contains(err.Error(), "标准输入") {
		t.Errorf("超长参数应报错并提示 stdin 方式, got=%v", err)
	}
}

func TestParseCLIToolReply(t *testing.T) {
	tools := SSHTools()

	// 1) 标准协议 JSON, 过滤未知工具, 兼容字符串参数。
	raw := `{"content":"先查磁盘","tool_calls":[` +
		`{"name":"ssh_exec","arguments":{"command":"df -h"}},` +
		`{"name":"skill_load","arguments":"{\"id\":\"disk-space\"}"},` +
		`{"name":"unknown","arguments":{}}]}`
	content, calls, ok := parseCLIToolReply(raw, tools)
	if !ok || content != "先查磁盘" || len(calls) != 2 {
		t.Fatalf("解析协议失败: ok=%v content=%q calls=%+v", ok, content, calls)
	}
	if calls[0].Function.Name != "ssh_exec" || calls[0].Function.Arguments != `{"command":"df -h"}` {
		t.Errorf("ssh_exec 调用解析错误: %+v", calls[0])
	}
	if calls[1].Function.Name != "skill_load" || calls[1].Function.Arguments != `{"id":"disk-space"}` {
		t.Errorf("skill_load 调用解析错误: %+v", calls[1])
	}

	// 2) 代码块包裹的 JSON 也能解析。
	content, calls, ok = parseCLIToolReply("```json\n{\"content\":\"最终答复\"}\n```", tools)
	if !ok || content != "最终答复" || len(calls) != 0 {
		t.Errorf("代码块 JSON 解析错误: ok=%v content=%q calls=%v", ok, content, calls)
	}

	// 3) 普通文本/非协议 JSON 应返回 ok=false(调用方按文本处理)。
	for _, raw := range []string{"普通文本回答", `{"foo":1}`, ""} {
		if _, _, ok := parseCLIToolReply(raw, tools); ok {
			t.Errorf("非协议内容不应解析成功: %q", raw)
		}
	}

	// 4) OpenAI 风格 function 字段与 arguments 字符串数字等容错。
	raw = `{"tool_calls":[{"function":{"name":"ssh_exec","arguments":"{\"command\":\"uptime\"}"}}],"content":""}`
	_, calls, ok = parseCLIToolReply(raw, tools)
	if !ok || len(calls) != 1 || calls[0].Function.Name != "ssh_exec" || calls[0].Function.Arguments != `{"command":"uptime"}` {
		t.Errorf("function 风格解析错误: ok=%v calls=%+v", ok, calls)
	}

	if got := normalizeCLIArguments(json.RawMessage("null")); got != "{}" {
		t.Errorf("null 参数应归一化为 {}, got=%q", got)
	}
	if got := normalizeCLIArguments(json.RawMessage(`"{\"command\":\"ls\"}"`)); got != `{"command":"ls"}` {
		t.Errorf("字符串参数应解包, got=%q", got)
	}
}

func TestCLIClientPlainTextAndSystemPrepend(t *testing.T) {
	p := helperProvider(t, "text")
	c, err := NewCLIClient(p)
	if err != nil {
		t.Fatalf("NewCLIClient: %v", err)
	}
	resp, err := c.Chat(context.Background(), ChatRequest{
		Model: "m1",
		Messages: []ChatMessage{
			{Role: "system", Content: "系统规则SYS"},
			{Role: "user", Content: "用户提问"},
			{Role: "assistant", Content: "上一轮回答"},
			{Role: "user", Content: "继续"},
		},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Model != "m1" || len(resp.ToolCalls) != 0 {
		t.Errorf("响应异常: %+v", resp)
	}
	for _, want := range []string{"系统规则SYS", "【本次对话】", "【用户】\n用户提问", "【助手】\n上一轮回答", "【用户】\n继续"} {
		if !strings.Contains(resp.Content, want) {
			t.Errorf("stdin 未包含 %q: %q", want, resp.Content)
		}
	}
}

func TestCLIClientToolProtocol(t *testing.T) {
	// json 场景: 解析出工具调用并生成唯一 ID。
	p := helperProvider(t, "json")
	c, err := NewCLIClient(p)
	if err != nil {
		t.Fatalf("NewCLIClient: %v", err)
	}
	req := ChatRequest{
		Messages: []ChatMessage{{Role: "system", Content: "你是 SSH 助手"}, {Role: "user", Content: "磁盘满了吗"}},
		Tools:    SSHTools(),
	}
	resp, err := c.Chat(context.Background(), req)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "先看磁盘" || len(resp.ToolCalls) != 2 {
		t.Fatalf("工具调用解析异常: %+v", resp)
	}
	if !strings.HasPrefix(resp.ToolCalls[0].ID, "cli_call_") || resp.ToolCalls[0].Type != "function" {
		t.Errorf("工具调用 ID/Type 异常: %+v", resp.ToolCalls[0])
	}
	if resp.ToolCalls[0].ID == resp.ToolCalls[1].ID {
		t.Error("同一响应内工具调用 ID 不应重复")
	}
	resp2, err := c.Chat(context.Background(), req)
	if err != nil {
		t.Fatalf("Chat 2: %v", err)
	}
	if resp2.ToolCalls[0].ID == resp.ToolCalls[0].ID {
		t.Error("跨轮调用 ID 应递增避免重复")
	}

	// echo 场景: 确认系统提示词里注入了工具协议与工具名。
	p = helperProvider(t, "echo")
	c, err = NewCLIClient(p)
	if err != nil {
		t.Fatalf("NewCLIClient echo: %v", err)
	}
	resp, err = c.Chat(context.Background(), req)
	if err != nil {
		t.Fatalf("Chat echo: %v", err)
	}
	for _, want := range []string{"工具调用协议", "ssh_exec", "skill_load", "参数 JSON Schema", "你是 SSH 助手"} {
		if !strings.Contains(resp.Content, want) {
			t.Errorf("提示词缺少 %q", want)
		}
	}

	// 带工具时模型不按协议输出: 原样作为文本回复。
	for _, scenario := range []string{"nojson", "rawjson"} {
		p = helperProvider(t, scenario)
		c, err = NewCLIClient(p)
		if err != nil {
			t.Fatalf("NewCLIClient %s: %v", scenario, err)
		}
		resp, err = c.Chat(context.Background(), req)
		if err != nil {
			t.Fatalf("Chat %s: %v", scenario, err)
		}
		if len(resp.ToolCalls) != 0 || resp.Content == "" {
			t.Errorf("场景 %s 应按纯文本兜底: %+v", scenario, resp)
		}
	}
}

func TestCLIClientPositionalPromptPlaceholder(t *testing.T) {
	p := helperProvider(t, "echo", "-p", "{prompt}", "-m", "{model}")
	p.Model = ""
	c, err := NewCLIClient(p)
	if err != nil {
		t.Fatalf("NewCLIClient: %v", err)
	}
	resp, err := c.Chat(context.Background(), ChatRequest{
		Messages: []ChatMessage{{Role: "system", Content: "SYS"}, {Role: "user", Content: "HELLO"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if !strings.Contains(resp.Content, "HELLO") || !strings.Contains(resp.Content, "SYS") {
		t.Errorf("位置参数未收到提问: %q", resp.Content)
	}
}

func TestCLIClientSystemFilePlaceholder(t *testing.T) {
	p := helperProvider(t, "echo", "--system-file", "{systemFile}", "--model", "{model}")
	c, err := NewCLIClient(p)
	if err != nil {
		t.Fatalf("NewCLIClient: %v", err)
	}
	// echo 场景回显的是 stdin, 不含系统提示词; 只需确认运行成功(临时文件被正确创建并清理)。
	resp, err := c.Chat(context.Background(), ChatRequest{
		Model:    "m",
		Messages: []ChatMessage{{Role: "system", Content: "SYS-ONLY"}, {Role: "user", Content: "BODY"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if strings.Contains(resp.Content, "SYS-ONLY") {
		t.Errorf("使用 {systemFile} 时系统提示词不应再拼进 stdin: %q", resp.Content)
	}
	if !strings.Contains(resp.Content, "BODY") {
		t.Errorf("stdin 应包含用户消息: %q", resp.Content)
	}
}

func TestCLIClientFailureModes(t *testing.T) {
	// 非零退出码: 错误包含 stderr 内容。
	p := helperProvider(t, "fail")
	c, err := NewCLIClient(p)
	if err != nil {
		t.Fatalf("NewCLIClient: %v", err)
	}
	_, err = c.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	if err == nil || !strings.Contains(err.Error(), "登录已过期") || !strings.Contains(err.Error(), "执行失败") {
		t.Errorf("失败场景错误信息异常: %v", err)
	}

	// 退出码 0 但无 stdout 只有 stderr(如 CodeBuddy 429 限流): 应返回错误而不是空回复。
	p = helperProvider(t, "empty")
	c, err = NewCLIClient(p)
	if err != nil {
		t.Fatalf("NewCLIClient empty: %v", err)
	}
	_, err = c.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Errorf("空输出应带 stderr 报错: %v", err)
	}

	// 超时/取消: 应尽快结束(杀进程树)并返回取消错误。
	p = helperProvider(t, "sleep")
	c, err = NewCLIClient(p)
	if err != nil {
		t.Fatalf("NewCLIClient sleep: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = c.Chat(ctx, ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	if err == nil || !strings.Contains(err.Error(), "取消") {
		t.Errorf("超时场景应返回取消错误: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("超时后进程未被及时终止, 耗时 %v", elapsed)
	}
}

func TestCLIClientWorkDir(t *testing.T) {
	// 默认使用独立临时空目录, 调用后清理。
	p := helperProvider(t, "pwd")
	c, err := NewCLIClient(p)
	if err != nil {
		t.Fatalf("NewCLIClient: %v", err)
	}
	r1, err := c.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "1"}}})
	if err != nil {
		t.Fatalf("Chat 1: %v", err)
	}
	r2, err := c.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "2"}}})
	if err != nil {
		t.Fatalf("Chat 2: %v", err)
	}
	if r1.Content == "" || r1.Content == r2.Content {
		t.Errorf("每次调用应使用独立临时目录: %q vs %q", r1.Content, r2.Content)
	}
	if _, err := os.Stat(r1.Content); !os.IsNotExist(err) {
		t.Errorf("临时工作目录应在调用结束后清理: %s", r1.Content)
	}

	// 指定工作目录: 使用该目录且不删除。
	dir := t.TempDir()
	p.CLIWorkDir = dir
	c, err = NewCLIClient(p)
	if err != nil {
		t.Fatalf("NewCLIClient workdir: %v", err)
	}
	r3, err := c.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "3"}}})
	if err != nil {
		t.Fatalf("Chat 3: %v", err)
	}
	if !strings.EqualFold(filepath.Clean(r3.Content), filepath.Clean(dir)) {
		t.Errorf("未使用指定工作目录: got=%q want=%q", r3.Content, dir)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("指定工作目录不应被删除: %v", err)
	}
}

func TestCLIClientResolveErrors(t *testing.T) {
	// 自定义适配器未填命令。
	if _, err := NewCLIClient(model.AIProvider{Kind: model.AIKindCLI, CLIAdapter: CLIAdapterCustom}); err == nil || !strings.Contains(err.Error(), "可执行命令") {
		t.Errorf("自定义适配器缺少命令应报错: %v", err)
	}
	// 未知适配器。
	if _, err := NewCLIClient(model.AIProvider{Kind: model.AIKindCLI, CLIAdapter: "nope"}); err == nil || !strings.Contains(err.Error(), "未知的本地 Agent 适配器") {
		t.Errorf("未知适配器应报错: %v", err)
	}
	// 内置适配器命令不存在: 错误里带安装提示。
	p := model.AIProvider{Kind: model.AIKindCLI, CLIAdapter: CLIAdapterCodeBuddy, CLICommand: "definitely-missing-codebuddy-xyz"}
	if _, err := NewCLIClient(p); err == nil || !strings.Contains(err.Error(), "命令不存在") || !strings.Contains(err.Error(), "npm i -g") {
		t.Errorf("命令不存在应带安装提示: %v", err)
	}
}

// writeFakeVersionScript 生成输出固定版本号的假命令脚本(跨平台)。
func writeFakeVersionScript(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		p := filepath.Join(dir, "fakeagent.cmd")
		if err := os.WriteFile(p, []byte("@echo fakeagent "+version+"\r\n"), 0o644); err != nil {
			t.Fatalf("write script: %v", err)
		}
		return p
	}
	p := filepath.Join(dir, "fakeagent")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho fakeagent "+version+"\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	return p
}

func TestTestCLIProvider(t *testing.T) {
	script := writeFakeVersionScript(t, "1.2.3")
	p := model.AIProvider{Kind: model.AIKindCLI, CLIAdapter: CLIAdapterCustom, CLICommand: script}
	msg, err := TestCLIProvider(p)
	if err != nil {
		t.Fatalf("TestCLIProvider: %v", err)
	}
	for _, want := range []string{"本地 Agent 可用", "fakeagent 1.2.3", script} {
		if !strings.Contains(msg, want) {
			t.Errorf("检测结果缺少 %q: %q", want, msg)
		}
	}

	// 缺失命令时返回错误。
	if _, err := TestCLIProvider(model.AIProvider{Kind: model.AIKindCLI, CLIAdapter: CLIAdapterCustom, CLICommand: "missing-agent-xyz"}); err == nil || !strings.Contains(err.Error(), "命令不存在") {
		t.Errorf("缺失命令应报错: %v", err)
	}
}

func TestFlattenCLIChat(t *testing.T) {
	sys, transcript := flattenCLIChat([]ChatMessage{
		{Role: "system", Content: "S1"},
		{Role: "user", Content: " 你好 "},
		{Role: "assistant", Content: "查一下", ToolCalls: []ToolCall{{Function: ToolFunction{Name: "ssh_exec", Arguments: `{"command":"ls"}`}}}},
		{Role: "tool", ToolCallID: "call_1", Content: "file1"},
	})
	if sys != "S1" {
		t.Errorf("system = %q", sys)
	}
	for _, want := range []string{"【用户】\n你好", "【助手】\n查一下", "【工具调用】ssh_exec {\"command\":\"ls\"}", "【工具结果 call_1】\nfile1"} {
		if !strings.Contains(transcript, want) {
			t.Errorf("transcript 缺少 %q: %q", want, transcript)
		}
	}
}

func TestBuildCommandExecutableExts(t *testing.T) {
	// Windows 下无扩展名路径应能补全 .cmd/.exe; 其它平台保持原样。
	script := writeFakeVersionScript(t, "2.0.0")
	base := strings.TrimSuffix(script, filepath.Ext(script))
	if runtime.GOOS == "windows" {
		got, err := resolveCLICommand(base)
		if err != nil || !strings.EqualFold(got, script) {
			t.Errorf("resolveCLICommand(%q) = %q, %v; want %q", base, got, err, script)
		}
	} else {
		got, err := resolveCLICommand(script)
		if err != nil || got != script {
			t.Errorf("resolveCLICommand(%q) = %q, %v", script, got, err)
		}
	}
}

func TestParseCLIModelList(t *testing.T) {
	// CodeBuddy --help 风格: 帮助文本中的 Currently supported 括号列表(可跨行, 含 ANSI)。
	cbHelp := "Usage: codebuddy [options] [command]\n" +
		"  --model <model>  Model for the current session. Please provide the model ID. " +
		"Currently supported: (hy4std, hy4flash-free, deepseek-v4.1-flash,\n  glm-5.4, kimi-k3.1-pro)\n\n" +
		"Commands:\n  config  Manage configuration\n  mcp     Configure MCP servers\n"
	got := parseCLIModelList("\x1b[36m" + cbHelp + "\x1b[0m")
	want := []string{"hy4std", "hy4flash-free", "deepseek-v4.1-flash", "glm-5.4", "kimi-k3.1-pro"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("CodeBuddy help 解析 = %v, want %v", got, want)
	}

	// Qoder --list-models 风格: warning + MODEL 表头 + 逐行模型(带描述列/星标/重复)。
	qoder := "Warning: some models unavailable\r\nMODEL     DISPLAY NAME\r\nqwen3-coder   Qwen3 Coder\r\n*auto   Auto\r\nqwen3-coder  dup\r\n"
	got = parseCLIModelList(qoder)
	if strings.Join(got, "|") != "qwen3-coder|auto" {
		t.Errorf("逐行列表解析 = %v, want [qwen3-coder auto]", got)
	}

	// 账号无可用模型: 只有 Warning 与表头, 应解析为空。
	if got := parseCLIModelList("Warning: no models available for your account.\nMODEL\n"); len(got) != 0 {
		t.Errorf("无模型输出应返回空: %v", got)
	}
	// 帮助文本但未列出可选模型: 不应把子命令/选项名误当模型。
	noModelsHelp := "Usage: foo [options]\nOptions:\n  -p, --print   Print\nCommands:\n  run   Run task\n"
	if got := parseCLIModelList(noModelsHelp); len(got) != 0 {
		t.Errorf("无模型帮助文本不应解析出模型: %v", got)
	}
	if got := parseCLIModelList(""); len(got) != 0 {
		t.Errorf("空输出应返回空: %v", got)
	}
}

func TestListCLIModels(t *testing.T) {
	withProbe := func(scenario string) model.AIProvider {
		p := helperProvider(t, scenario)
		p.CLIModelsArgs = []string{"-test.run=TestCLIHelperProcess", "--", "models"}
		return p
	}

	// 逐行列表(去重保序)。
	models, err := ListCLIModels(withProbe("modellines"))
	if err != nil {
		t.Fatalf("ListCLIModels(modellines): %v", err)
	}
	if strings.Join(models, "|") != "model-a|model-b" {
		t.Errorf("modellines 模型 = %v", models)
	}

	// 帮助文本中的 Currently supported 列表。
	models, err = ListCLIModels(withProbe("modelhelp"))
	if err != nil {
		t.Fatalf("ListCLIModels(modelhelp): %v", err)
	}
	if strings.Join(models, "|") != "hy4std|deepseek-v4-pro|glm-5.4" {
		t.Errorf("modelhelp 模型 = %v", models)
	}

	// 账号无可用模型: 错误信息带出 CLI 的 warning, 便于定位。
	if _, err := ListCLIModels(withProbe("modelnone")); err == nil || !strings.Contains(err.Error(), "no models available for your account") {
		t.Errorf("modelnone 应报错并带 warning: %v", err)
	}

	// 未配置探测参数(自定义适配器默认空): 给出明确提示。
	if _, err := ListCLIModels(helperProvider(t, "modellines")); err == nil || !strings.Contains(err.Error(), "未配置模型探测参数") {
		t.Errorf("未配置探测参数应报错: %v", err)
	}

	// 探测命令执行失败: 错误信息包含 stderr 摘要。
	if _, err := ListCLIModels(withProbe("fail")); err == nil || !strings.Contains(err.Error(), "登录已过期") {
		t.Errorf("探测失败应带输出摘要: %v", err)
	}

	// 命令不存在: 复用命令解析错误。
	if _, err := ListCLIModels(model.AIProvider{Kind: model.AIKindCLI, CLIAdapter: CLIAdapterCustom, CLICommand: "missing-agent-xyz"}); err == nil || !strings.Contains(err.Error(), "命令不存在") {
		t.Errorf("缺失命令应报错: %v", err)
	}
}
