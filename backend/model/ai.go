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
