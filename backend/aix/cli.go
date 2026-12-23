package aix

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"termlink/backend/model"
)

// ---- 本地 AI Agent CLI(无头模式) ----
// 设计要点:
//   - 作为 Provider 的一种类型(kind=cli), 统一用于 SSH 助手 / SQL 助手;
//   - CLI 只当作"对话后端": 适配器默认参数禁用其自带工具, 远程命令仍由 NextTerm 的工具循环
//     (ssh_exec / skill_load)执行, 因此只读自动执行、写操作脚本卡片、危险命令确认、技能机制全部沿用;
//   - 工具调用通过提示词约定 JSON 协议: 模型输出 {"content":"...","tool_calls":[...]}, 本轮结束后
//     把完整对话历史(含工具结果)展平后整体传给 CLI(无状态单次调用), 不依赖 CLI 自身会话;
//   - 优先使用 stdin 传提问(避免 Windows 命令行 32K 字符上限), 需要位置参数的适配器用 {prompt} 占位符;
//   - 默认在每次调用新建的临时空目录中执行, 避免 Agent 读取/改动项目文件; 进程取消时结束整棵进程树。

// 本地 Agent 适配器标识。
const (
	CLIAdapterCodeBuddy = "codebuddy"
	CLIAdapterQoder     = "qoder"
	CLIAdapterDSH       = "dsh"
	CLIAdapterDoubao    = "doubao"
	CLIAdapterQwen      = "qwen"
	CLIAdapterKimi      = "kimi"
	CLIAdapterZCode     = "zcode"
	CLIAdapterTrae      = "traecli"
	CLIAdapterMCode     = "mcode"
	CLIAdapterStep      = "step"
	CLIAdapterMiMo      = "mimo"
	CLIAdapterCodeArts  = "codearts"
	CLIAdapterCustom    = "custom"
)

const (
	cliMaxStdoutBytes = 4 << 20  // 标准输出最大保留(4MB), 防止异常 CLI 输出撑爆内存
	cliMaxStderrBytes = 64 << 10 // 标准错误最大保留(64KB), 仅用于错误提示
	/// cliMaxArgBytes 单个命令行参数上限(保守值, Windows 整条命令行上限约 32767 字符)。
	cliMaxArgBytes = 28000
	cliTestTimeout = 15 * time.Second
)

// CLIAdapter 本地 Agent CLI 适配器定义。
type CLIAdapter struct {
	ID       string   // 适配器标识
	Name     string   // 展示名称
	Commands []string // 候选可执行命令(按顺序探测, 留空表示必须由用户填写 CLICommand)
	// Args 默认参数模板; 占位符: {prompt} 提问参数, {model} 模型, {systemFile} 系统提示词临时文件路径。
	// 模板不含 {prompt} 时提问经标准输入传入; {model} 为空时自动省略 {model} 及其前一个选项参数。
	Args []string
	// ListModelsArgs 模型探测参数(可选): ["--help"] 从帮助文本的 Currently supported 列表解析,
	// ["--list-models"] 从逐行输出解析; 空表示不支持自动探测(可由 Provider 的 CLIModelsArgs 覆盖)。
	ListModelsArgs []string
	Install        string // 安装/登录提示
}

