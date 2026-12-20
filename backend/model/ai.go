package model

// AI 能力(阶段 A): Provider 配置、连接测试、SQL 生成/优化/解释。
// 设计文档见 ai-temp/设计/AI与插件能力设计.md 第 5、6.3、13 节。

// AI Provider 类型(kind)。
const (
	AIKindOpenAI = "openai" // OpenAI 兼容接口(含国内厂商兼容模式与本地 Ollama/LM Studio)
	AIKindAzure  = "azure"  // Azure OpenAI(deployment + api-version + api-key 头)
	// AIKindCLI 本地 AI Agent CLI(无头模式, 复用本机已安装并登录的 Agent, 如 CodeBuddy/Qoder/dsh/豆包等)。
	// 由 NextTerm 的工具循环驱动: CLI 只作为对话/推理后端, 远程命令仍走 ssh_exec 并受现有安全策略约束。
	AIKindCLI = "cli"
)

// SQL 助手动作。
const (
	AISqlActionGenerate = "generate" // 根据自然语言需求生成 SQL
	AISqlActionOptimize = "optimize" // 优化现有 SQL
	AISqlActionExplain  = "explain"  // 解释 SQL 的作用与逻辑
)

// AIProvider AI 服务商配置。
// APIKey 仅在保存时由前端传入; 读取(列表)时清空, 只返回 HasKey/KeyMasked 供界面展示。
type AIProvider struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Preset    string            `json:"preset,omitempty"` // 预设 id: deepseek/qwen/.../custom
	Kind      string            `json:"kind,omitempty"`   // openai(默认) | azure
	BaseURL   string            `json:"baseUrl"`
	APIKey    string            `json:"apiKey,omitempty"`    // 仅保存时传入; 数据目录中为密文或明文(未启用主密码时)
	HasKey    bool              `json:"hasKey"`              // 是否已配置密钥
	KeyMasked string            `json:"keyMasked,omitempty"` // 掩码展示(如 sk-****abcd)
	Models    []string          `json:"models,omitempty"`    // 可选模型列表(手动填写或拉取)
	Model     string            `json:"model,omitempty"`     // 默认模型
	Headers   map[string]string `json:"headers,omitempty"`   // 自定义请求头
	// TimeoutSecs 请求超时(秒), 0 表示使用默认值 90。
	TimeoutSecs int `json:"timeoutSecs,omitempty"`
	// ProxyURL 可选出站代理(http/https/socks5)。
	ProxyURL string `json:"proxyUrl,omitempty"`

	// ---- 本地 AI Agent CLI(kind=cli)专属配置 ----
	// CLIAdapter 适配器标识: codebuddy/qoder/dsh/doubao/qwen/kimi/zcode/traecli/mcode/step/mimo/codearts/custom。
	CLIAdapter string `json:"cliAdapter,omitempty"`
	// CLICommand 可执行命令或完整路径; 留空时按适配器候选命令自动探测 PATH。
	CLICommand string `json:"cliCommand,omitempty"`
	// CLIArgs 参数模板(覆盖适配器默认值); 支持占位符 {prompt} 提问、{model} 模型、
	// {systemFile} 系统提示词临时文件路径; 模板不含 {prompt} 时提问经标准输入传入。
	CLIArgs []string `json:"cliArgs,omitempty"`
	// CLIModelsArgs 模型探测参数(可选, 覆盖适配器默认); 如 ["--list-models"] 或 ["--help"],
	// 留空使用适配器默认探测方式, 适配器不支持探测时需填写后才会尝试解析可选模型。
	CLIModelsArgs []string `json:"cliModelsArgs,omitempty"`
	// CLIWorkDir 工作目录; 留空时每次调用使用独立临时空目录, 避免 Agent 读取或改动项目文件。
	CLIWorkDir string `json:"cliWorkDir,omitempty"`

	// 能力标记(用于界面提示与后续 Agent 阶段)。
	SupportsTools     bool   `json:"supportsTools"`
	SupportsReasoning bool   `json:"supportsReasoning"`
	ContextLength     int    `json:"contextLength,omitempty"`
	IsDefault         bool   `json:"isDefault"`
	UpdatedAt         string `json:"updatedAt,omitempty"`
}

// AIProviderPreset 厂商预设(前端下拉选择时自动填充 baseUrl 与推荐模型)。
type AIProviderPreset struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	BaseURL    string   `json:"baseUrl"`
	Models     []string `json:"models,omitempty"`
	Local      bool     `json:"local,omitempty"`      // 本地模型(无需 API Key)
	AuthHeader string   `json:"authHeader,omitempty"` // 空表示 Authorization: Bearer
	Hint       string   `json:"hint,omitempty"`       // 配置提示
	// 本地 Agent CLI 预设字段(kind=cli 时使用)。
	CLIAdapter string   `json:"cliAdapter,omitempty"` // 适配器标识
	Command    string   `json:"command,omitempty"`    // 默认探测命令(可留空由适配器自动探测)
	Args       []string `json:"args,omitempty"`       // 默认参数模板(界面作为占位提示, 不强制保存)
	// ModelsArgs 默认模型探测参数(如 ["--help"] / ["--list-models"]; 空表示不支持自动探测)。
	ModelsArgs []string `json:"modelsArgs,omitempty"`
}

