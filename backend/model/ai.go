package model

// AI 能力(阶段 A): Provider 配置、连接测试、SQL 生成/优化/解释。
// 设计文档见 ai-temp/设计/AI与插件能力设计.md 第 5、6.3、13 节。

// AI Provider 类型(kind)。
const (
	AIKindOpenAI = "openai" // OpenAI 兼容接口(含国内厂商兼容模式与本地 Ollama/LM Studio)
	AIKindAzure  = "azure"  // Azure OpenAI(deployment + api-version + api-key 头)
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
	ID        string `json:"id"`
	Name      string `json:"name"`
	Preset    string `json:"preset,omitempty"` // 预设 id: deepseek/qwen/.../custom
	Kind      string `json:"kind,omitempty"`   // openai(默认) | azure
	BaseURL   string `json:"baseUrl"`
	APIKey    string `json:"apiKey,omitempty"`    // 仅保存时传入; 数据目录中为密文或明文(未启用主密码时)
	HasKey    bool   `json:"hasKey"`              // 是否已配置密钥
	KeyMasked string `json:"keyMasked,omitempty"` // 掩码展示(如 sk-****abcd)
	Models    []string `json:"models,omitempty"`  // 可选模型列表(手动填写或拉取)
	Model     string `json:"model,omitempty"`     // 默认模型
	Headers   map[string]string `json:"headers,omitempty"` // 自定义请求头
	// TimeoutSecs 请求超时(秒), 0 表示使用默认值 90。
	TimeoutSecs int `json:"timeoutSecs,omitempty"`
	// ProxyURL 可选出站代理(http/https/socks5)。
	ProxyURL string `json:"proxyUrl,omitempty"`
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
	Action        string `json:"action"` // generate | optimize | explain
	Prompt        string `json:"prompt,omitempty"`        // 生成模式: 自然语言需求
	SQL           string `json:"sql,omitempty"`           // 优化/解释模式: 待处理 SQL(选中优先)
	ErrorText     string `json:"errorText,omitempty"`     // 最近一次执行报错(可选)
	Protocol      string `json:"protocol,omitempty"`      // 数据库协议(方言), 如 mysql/postgresql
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
	Content      string   `json:"content"` // 原始回复(含说明与代码块)
	SQL          string   `json:"sql,omitempty"` // 从回复中提取的 SQL(无则空, 仅展示说明文本)
	ProviderID   string   `json:"providerId,omitempty"`
	ProviderName string   `json:"providerName,omitempty"`
	Model        string   `json:"model,omitempty"`
	Usage        *AIUsage `json:"usage,omitempty"`
}

// ---- SSH 服务器 AI 助手 ----

// SSH 助手模式。
const (
	// AISshModeSuggest 建议模式(默认): 只生成命令脚本, 不执行; 由用户复制或手动填入终端。
	AISshModeSuggest = "suggest"
	// AISshModeStandard 标准模式: AI 可通过 ssh_exec 工具直接在当前 SSH 连接上执行命令。
	AISshModeStandard = "standard"
)

// SSH 命令风险等级。
const (
	AISshRiskNormal      = "normal"      // 普通命令
	AISshRiskDestructive = "destructive" // 危险命令, 执行前需二次确认
	AISshRiskDeny        = "deny"        // 命中强制拒绝规则, 不允许执行
)

// SSH 执行步骤状态。
const (
	AISshStepDone      = "done"      // 已执行
	AISshStepFailed    = "failed"    // 执行失败(命令报错/超时/连接异常)
	AISshStepDenied    = "denied"    // 被强制拒绝(deny)
	AISshStepRejected  = "rejected"  // 用户拒绝执行
	AISshStepBlocked   = "blocked"   // 参数无效等原因未执行
	AISshStepNeedsOK   = "needs_confirm" // 需要用户确认(仅出现在 Pending, 不会作为步骤返回)
)

// AISshCommand 建议模式从模型回复中提取出的一条可执行命令。
type AISshCommand struct {
	Command string `json:"command"`
	Risk    string `json:"risk"`             // normal | destructive | deny
	Note    string `json:"note,omitempty"`   // 风险原因(命中策略时)
}

// AISshStep 标准模式执行的一步命令及其结果。
type AISshStep struct {
	Command    string `json:"command"`
	Risk       string `json:"risk,omitempty"`
	Status     string `json:"status"` // done | failed | denied | rejected | blocked
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

// AISshPending 等待用户二次确认的危险命令。
type AISshPending struct {
	Command string `json:"command"`
	Reason  string `json:"reason,omitempty"`
}

// AISshRequest SSH AI 助手请求(建议模式 / 标准模式通用)。
type AISshRequest struct {
	SessionKey string `json:"sessionKey"`          // 前端窗格/会话标识(connId), 后端据此维护多轮上下文
	ConnID     string `json:"connId,omitempty"`    // SSH 连接 ID(标准模式执行命令使用)
	SessionID  string `json:"sessionId,omitempty"` // 会话配置 ID(取名称/主机/用户作为提示词上下文)
	ProviderID string `json:"providerId,omitempty"`
	Mode       string `json:"mode"` // suggest(默认) | standard
	Prompt     string `json:"prompt"`
	// Context 终端最近输出(仅在 IncludeContext 为 true 时由前端附带)。
	Context        string `json:"context,omitempty"`
	IncludeContext bool   `json:"includeContext,omitempty"`
	// NewSession 为 true 时清空该窗格历史上下文, 开启新对话。
	NewSession bool `json:"newSession,omitempty"`
}

// AISshResult SSH AI 助手返回。
type AISshResult struct {
	SessionKey   string         `json:"sessionKey"`
	Mode         string         `json:"mode"`
	Content      string         `json:"content"`              // 模型文本回复
	Commands     []AISshCommand `json:"commands,omitempty"`   // 建议模式: 提取出的命令
	Steps        []AISshStep    `json:"steps,omitempty"`      // 标准模式: 本次调用产生的执行步骤
	Pending      *AISshPending  `json:"pending,omitempty"`    // 非空: 有危险命令等待用户确认
	Cancelled    bool           `json:"cancelled,omitempty"`  // 用户中途停止
	ProviderName string         `json:"providerName,omitempty"`
	Model        string         `json:"model,omitempty"`
	Usage        *AIUsage       `json:"usage,omitempty"`
}

// AISshConfirmRequest 危险命令确认请求。
type AISshConfirmRequest struct {
	SessionKey string `json:"sessionKey"`
	Approve    bool   `json:"approve"` // true 允许执行, false 拒绝
}