// cliAdapters 内置国产 AI Agent CLI 适配器(命令参数按 2026-12 官方文档核对, 版本变化时可在 Provider 中改参数模板)。
var cliAdapters = []CLIAdapter{
	{
		ID:       CLIAdapterCodeBuddy,
		Name:     "CodeBuddy / WorkBuddy Code (CLI)",
		Commands: []string{"codebuddy", "cbc"},
		Args: []string{
			"-p", "--output-format", "text", "--no-session-persistence",
			"--tools", "", "--system-prompt-file", "{systemFile}", "--model", "{model}",
		},
		ListModelsArgs: []string{"--help"},
		Install:        "需先安装并登录 CodeBuddy Code CLI（npm i -g @tencent-ai/codebuddy-code；WorkBuddy Code CLI 同命令 codebuddy / cbc）",
	},
	{
		ID:       CLIAdapterQoder,
		Name:     "Qoder CLI",
		Commands: []string{"qoder", "qodercli"},
		Args: []string{
			"-p", "--output-format", "text", "--no-session-persistence",
			"--tools", "", "--model", "{model}",
		},
		ListModelsArgs: []string{"--list-models"},
		Install:        "需先安装并登录 Qoder CLI（命令 qoder，旧版命令为 qodercli）",
	},
	{
		ID:       CLIAdapterDSH,
		Name:     "DeepSeek Harness (dsh)",
		Commands: []string{"dsh"},
		Args: []string{
			"--profile", "headless", "--permission-mode", "read-only", "--approval-policy", "never",
		},
		Install: "需先安装 DeepSeek Harness（npx @deepseek-ai/dsh 或全局安装 dsh）并在 profile 中配置模型密钥",
	},
	{
		ID:       CLIAdapterDoubao,
		Name:     "豆包 Doubao CLI",
		Commands: []string{"doubao"},
		Args:     []string{"-p"},
		Install:  "需先安装并登录豆包 CLI（npm i -g @bytedance/doubao-cli，首次运行 doubao login）；若你的版本要求位置参数，把参数模板改为 [\"-p\",\"{prompt}\"]",
	},
	{
		ID:       CLIAdapterQwen,
		Name:     "Qwen Code",
		Commands: []string{"qwen"},
		Args:     []string{"-p", "{prompt}", "--approval-mode", "plan", "-m", "{model}"},
		Install:  "需先安装并登录 Qwen Code（npm i -g @qwen-code/qwen-code）",
	},
	{
		ID:       CLIAdapterKimi,
		Name:     "Kimi Code",
		Commands: []string{"kimi"},
		Args:     []string{"-p", "{prompt}", "-m", "{model}"},
		Install:  "需先安装并登录 Kimi Code（命令 kimi）",
	},
	{
		ID:       CLIAdapterZCode,
		Name:     "智谱 ZCode",
		Commands: []string{"zcode"},
		Args:     []string{"--prompt", "{prompt}", "--mode", "plan"},
		Install:  "需先安装并登录智谱 ZCode（命令 zcode）",
	},
	{
		ID:       CLIAdapterTrae,
		Name:     "TRAE CLI",
		Commands: []string{"traecli"},
		Args:     []string{"exec", "{prompt}", "-s", "read-only", "-m", "{model}"},
		Install:  "需先安装并登录 TRAE CLI（命令 traecli）",
	},
	{
		ID:       CLIAdapterMCode,
		Name:     "MiniMax Code",
		Commands: []string{"mcode"},
		Args:     []string{"exec", "{prompt}", "--model", "{model}"},
		Install:  "需先安装并登录 MiniMax Code（命令 mcode）",
	},
	{
		ID:       CLIAdapterStep,
		Name:     "阶跃 Step Code",
		Commands: []string{"step"},
		Args:     []string{"-p", "{prompt}", "--tools", "read,grep,find,ls", "--model", "{model}"},
		Install:  "需先安装并登录阶跃 Step Code（命令 step）",
	},
	{
		ID:       CLIAdapterMiMo,
		Name:     "小米 MiMo Code",
		Commands: []string{"mimo"},
		Args:     []string{"run", "{prompt}", "--agent", "plan", "-m", "{model}"},
		Install:  "需先安装并登录小米 MiMo Code（命令 mimo）",
	},
	{
		ID:       CLIAdapterCodeArts,
		Name:     "华为 CodeArts",
		Commands: []string{"codearts"},
		Args:     []string{"run", "{prompt}", "--agent", "plan", "-m", "{model}"},
		Install:  "需先安装并登录华为 CodeArts（命令 codearts）",
	},
	{
		ID:      CLIAdapterCustom,
		Name:    "自定义本地 Agent CLI",
		Install: "自定义本地 Agent：需填写可执行命令；参数模板可选，不含 {prompt} 时提问经标准输入传入",
	},
}

// CLIAdapters 返回内置适配器列表副本。
func CLIAdapters() []CLIAdapter {
	out := make([]CLIAdapter, len(cliAdapters))
	copy(out, cliAdapters)
	return out
}

// CLIAdapterByID 按标识查找适配器; 空标识视为 custom(自定义)。
func CLIAdapterByID(id string) (CLIAdapter, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = CLIAdapterCustom
	}
	for _, a := range cliAdapters {
		if a.ID == id {
			return a, true
		}
	}
	return CLIAdapter{}, false
}

// CLIClient 本地 Agent CLI 对话客户端(实现 ChatClient 接口)。
type CLIClient struct {
	provider   model.AIProvider
	adapter    CLIAdapter
	command    string   // 解析后的可执行命令(完整路径或 PATH 中的命令)
	argsTpl    []string // 实际使用的参数模板
	modelsArgs []string // 实际使用的模型探测参数(空表示不支持自动探测)
	callSeq    atomic.Int64
}