// AITestResult 测试连接/拉取模型的结果。
type AITestResult struct {
	OK         bool     `json:"ok"`
	Message    string   `json:"message"`
	LatencyMs  int64    `json:"latencyMs,omitempty"`
	Models     []string `json:"models,omitempty"`
	ModelCount int      `json:"modelCount,omitempty"`
}

// AISqlAssistRequest SQL 助手请求。
type AISqlAssistRequest struct {
	ConnectionID  string `json:"connectionId,omitempty"`
	Action        string `json:"action"`              // generate | optimize | explain
	Prompt        string `json:"prompt,omitempty"`    // 生成模式: 自然语言需求
	SQL           string `json:"sql,omitempty"`       // 优化/解释模式: 待处理 SQL(选中优先)
	ErrorText     string `json:"errorText,omitempty"` // 最近一次执行报错(可选)
	Protocol      string `json:"protocol,omitempty"`  // 数据库协议(方言), 如 mysql/postgresql
	Database      string `json:"database,omitempty"`
	Schema        string `json:"schema,omitempty"`
	ProviderID    string `json:"providerId,omitempty"`    // 为空时使用默认 Provider
	IncludeSchema bool   `json:"includeSchema,omitempty"` // 是否附带库表结构 DDL 上下文
}

// AIUsage token 用量(部分厂商可能不返回)。
type AIUsage struct {
	PromptTokens     int `json:"promptTokens,omitempty"`
	CompletionTokens int `json:"completionTokens,omitempty"`
	TotalTokens      int `json:"totalTokens,omitempty"`
}

// AISqlAssistResult SQL 助手返回。
type AISqlAssistResult struct {
	Content      string   `json:"content"`       // 原始回复(含说明与代码块)
	SQL          string   `json:"sql,omitempty"` // 从回复中提取的 SQL(无则空, 仅展示说明文本)
	ProviderID   string   `json:"providerId,omitempty"`
	ProviderName string   `json:"providerName,omitempty"`
	Model        string   `json:"model,omitempty"`
	Usage        *AIUsage `json:"usage,omitempty"`
}

// ---- SSH 服务器 AI 助手 ----

// SSH 助手模式。
const (
	// AISshModeSuggest 建议模式(默认): AI 可自动执行只读查询命令并读取输出;
	// 写操作(增删改文件、改权限、启停服务等)只生成脚本, 由用户决定是否执行。
	AISshModeSuggest = "suggest"
	// AISshModeStandard 标准模式: AI 可通过 ssh_exec 工具直接在当前 SSH 连接上执行命令(含写操作);
	// 危险命令需二次确认, 强制拒绝类命令直接拒绝。
	AISshModeStandard = "standard"
)

// SSH 命令风险等级。
const (
	AISshRiskNormal      = "normal"      // 普通命令
	AISshRiskWrite       = "write"       // 写操作(建议模式不自动执行, 生成脚本卡片由用户确认)
	AISshRiskDestructive = "destructive" // 危险命令, 执行前需二次确认
	AISshRiskDeny        = "deny"        // 命中强制拒绝规则, 不允许执行
)

// SSH 执行步骤状态。
const (
	AISshStepDone     = "done"          // 已执行
	AISshStepFailed   = "failed"        // 执行失败(命令报错/超时/连接异常)
	AISshStepDenied   = "denied"        // 被强制拒绝(deny)
	AISshStepRejected = "rejected"      // 用户拒绝执行
	AISshStepBlocked  = "blocked"       // 参数无效等原因未执行
	AISshStepNeedsOK  = "needs_confirm" // 需要用户确认(仅出现在 Pending, 不会作为步骤返回)
)

// AISshCommand 从模型回复/工具调用中整理出的一条待用户确认执行的命令(写操作或危险操作)。
type AISshCommand struct {
	Command string `json:"command"`
	Risk    string `json:"risk"`           // normal | write | destructive | deny
	Note    string `json:"note,omitempty"` // 风险原因(命中策略时)
}

// SSH 执行步骤类型。
const (
	AISshStepKindExec       = "exec"       // shell 命令(默认, 空值同此)
	AISshStepKindSkill      = "skill"      // 加载技能步骤说明(本地工具, 不访问服务器)
	AISshStepKindPlugin     = "plugin"     // 调用已启用插件的 AI 工具(本机插件, 不访问服务器)
	AISshStepKindCapability = "capability" // 发现/预览/执行已启用插件的能力包(本机插件, 不访问服务器)
)

