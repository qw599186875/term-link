package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"termlink/backend/aix"
	"termlink/backend/model"
)

// TestAppCLIHelperProcess 作为本地 Agent CLI 测试替身(仅在环境变量标记时生效)。
func TestAppCLIHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_APP_CLI_HELPER") != "1" {
		return
	}
	data, _ := io.ReadAll(os.Stdin)
	if capture := os.Getenv("APP_CLI_CAPTURE"); capture != "" {
		_ = os.WriteFile(capture, data, 0o644)
	}
	switch os.Getenv("APP_CLI_SCENARIO") {
	case "ssh-suggest":
		fmt.Print("```bash\nls -la /tmp\n```\n完成")
	case "sql":
		fmt.Print("```sql\nSELECT 1;\n```\n这是生成的 SQL")
	case "version":
		fmt.Print("fakeagent 3.4.5\n")
	case "modellist":
		fmt.Print("MODEL\nmodel-a\nmodel-b\n")
	}
	os.Exit(0)
}

// cliTestProvider 构造以测试二进制自身作为假 CLI 的 Provider。
func cliTestProvider(t *testing.T, scenario string) model.AIProvider {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("GO_WANT_APP_CLI_HELPER", "1")
	t.Setenv("APP_CLI_SCENARIO", scenario)
	return model.AIProvider{
		Name: "本地假 Agent", Kind: model.AIKindCLI, CLIAdapter: aix.CLIAdapterCustom,
		CLICommand: exe, CLIArgs: []string{"-test.run=TestAppCLIHelperProcess", "--"},
		CLIModelsArgs: []string{"-test.run=TestAppCLIHelperProcess", "--", "models"},
	}
}