// NewCLIClient 根据 Provider 配置构造本地 Agent CLI 客户端。
// 会解析可执行命令与适配器; 参数模板为空时使用适配器默认值。
func NewCLIClient(p model.AIProvider) (*CLIClient, error) {
	adapter, ok := CLIAdapterByID(p.CLIAdapter)
	if !ok {
		return nil, fmt.Errorf("未知的本地 Agent 适配器: %s", p.CLIAdapter)
	}
	cmd := strings.Trim(strings.TrimSpace(p.CLICommand), "\"")
	if cmd != "" {
		resolved, err := resolveCLICommand(cmd)
		if err != nil {
			msg := err.Error()
			if adapter.Install != "" {
				msg += "；" + adapter.Install
			}
			return nil, errors.New(msg)
		}
		cmd = resolved
	} else {
		if len(adapter.Commands) == 0 {
			return nil, errors.New("自定义本地 Agent 需要填写可执行命令")
		}
		for _, name := range adapter.Commands {
			if resolved, err := resolveCLICommand(name); err == nil {
				cmd = resolved
				break
			}
		}
		if cmd == "" {
			msg := fmt.Sprintf("未找到本地 Agent 命令（%s）", strings.Join(adapter.Commands, " / "))
			if adapter.Install != "" {
				msg += "；" + adapter.Install
			}
			return nil, errors.New(msg)
		}
	}
	tpl := p.CLIArgs
	if len(tpl) == 0 {
		tpl = adapter.Args
	}
	for _, a := range tpl {
		if len(a) > cliMaxArgBytes {
			return nil, errors.New("本地 Agent 参数模板单项过长，请缩短参数")
		}
	}
	// 模型探测参数: Provider 显式配置优先, 否则用适配器默认值。
	modelsArgs := p.CLIModelsArgs
	if len(modelsArgs) == 0 {
		modelsArgs = adapter.ListModelsArgs
	}
	return &CLIClient{
		provider:   p,
		adapter:    adapter,
		command:    cmd,
		argsTpl:    append([]string(nil), tpl...),
		modelsArgs: append([]string(nil), modelsArgs...),
	}, nil
}