// AISkillInfo 技能目录项(供前端选择; 不含完整步骤文本)。
type AISkillInfo struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags,omitempty"`
	Source      string   `json:"source,omitempty"` // builtin | user
}

// AISshStep 执行的一步命令及其结果(建议模式的只读查询 / 标准模式的执行步骤 / 技能加载步骤 / 插件工具调用 / 能力包调用)。
type AISshStep struct {
	// Kind 步骤类型: exec(默认, shell 命令) | skill(加载技能, Command 为技能名称, SkillID 为技能 ID)
	// | plugin(调用插件 AI 工具, Command 为工具标题, PluginID/PluginName/ToolName 为来源信息)
	// | capability(能力包发现/预览/执行, Command 为能力名称, CapabilityID/CapabilityName 为能力信息)。
	Kind           string `json:"kind,omitempty"`
	SkillID        string `json:"skillId,omitempty"`
	PluginID       string `json:"pluginId,omitempty"`
	PluginName     string `json:"pluginName,omitempty"`
	ToolName       string `json:"toolName,omitempty"`
	CapabilityID   string `json:"capabilityId,omitempty"`
	CapabilityName string `json:"capabilityName,omitempty"`
	Preview        bool   `json:"preview,omitempty"` // 能力预览步骤(只读, 不产生实际变更)
	Command        string `json:"command"`
	Risk           string `json:"risk,omitempty"`
	ReadOnly       bool   `json:"readOnly,omitempty"` // 建议模式下自动执行的只读查询/能力
	Status         string `json:"status"`             // done | failed | denied | rejected | blocked
	Output         string `json:"output,omitempty"`
	Error          string `json:"error,omitempty"`
	DurationMs     int64  `json:"durationMs,omitempty"`
}

// AISshPending 等待用户二次确认的危险操作(危险 shell 命令、标记为 destructive 的插件工具或能力包)。
type AISshPending struct {
	// Kind 待确认操作类型: exec(空值同此, shell 命令) | plugin(插件 AI 工具) | capability(插件能力包)。
	Kind    string `json:"kind,omitempty"`
	Command string `json:"command"`
	Reason  string `json:"reason,omitempty"`
}

// AISshRequest SSH AI 助手请求(建议模式 / 标准模式通用)。
type AISshRequest struct {
	SessionKey string `json:"sessionKey"`          // 前端窗格/任务标识(可带任务后缀), 后端据此维护多轮上下文
	ConnID     string `json:"connId,omitempty"`    // SSH 连接 ID(只读查询/命令执行使用; 建议模式未连接时留空)
	SessionID  string `json:"sessionId,omitempty"` // 会话配置 ID(取名称/主机/用户作为提示词上下文)
	ProviderID string `json:"providerId,omitempty"`
	Model      string `json:"model,omitempty"` // 临时指定模型(空则用 Provider 默认模型)
	Mode       string `json:"mode"`            // suggest(默认) | standard
	Prompt     string `json:"prompt"`
	// Context 终端最近输出(仅在 IncludeContext 为 true 时由前端附带)。
	Context        string `json:"context,omitempty"`
	IncludeContext bool   `json:"includeContext,omitempty"`
	// Skills 用户为当前消息显式选择的技能 ID 列表(后端将完整步骤注入该条用户消息; 切换/后续消息不延续)。
	Skills []string `json:"skills,omitempty"`
	// NewSession 为 true 时清空该窗格/任务历史上下文, 开启新对话。
	NewSession bool `json:"newSession,omitempty"`
}

// AISshResult SSH AI 助手返回。
type AISshResult struct {
	SessionKey   string         `json:"sessionKey"`
	Mode         string         `json:"mode"`
	Content      string         `json:"content"`             // 模型文本回复
	Commands     []AISshCommand `json:"commands,omitempty"`  // 建议模式: 需用户确认执行的写操作脚本
	Steps        []AISshStep    `json:"steps,omitempty"`     // 自动执行的步骤(建议模式只读 / 标准模式全部)
	Pending      *AISshPending  `json:"pending,omitempty"`   // 非空: 有危险命令等待用户确认(标准模式)
	Cancelled    bool           `json:"cancelled,omitempty"` // 用户中途停止
	ProviderName string         `json:"providerName,omitempty"`
	Model        string         `json:"model,omitempty"`
	Usage        *AIUsage       `json:"usage,omitempty"`
}

// AISshConfirmRequest 危险命令确认请求。
type AISshConfirmRequest struct {
	SessionKey string `json:"sessionKey"`
	Approve    bool   `json:"approve"` // true 允许执行, false 拒绝
}