// writeAppFakeVersionScript 生成输出固定版本号的假命令脚本(跨平台)。
func writeAppFakeVersionScript(t *testing.T, version string) string {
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

func TestAIProviderSaveCLIValidation(t *testing.T) {
	a, st := newAIApp(t)

	if _, err := a.AIProviderSave(model.AIProvider{Name: "x", Kind: "unknown"}); err == nil || !strings.Contains(err.Error(), "不支持的 Provider 类型") {
		t.Errorf("未知类型应报错: %v", err)
	}
	if _, err := a.AIProviderSave(model.AIProvider{Name: "x", Kind: model.AIKindCLI, CLIAdapter: "nope"}); err == nil || !strings.Contains(err.Error(), "不支持的本地 Agent 适配器") {
		t.Errorf("未知适配器应报错: %v", err)
	}
	if _, err := a.AIProviderSave(model.AIProvider{Name: "x", Kind: model.AIKindCLI, CLIAdapter: aix.CLIAdapterCustom}); err == nil || !strings.Contains(err.Error(), "需要填写可执行命令") {
		t.Errorf("自定义适配器缺少命令应报错: %v", err)
	}

	// 保存 codebuddy 本地 Agent: 不需要 BaseURL, 模型可空, 密钥被清空。
	saved, err := a.AIProviderSave(model.AIProvider{
		Name: "我的 CodeBuddy", Preset: "cli-codebuddy", Kind: model.AIKindCLI,
		CLIAdapter: aix.CLIAdapterCodeBuddy, Model: "", APIKey: "sk-should-not-keep",
		CLIArgs:       []string{"-p", "--tools", "", "--model", "{model}"},
		CLIModelsArgs: []string{"--help"},
		TimeoutSecs:   120,
	})
	if err != nil {
		t.Fatalf("保存 CLI Provider 失败: %v", err)
	}
	if saved.ID == "" || saved.Kind != model.AIKindCLI || saved.CLIAdapter != aix.CLIAdapterCodeBuddy {
		t.Errorf("保存结果异常: %+v", saved)
	}
	if saved.BaseURL != "" || saved.HasKey || saved.APIKey != "" {
		t.Errorf("CLI Provider 不应保留 BaseURL/APIKey: %+v", saved)
	}
	if len(saved.CLIArgs) != 5 || saved.TimeoutSecs != 120 || !saved.IsDefault {
		t.Errorf("CLI 字段未保存: %+v", saved)
	}
	if len(saved.CLIModelsArgs) != 1 || saved.CLIModelsArgs[0] != "--help" {
		t.Errorf("CLI 模型探测参数未保存: %+v", saved.CLIModelsArgs)
	}
	raw, ok := st.AIProviderByID(saved.ID)
	if !ok {
		t.Fatal("未写入 store")
	}
	if raw.APIKey != "" {
		t.Errorf("CLI Provider 不应落盘 APIKey: %q", raw.APIKey)
	}
	if len(raw.CLIArgs) != 5 || raw.CLIAdapter != aix.CLIAdapterCodeBuddy {
		t.Errorf("store 中 CLI 配置异常: %+v", raw)
	}

	// 空适配器标识归一化为 custom, 且保留命令/参数/工作目录。
	saved2, err := a.AIProviderSave(model.AIProvider{
		Name: "自定义 Agent", Kind: model.AIKindCLI, CLIAdapter: "",
		CLICommand: "my-agent", CLIArgs: []string{"-p", "{prompt}"}, CLIWorkDir: `C:\agent-work`,
	})
	if err != nil {
		t.Fatalf("保存自定义 CLI Provider 失败: %v", err)
	}
	if saved2.CLIAdapter != aix.CLIAdapterCustom || saved2.CLICommand != "my-agent" || saved2.CLIWorkDir != `C:\agent-work` {
		t.Errorf("自定义 CLI 字段异常: %+v", saved2)
	}

	// 切回 HTTP Provider 时清空 CLI 字段并要求 BaseURL。
	edited, err := a.AIProviderSave(model.AIProvider{
		ID: saved.ID, Name: "改回 API", Kind: model.AIKindOpenAI, BaseURL: "https://api.example.com/v1",
		Model: "m1", CLIAdapter: aix.CLIAdapterCodeBuddy, CLICommand: "codebuddy", CLIArgs: []string{"-p"},
	})
	if err != nil {
		t.Fatalf("切回 HTTP 失败: %v", err)
	}
	if edited.CLIAdapter != "" || edited.CLICommand != "" || len(edited.CLIArgs) != 0 || len(edited.CLIModelsArgs) != 0 || edited.BaseURL == "" {
		t.Errorf("切回 HTTP 后 CLI 字段未清空: %+v", edited)
	}

	// 模型探测参数过长应被校验拦截。
	if _, err := a.AIProviderSave(model.AIProvider{
		Name: "超长探测参数", Kind: model.AIKindCLI, CLIAdapter: aix.CLIAdapterCustom, CLICommand: "agent",
		CLIModelsArgs: []string{strings.Repeat("a", 1001)},
	}); err == nil || !strings.Contains(err.Error(), "模型探测参数单项过长") {
		t.Errorf("超长模型探测参数应报错: %v", err)
	}
}

func TestAIProviderTestAndFetchModelsCLI(t *testing.T) {
	a, _ := newAIApp(t)

	// 命令不存在: 测试连接与拉取模型都给出可读错误。
	missing, err := a.AIProviderSave(model.AIProvider{
		Name: "缺失命令", Kind: model.AIKindCLI, CLIAdapter: aix.CLIAdapterCustom,
		CLICommand: "definitely-missing-agent-xyz",
	})
	if err != nil {
		t.Fatalf("save missing: %v", err)
	}
	res := a.AIProviderTest(missing.ID)
	if res.OK || !strings.Contains(res.Message, "命令不存在") {
		t.Errorf("缺失命令测试连接结果异常: %+v", res)
	}
	fm := a.AIProviderFetchModels(missing.ID)
	if fm.OK || !strings.Contains(fm.Message, "命令不存在") {
		t.Errorf("缺失命令拉取模型结果异常: %+v", fm)
	}

	// 存在可执行脚本: 测试连接返回版本与命令路径。
	script := writeAppFakeVersionScript(t, "3.4.5")
	okP, err := a.AIProviderSave(model.AIProvider{
		Name: "正常命令", Kind: model.AIKindCLI, CLIAdapter: aix.CLIAdapterCustom, CLICommand: script,
	})
	if err != nil {
		t.Fatalf("save ok: %v", err)
	}
	res = a.AIProviderTest(okP.ID)
	if !res.OK || !strings.Contains(res.Message, "本地 Agent 可用") || !strings.Contains(res.Message, "fakeagent 3.4.5") {
		t.Errorf("CLI Provider 测试连接结果异常: %+v", res)
	}

	// 模型探测: 解析出列表并写回 Provider 的模型列表。
	probeP, err := a.AIProviderSave(cliTestProvider(t, "modellist"))
	if err != nil {
		t.Fatalf("save probe provider: %v", err)
	}
	fm = a.AIProviderFetchModels(probeP.ID)
	if !fm.OK || fm.ModelCount != 2 || strings.Join(fm.Models, "|") != "model-a|model-b" {
		t.Errorf("CLI 模型探测结果异常: %+v", fm)
	}
	stored, ok := a.store.AIProviderByID(probeP.ID)
	if !ok || strings.Join(stored.Models, "|") != "model-a|model-b" {
		t.Errorf("探测到的模型未保存: %+v", stored.Models)
	}

	// 未配置模型探测参数的自定义 Agent: 给出可读提示而不报错崩溃。
	if savedCustom, err := a.AIProviderSave(model.AIProvider{
		Name: "无探测参数", Kind: model.AIKindCLI, CLIAdapter: aix.CLIAdapterCustom, CLICommand: script,
	}); err != nil {
		t.Fatalf("save custom: %v", err)
	} else if fm := a.AIProviderFetchModels(savedCustom.ID); fm.OK || !strings.Contains(fm.Message, "未配置模型探测参数") {
		t.Errorf("无探测参数应返回提示: %+v", fm)
	}
}

func TestAISqlAssistWithCLIProvider(t *testing.T) {
	a, _ := newAIApp(t)
	p := cliTestProvider(t, "sql")
	saved, err := a.AIProviderSave(p)
	if err != nil {
		t.Fatalf("save CLI provider: %v", err)
	}
	// 模型为空也应允许调用本地 Agent(使用 CLI 默认模型)。
	res, err := a.AISqlAssist(model.AISqlAssistRequest{
		Action: model.AISqlActionGenerate, Prompt: "查询所有用户", ProviderID: saved.ID,
	})
	if err != nil {
		t.Fatalf("AISqlAssist CLI: %v", err)
	}
	if !strings.Contains(res.Content, "SELECT 1") || !strings.Contains(res.SQL, "SELECT 1") {
		t.Errorf("SQL 助手返回异常: %+v", res)
	}
	if res.ProviderName != "本地假 Agent" {
		t.Errorf("ProviderName = %q", res.ProviderName)
	}
}

func TestAISshChatSuggestModeWithCLIProvider(t *testing.T) {
	a, _ := newAIApp(t)
	capture := filepath.Join(t.TempDir(), "capture.txt")
	t.Setenv("APP_CLI_CAPTURE", capture)
	p := cliTestProvider(t, "ssh-suggest")
	saved, err := a.AIProviderSave(p)
	if err != nil {
		t.Fatalf("save CLI provider: %v", err)
	}

	// 建议模式 + 未连接 SSH: 走纯文本建议, 从回复提取脚本卡片; 模型为空不报错。
	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "cli-sess-1", ProviderID: saved.ID, Mode: model.AISshModeSuggest, Prompt: "看下 /tmp 目录",
	})
	if err != nil {
		t.Fatalf("AISshChat CLI: %v", err)
	}
	if !strings.Contains(res.Content, "完成") || len(res.Commands) != 1 || res.Commands[0].Command != "ls -la /tmp" {
		t.Errorf("建议模式 CLI 返回异常: %+v", res)
	}
	if res.Mode != model.AISshModeSuggest || res.ProviderName != "本地假 Agent" {
		t.Errorf("结果元信息异常: %+v", res)
	}

	// 第二轮携带历史: 假 CLI 收到完整对话文本(用户/助手历史)。
	if _, err := a.AISshChat(model.AISshRequest{
		SessionKey: "cli-sess-1", ProviderID: saved.ID, Mode: model.AISshModeSuggest, Prompt: "继续说明",
	}); err != nil {
		t.Fatalf("AISshChat CLI 2: %v", err)
	}
	raw, err := os.ReadFile(capture)
	if err != nil {
		t.Fatalf("读取 CLI 输入捕获: %v", err)
	}
	got := string(raw)
	for _, want := range []string{"【用户】\n看下 /tmp 目录", "【助手】", "ls -la /tmp", "【用户】\n继续说明"} {
		if !strings.Contains(got, want) {
			t.Errorf("CLI 第二轮输入缺少 %q: %q", want, got)
		}
	}

	// 标准模式未连接: 应报“需要已连接的 SSH 会话”, 而不是“未配置默认模型”。
	if _, err := a.AISshChat(model.AISshRequest{
		SessionKey: "cli-sess-2", ProviderID: saved.ID, Mode: model.AISshModeStandard, Prompt: "hi", ConnID: "",
	}); err == nil || !strings.Contains(err.Error(), "标准/全权限模式需要已连接的 SSH 会话") {
		t.Errorf("标准模式未连接应报连接错误: %v", err)
	}
}