// resolveCLICommand 解析可执行命令: 带路径时按文件校验(Windows 补全常见可执行扩展名), 否则查 PATH。
func resolveCLICommand(cmd string) (string, error) {
	cmd = strings.Trim(strings.TrimSpace(cmd), "\"")
	if cmd == "" {
		return "", errors.New("本地 Agent 可执行命令为空")
	}
	if strings.ContainsAny(cmd, `/\`) || filepath.IsAbs(cmd) {
		if resolved, ok := lookupCLIFile(cmd); ok {
			return resolved, nil
		}
		return "", fmt.Errorf("本地 Agent 命令不存在: %s", cmd)
	}
	if resolved, err := exec.LookPath(cmd); err == nil {
		return resolved, nil
	}
	return "", fmt.Errorf("本地 Agent 命令不存在: %s", cmd)
}

// lookupCLIFile 校验文件路径是否存在; Windows 下补全 .exe/.cmd/.bat 扩展名。
func lookupCLIFile(path string) (string, bool) {
	exts := []string{""}
	if filepath.Ext(path) == "" {
		// 无扩展名时依次尝试常见可执行扩展名; 非 Windows 保留原路径。
		exeExts := cliExecutableExts()
		exts = append(exts, exeExts...)
	}
	for _, ext := range exts {
		p := path + ext
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	return "", false
}

// TestCLIProvider 检测本地 Agent 是否可用: 解析命令并执行 --version, 返回版本与路径。
func TestCLIProvider(p model.AIProvider) (string, error) {
	c, err := NewCLIClient(p)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), cliTestTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.command, "--version")
	configureCLIProcess(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &outBuf, limit: cliMaxStderrBytes}
	cmd.Stderr = &limitedBuffer{buf: &errBuf, limit: cliMaxStderrBytes}
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return "", fmt.Errorf("检测本地 Agent 超时（%s）", c.adapter.Name)
	}
	ver := firstNonEmptyLine(outBuf.String(), errBuf.String())
	ver = strings.TrimSpace(stripANSI(ver))
	if runErr != nil && ver == "" {
		return "", fmt.Errorf("本地 Agent 命令无法执行（%s）: %v", c.command, runErr)
	}
	if ver == "" {
		ver = "版本未知"
	}
	return fmt.Sprintf("本地 Agent 可用：%s（%s），命令 %s", c.adapter.Name, truncateRunes(ver, 120), c.command), nil
}

// cliArgValues 参数模板占位符取值。
type cliArgValues struct {
	Prompt     string
	Model      string
	SystemFile string
}

// expandCLIArgs 展开参数模板: 替换占位符; 模型为空时自动省略 {model} 及其前一个选项参数。
func expandCLIArgs(tpl []string, v cliArgValues) ([]string, error) {
	out := make([]string, 0, len(tpl))
	for _, tok := range tpl {
		if strings.Contains(tok, "{model}") && strings.TrimSpace(v.Model) == "" {
			// 纯占位符({model}) 时连同前一个选项参数(如 --model / -m)一起省略;
			// 形如 --model={model} 只省略自身。
			if tok == "{model}" && len(out) > 0 {
				prev := out[len(out)-1]
				if strings.HasPrefix(prev, "-") && !strings.ContainsAny(prev, " {") {
					out = out[:len(out)-1]
				}
			}
			continue
		}
		rep := tok
		rep = strings.ReplaceAll(rep, "{prompt}", v.Prompt)
		rep = strings.ReplaceAll(rep, "{model}", v.Model)
		rep = strings.ReplaceAll(rep, "{systemFile}", v.SystemFile)
		if len(rep) > cliMaxArgBytes {
			return nil, fmt.Errorf("本地 Agent 单个参数长度超过 %d 字节（Windows 命令行上限约 32000 字符）；"+
				"请改用支持标准输入的适配器（如 CodeBuddy/Qoder/dsh），或在参数模板中使用 {prompt} 以外的 stdin 方式，或清空任务开始新对话", cliMaxArgBytes)
		}
		out = append(out, rep)
	}
	return out, nil
}

// templateUsesPlaceholder 判断参数模板是否使用了指定占位符。
func templateUsesPlaceholder(tpl []string, ph string) bool {
	for _, a := range tpl {
		if strings.Contains(a, ph) {
			return true
		}
	}
	return false
}

// Chat 实现 ChatClient 接口: 以无头单次模式调用本地 Agent CLI。
// 带工具时按 JSON 协议解析 tool_calls(不解析成功则按普通文本返回); 不带工具时直接返回stdout文本。
func (c *CLIClient) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	return c.chat(ctx, req, nil)
}

// ChatStream 实现 StreamingChatClient: CLI 无头模式无法逐 token, 运行中把 stdout 作为过程进度节流推送,
// 结束后仍按原有协议解析, 把最终结果作为 content 增量补发。协议 JSON 不会出现在过程文本中。
func (c *CLIClient) ChatStream(ctx context.Context, req ChatRequest, sink StreamSink) (*ChatResponse, error) {
	return c.chat(ctx, req, sink)
}

// chat 执行一次 CLI 无头调用; sink 非空时推送过程进度与最终文本。
func (c *CLIClient) chat(ctx context.Context, req ChatRequest, sink StreamSink) (*ChatResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	modelName := strings.TrimSpace(req.Model)
	if modelName == "" {
		modelName = strings.TrimSpace(c.provider.Model)
	}
	hasTools := len(req.Tools) > 0

	system, transcript := flattenCLIChat(req.Messages)
	if hasTools {
		if system != "" {
			system += "\n\n"
		}
		system += cliToolProtocol(req.Tools)
	}
	useSystemFile := templateUsesPlaceholder(c.argsTpl, "{systemFile}")
	prompt := transcript
	if !useSystemFile && strings.TrimSpace(system) != "" {
		prompt = system + "\n\n【本次对话】\n" + transcript
	}
	if strings.TrimSpace(prompt) == "" {
		return nil, errors.New("本地 Agent 请求内容为空")
	}

	// 工作目录: 指定则使用, 否则每次调用新建临时空目录。
	workDir := strings.TrimSpace(c.provider.CLIWorkDir)
	var cleanups []func()
	defer func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}()
	if workDir == "" {
		dir, err := os.MkdirTemp("", "termlink-agent-")
		if err != nil {
			return nil, fmt.Errorf("创建本地 Agent 临时目录失败: %w", err)
		}
		workDir = dir
		d := dir
		cleanups = append(cleanups, func() { _ = os.RemoveAll(d) })
	} else if st, err := os.Stat(workDir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("本地 Agent 工作目录不存在: %s", workDir)
	}

	// 系统提示词临时文件(仅适配器模板使用了 {systemFile}).
	systemFile := ""
	if useSystemFile {
		f, err := os.CreateTemp("", "termlink-agent-sys-*.txt")
		if err != nil {
			return nil, fmt.Errorf("创建系统提示词临时文件失败: %w", err)
		}
		systemFile = f.Name()
		_, werr := f.WriteString(system)
		cerr := f.Close()
		sf := systemFile
		cleanups = append(cleanups, func() { _ = os.Remove(sf) })
		if werr != nil || cerr != nil {
			return nil, errors.New("写入系统提示词临时文件失败")
		}
	}

	args, err := expandCLIArgs(c.argsTpl, cliArgValues{Prompt: prompt, Model: modelName, SystemFile: systemFile})
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(c.command, args...)
	cmd.Dir = workDir
	configureCLIProcess(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	// 使用位置参数传递提问时不再写 stdin(避免部分 CLI 把管道内容当作额外上下文); 否则经 stdin 传入。
	if !templateUsesPlaceholder(c.argsTpl, "{prompt}") {
		cmd.Stdin = strings.NewReader(prompt)
	}
	var outBuf, errBuf bytes.Buffer
	stdoutWriter := &limitedBuffer{buf: &outBuf, limit: cliMaxStdoutBytes}
	var progress *cliProgressWriter
	if sink != nil {
		progress = &cliProgressWriter{sink: sink}
		stdoutWriter.onWrite = func(p []byte) { _, _ = progress.Write(p) }
	}
	cmd.Stdout = stdoutWriter
	cmd.Stderr = &limitedBuffer{buf: &errBuf, limit: cliMaxStderrBytes}

	runErr := runCLIProcess(ctx, cmd)
	if progress != nil {
		progress.Flush()
	}
	stdout := cleanCLIOutput(outBuf.String())
	stderr := cleanCLIOutput(errBuf.String())
	if runErr != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("本地 Agent 调用已取消: %w", ctx.Err())
		}
		detail := stderr
		if detail == "" {
			detail = stdout
		}
		if detail == "" {
			return nil, fmt.Errorf("本地 Agent（%s）执行失败: %w", c.adapter.Name, runErr)
		}
		return nil, fmt.Errorf("本地 Agent（%s）执行失败: %w；输出: %s", c.adapter.Name, runErr, truncateRunes(detail, 400))
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("本地 Agent 调用已取消: %w", ctx.Err())
	}
	if stdout == "" {
		if stderr != "" {
			return nil, fmt.Errorf("本地 Agent（%s）未返回内容: %s", c.adapter.Name, truncateRunes(stderr, 400))
		}
		return nil, fmt.Errorf("本地 Agent（%s）未返回任何内容", c.adapter.Name)
	}

	resp := &ChatResponse{Model: modelName}
	if hasTools {
		if content, calls, ok := parseCLIToolReply(stdout, req.Tools); ok {
			resp.Content = content
			for i := range calls {
				calls[i].ID = fmt.Sprintf("cli_call_%d", c.callSeq.Add(1))
				calls[i].Type = "function"
			}
			resp.ToolCalls = calls
			if sink != nil && content != "" {
				sink(StreamEvent{Kind: StreamKindContent, Delta: content})
			}
			return resp, nil
		}
	}
	resp.Content = stdout
	if sink != nil && stdout != "" {
		sink(StreamEvent{Kind: StreamKindContent, Delta: stdout})
	}
	return resp, nil
}

// flattenCLIChat 把完整对话展平为系统提示词与对话文本(适配无状态 CLI 单次调用)。
func flattenCLIChat(msgs []ChatMessage) (system, transcript string) {
	var sysParts, parts []string
	for _, m := range msgs {
		switch m.Role {
		case "system":
			if s := strings.TrimSpace(m.Content); s != "" {
				sysParts = append(sysParts, s)
			}
		case "user":
			parts = append(parts, "【用户】\n"+strings.TrimSpace(m.Content))
		case "assistant":
			var b strings.Builder
			b.WriteString("【助手】")
			if c := strings.TrimSpace(m.Content); c != "" {
				b.WriteString("\n" + c)
			}
			for _, tc := range m.ToolCalls {
				b.WriteString("\n【工具调用】" + tc.Function.Name + " " + tc.Function.Arguments)
			}
			parts = append(parts, b.String())
		case "tool":
			label := "【工具结果】"
			if id := strings.TrimSpace(m.ToolCallID); id != "" {
				label = "【工具结果 " + id + "】"
			}
			parts = append(parts, label+"\n"+strings.TrimSpace(m.Content))
		default:
			if s := strings.TrimSpace(m.Content); s != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(sysParts, "\n\n"), strings.Join(parts, "\n\n")
}

// cliToolProtocol 生成工具调用 JSON 协议说明(附带可用工具名、描述与参数 Schema)。
func cliToolProtocol(tools []Tool) string {
	var b strings.Builder
	b.WriteString("【工具调用协议（必须严格遵守，优先于其它回复格式要求）】\n")
	b.WriteString("你只能输出一个 JSON 对象本身，不要输出 JSON 之外的任何文字，也不要使用 ``` 代码块。格式：\n")
	b.WriteString(`{"content":"给用户的说明文字（可为空）","tool_calls":[{"name":"工具名","arguments":{...}}]}` + "\n")
	b.WriteString("- 需要查询或执行操作时填写 tool_calls（arguments 必须是符合下方参数 Schema 的 JSON 对象）；不需要调用工具时省略 tool_calls，最终回复写在 content 中。\n")
	b.WriteString("- 工具由 NextTerm 在目标服务器执行，结果会以下一条【工具结果】消息返回给你，然后再输出下一个 JSON 对象。\n")
	b.WriteString("- 不要使用你本机的工具，也不要编造命令输出；一次可以返回多个 tool_calls。\n")
	b.WriteString("可用工具：\n")
	for _, t := range tools {
		def := t.Function
		b.WriteString("- ")
		b.WriteString(def.Name)
		b.WriteString("：")
		b.WriteString(def.Description)
		b.WriteString("\n  参数 JSON Schema：")
		b.WriteString(string(def.Parameters))
		b.WriteString("\n")
	}
	return b.String()
}

// parseCLIToolReply 解析 CLI 模型回复中的 JSON 工具协议。
// 返回 ok=false 表示不是协议 JSON(调用方按普通文本处理); 未知工具名会被过滤。
func parseCLIToolReply(raw string, tools []Tool) (content string, calls []ToolCall, ok bool) {
	text := strings.TrimSpace(raw)
	// 去掉整体包裹的代码块标记。
	if strings.HasPrefix(text, "```") {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			body := strings.TrimSpace(text[i+1:])
			if strings.HasSuffix(body, "```") {
				body = strings.TrimSpace(strings.TrimSuffix(body, "```"))
			}
			text = body
		}
	}
	start := strings.IndexByte(text, '{')
	end := strings.LastIndexByte(text, '}')
	if start < 0 || end <= start {
		return "", nil, false
	}
	cand := text[start : end+1]
	var parsed struct {
		Content   string `json:"content"`
		ToolCalls []struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Function  *struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	}
	if err := json.Unmarshal([]byte(cand), &parsed); err != nil {
		return "", nil, false
	}
	// 至少要包含协议字段之一, 避免把普通 JSON 输出误当成协议回复。
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(cand), &keys); err != nil {
		return "", nil, false
	}
	_, hasContent := keys["content"]
	_, hasCalls := keys["tool_calls"]
	if !hasContent && !hasCalls {
		return "", nil, false
	}

	allowed := make(map[string]struct{}, len(tools))
	for _, t := range tools {
		allowed[t.Function.Name] = struct{}{}
	}
	for _, tc := range parsed.ToolCalls {
		name := strings.TrimSpace(tc.Name)
		argsRaw := tc.Arguments
		if tc.Function != nil {
			if name == "" {
				name = strings.TrimSpace(tc.Function.Name)
			}
			if len(argsRaw) == 0 || string(argsRaw) == "null" {
				argsRaw = tc.Function.Arguments
			}
		}
		if name == "" {
			continue
		}
		if _, exist := allowed[name]; !exist {
			continue
		}
		calls = append(calls, ToolCall{Function: ToolFunction{Name: name, Arguments: normalizeCLIArguments(argsRaw)}})
	}
	return parsed.Content, calls, true
}

// normalizeCLIArguments 规范化工具参数为 JSON 对象文本; 兼容 arguments 为 JSON 字符串的形式。
func normalizeCLIArguments(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return "{}"
	}
	if strings.HasPrefix(s, "\"") {
		var str string
		if err := json.Unmarshal(raw, &str); err == nil {
			s = strings.TrimSpace(str)
			if s == "" {
				return "{}"
			}
		}
	}
	if json.Valid([]byte(s)) {
		var buf bytes.Buffer
		if json.Compact(&buf, []byte(s)) == nil {
			return buf.String()
		}
		return s
	}
	// 非法 JSON 原样返回, 由上层工具参数解析生成 blocked 错误步骤。
	return s
}

// limitedBuffer 限制保留字节数的写入缓冲(超出部分丢弃但返回完整写入长度)。
type limitedBuffer struct {
	buf   *bytes.Buffer
	limit int
	// onWrite 可选增量回调(收到实际写入的字节, 用于流式过程进度)。
	onWrite func([]byte)
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	written := p
	if room := b.limit - b.buf.Len(); room > 0 {
		if len(p) <= room {
			b.buf.Write(p)
		} else {
			b.buf.Write(p[:room])
			written = p[:room]
		}
	} else {
		written = nil
	}
	if b.onWrite != nil && len(written) > 0 {
		b.onWrite(written)
	}
	return len(p), nil
}

// cliProgressWriter 把本地 Agent 的 stdout 节流后作为过程进度推送。
// 输出以 { / ` / [ 开头时视为工具协议 JSON, 不展示原文(避免过程区出现大段 JSON)。
type cliProgressWriter struct {
	sink       StreamSink
	decided    bool
	suppressed bool
	pending    strings.Builder
	lastEmit   time.Time
}

func (w *cliProgressWriter) Write(p []byte) (int, error) {
	if !w.decided {
		trimmed := strings.TrimLeft(string(p), " \t\r\n")
		if trimmed != "" {
			w.decided = true
			switch trimmed[0] {
			case '{', '[', '`':
				w.suppressed = true
			}
		}
	}
	if w.suppressed {
		return len(p), nil
	}
	w.pending.WriteString(stripANSI(string(p)))
	if time.Since(w.lastEmit) >= 80*time.Millisecond {
		w.Flush()
	}
	return len(p), nil
}

// Flush 把累积的进度文本作为一个事件发出。
func (w *cliProgressWriter) Flush() {
	if w.pending.Len() == 0 {
		return
	}
	text := w.pending.String()
	w.pending.Reset()
	w.lastEmit = time.Now()
	if w.sink != nil && text != "" {
		w.sink(StreamEvent{Kind: "progress", Delta: text})
	}
}

var cliANSIPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*(\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// stripANSI 去掉终端颜色/控制转义序列。
func stripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	return cliANSIPattern.ReplaceAllString(s, "")
}

// cleanCLIOutput 清理 CLI 输出: 去 ANSI、BOM 与首尾空白。
func cleanCLIOutput(s string) string {
	s = stripANSI(s)
	s = strings.TrimPrefix(s, "\ufeff")
	return strings.TrimSpace(s)
}

// firstNonEmptyLine 返回文本中第一行非空内容。
func firstNonEmptyLine(parts ...string) string {
	for _, p := range parts {
		for _, line := range strings.Split(p, "\n") {
			if l := strings.TrimSpace(line); l != "" {
				return l
			}
		}
	}
	return ""
}

// ---- 本地 Agent 可选模型探测 ----

const (
	// cliModelsTimeout 模型探测命令(--help / --list-models)的超时时间。
	cliModelsTimeout = 20 * time.Second
	// cliMaxModels 模型列表上限, 防止异常输出生成超大列表。
	cliMaxModels = 200
)

var (
	// cliSupportedModelsRe 匹配帮助文本中的可选模型列表(如 CodeBuddy --help 的 "Currently supported: (a, b, c)")。
	cliSupportedModelsRe = regexp.MustCompile(`(?is)Currently\s+supported\s*:\s*\(([^)]*)\)`)
	// cliModelIDRe 模型 ID 允许的字符(字母数字与常见分隔符); 用于过滤说明文字/表头。
	cliModelIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+\-\[\]]*$`)
	// cliModelSkipLineRe 逐行解析时整行跳过的说明/告警行(注意不要用 models? 前缀匹配, 否则会误伤 model-a 这类模型 ID)。
	cliModelSkipLineRe = regexp.MustCompile(`(?i)^\s*(warning|warn|error|info|note|usage|tip|examples?|available|supported|no\s+models?)\b`)
	// cliHelpTextHintRe 典型帮助文本特征; 帮助文本未列出可选模型时不再逐行解析, 避免把子命令名误当模型。
	cliHelpTextHintRe = regexp.MustCompile(`(?m)^\s*(Usage|Options|Commands|Arguments):`)
)

// cliModelHeaderWords 逐行解析时需跳过的表头单元格(小写)。
var cliModelHeaderWords = map[string]bool{
	"model": true, "models": true, "modelid": true, "model-id": true,
	"name": true, "id": true, "default": true, "current": true,
}

// ListCLIModels 探测本地 Agent 可选模型: 运行适配器默认(或 Provider 覆盖)的模型探测参数并解析输出。
// 支持两类输出: 帮助文本的 "Currently supported: (...)" 列表, 以及逐行模型列表(如 --list-models)。
func ListCLIModels(p model.AIProvider) ([]string, error) {
	c, err := NewCLIClient(p)
	if err != nil {
		return nil, err
	}
	if len(c.modelsArgs) == 0 {
		return nil, fmt.Errorf("本地 Agent（%s）未配置模型探测参数，可在 Provider 配置中填写「模型探测参数」（如 [\"--list-models\"] 或 [\"--help\"]），或手动填写模型名", c.adapter.Name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cliModelsTimeout)
	defer cancel()
	// 探测命令在独立临时目录执行, 避免受当前工作区影响。
	workDir, err := os.MkdirTemp("", "termlink-agent-models-")
	if err != nil {
		return nil, fmt.Errorf("创建本地 Agent 临时目录失败: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	cmd := exec.CommandContext(ctx, c.command, c.modelsArgs...)
	cmd.Dir = workDir
	configureCLIProcess(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &outBuf, limit: cliMaxStdoutBytes}
	cmd.Stderr = &limitedBuffer{buf: &errBuf, limit: cliMaxStderrBytes}
	runErr := runCLIProcess(ctx, cmd)
	stdout := cleanCLIOutput(outBuf.String())
	stderr := cleanCLIOutput(errBuf.String())
	if ctx.Err() != nil {
		return nil, fmt.Errorf("探测本地 Agent 可选模型超时（%s）", c.adapter.Name)
	}
	if models := parseCLIModelList(stdout + "\n" + stderr); len(models) > 0 {
		return models, nil
	}
	// 未解析到模型时给出可读原因: 优先展示账号/额度类警告或错误输出。
	detail := firstCLIModelsDetail(stdout, stderr)
	if runErr != nil {
		if detail != "" {
			return nil, fmt.Errorf("探测本地 Agent 可选模型失败（%s）: %v；输出: %s", c.adapter.Name, runErr, truncateRunes(detail, 300))
		}
		return nil, fmt.Errorf("探测本地 Agent 可选模型失败（%s）: %v", c.adapter.Name, runErr)
	}
	if detail != "" {
		return nil, fmt.Errorf("未探测到可选模型（%s）: %s", c.adapter.Name, truncateRunes(detail, 300))
	}
	return nil, fmt.Errorf("未探测到可选模型（%s）；可手动填写模型名，或在 Provider 中调整「模型探测参数」", c.adapter.Name)
}

// firstCLIModelsDetail 从探测输出中挑出最有用的说明行(告警/错误优先, 否则首行非空内容)。
func firstCLIModelsDetail(parts ...string) string {
	for _, p := range parts {
		for _, line := range strings.Split(p, "\n") {
			l := strings.TrimSpace(stripANSI(line))
			if l == "" {
				continue
			}
			lower := strings.ToLower(l)
			if strings.HasPrefix(lower, "warning") || strings.HasPrefix(lower, "warn") ||
				strings.HasPrefix(lower, "error") || strings.Contains(lower, "no models") {
				return l
			}
		}
	}
	return firstNonEmptyLine(parts...)
}

// parseCLIModelList 解析模型探测输出为模型 ID 列表(去重保序, 最多 cliMaxModels 个)。
// 识别两种格式:
//  1. 帮助文本中的 "Currently supported: (a, b, c)" 括号列表;
//  2. 逐行模型列表(如 qoder --list-models 的 MODEL 表头 + 每行第一列)。
func parseCLIModelList(output string) []string {
	text := strings.ReplaceAll(stripANSI(output), "\r\n", "\n")
	seen := map[string]bool{}
	out := make([]string, 0, 16)
	add := func(raw string) {
		m := strings.TrimSpace(raw)
		m = strings.Trim(m, "*`\"'")
		if m == "" || len(m) > 120 || strings.HasSuffix(m, ":") || strings.HasSuffix(m, ",") {
			return
		}
		if !cliModelIDRe.MatchString(m) || seen[m] {
			return
		}
		seen[m] = true
		out = append(out, m)
	}
	// 1) 帮助文本中的 "Currently supported: (...)"
	if matches := cliSupportedModelsRe.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		for _, match := range matches {
			for _, part := range strings.Split(match[1], ",") {
				add(part)
				if len(out) >= cliMaxModels {
					return out
				}
			}
		}
		return out
	}
	// 帮助文本但未列出可选模型: 不逐行解析, 避免把子命令/选项名误当模型。
	if cliHelpTextHintRe.MatchString(text) {
		return out
	}
	// 2) 逐行模型列表
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || cliModelSkipLineRe.MatchString(line) {
			continue
		}
		// 去掉列表项前缀(* / -)
		line = strings.TrimSpace(strings.TrimLeft(line, "*- "))
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		cand := fields[0]
		if cliModelHeaderWords[strings.ToLower(cand)] {
			continue
		}
		add(cand)
		if len(out) >= cliMaxModels {
			break
		}
	}
	return out
}
