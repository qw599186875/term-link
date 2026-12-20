// Package aix 提供 AI Provider 接入能力(阶段 A):
// OpenAI 兼容/Azure OpenAI 客户端、厂商预设、SQL 生成/优化/解释提示词构建。
// Agent 运行时、工具注册、策略引擎与审计在后续阶段接入。
package aix

import "termlink/backend/model"

// Presets 返回内置厂商预设列表。
// 模型列表为常见推荐值, 实际可用模型以「拉取模型列表」为准, 也支持手填。
// 末尾追加本地 AI Agent CLI 预设(kind=cli), 每个适配器对应一条预设。
func Presets() []model.AIProviderPreset {
	out := []model.AIProviderPreset{
		{
			ID:      "deepseek",
			Name:    "DeepSeek",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://api.deepseek.com/v1",
			Models:  []string{"deepseek-chat", "deepseek-reasoner"},
		},
		{
			ID:      "qwen",
			Name:    "通义千问 (DashScope 兼容模式)",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
			Models:  []string{"qwen-plus", "qwen-max", "qwen-turbo", "qwen-coder-plus"},
		},
		{
			ID:      "hunyuan",
			Name:    "腾讯混元",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://api.hunyuan.cloud.tencent.com/v1",
			Models:  []string{"hunyuan-turbos-latest", "hunyuan-t1-latest"},
		},
		{
			ID:      "glm",
			Name:    "智谱 GLM",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://open.bigmodel.cn/api/paas/v4",
			Models:  []string{"glm-4-plus", "glm-4-flash"},
		},
		{
			ID:      "kimi",
			Name:    "Kimi (Moonshot)",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://api.moonshot.cn/v1",
			Models:  []string{"moonshot-v1-8k", "moonshot-v1-32k", "moonshot-v1-128k"},
		},
		{
			ID:      "doubao",
			Name:    "豆包 (火山方舟)",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://ark.cn-beijing.volces.com/api/v3",
			Hint:    "模型名通常为推理接入点 ID 或模型名称, 请按方舟控制台填写",
		},
		{
			ID:      "minimax",
			Name:    "MiniMax",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://api.minimaxi.com/v1",
		},
		{
			ID:      "stepfun",
			Name:    "阶跃星辰",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://api.stepfun.com/v1",
		},
		{
			ID:      "xinghuo",
			Name:    "讯飞星火",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://spark-api-open.xf-yun.com/v1",
		},
		{
			ID:      "qianfan",
			Name:    "百度千帆",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://qianfan.baidubce.com/v2",
		},
		{
			ID:      "siliconflow",
			Name:    "硅基流动",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://api.siliconflow.cn/v1",
		},
		{
			ID:      "openrouter",
			Name:    "OpenRouter",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://openrouter.ai/api/v1",
		},
		{
			ID:      "openai",
			Name:    "OpenAI",
			Kind:    model.AIKindOpenAI,
			BaseURL: "https://api.openai.com/v1",
			Models:  []string{"gpt-4o-mini", "gpt-4o", "gpt-4.1-mini"},
		},
		{
			ID:   "azure",
			Name: "Azure OpenAI",
			Kind: model.AIKindAzure,
			Hint: "Base URL 填 https://<resource>.openai.azure.com, 模型填部署名(deployment)",
		},
		{
			ID:      "ollama",
			Name:    "Ollama (本地)",
			Kind:    model.AIKindOpenAI,
			BaseURL: "http://127.0.0.1:11434/v1",
			Local:   true,
			Hint:    "本地服务无需 API Key, 填模型名(如 qwen2.5-coder:7b)",
		},
		{
			ID:      "lmstudio",
			Name:    "LM Studio (本地)",
			Kind:    model.AIKindOpenAI,
			BaseURL: "http://127.0.0.1:1234/v1",
			Local:   true,
			Hint:    "本地服务无需 API Key, 需在 LM Studio 中开启本地服务器",
		},
		{
			ID:      "custom",
			Name:    "自定义 (OpenAI 兼容)",
			Kind:    model.AIKindOpenAI,
			BaseURL: "",
		},
	}
	// 本地 AI Agent CLI 预设(国产 Agent): 选预设自动填 kind=cli 与适配器/默认参数。
	for _, a := range CLIAdapters() {
		cmd := ""
		if len(a.Commands) > 0 {
			cmd = a.Commands[0]
		}
		out = append(out, model.AIProviderPreset{
			ID:         "cli-" + a.ID,
			Name:       a.Name + "（本地 Agent）",
			Kind:       model.AIKindCLI,
			CLIAdapter: a.ID,
			Command:    cmd,
			Args:       a.Args,
			ModelsArgs: a.ListModelsArgs,
			Hint:       a.Install,
		})
	}
	return out
}

// PresetByID 按 id 查找预设, 未命中返回 false。
func PresetByID(id string) (model.AIProviderPreset, bool) {
	for _, p := range Presets() {
		if p.ID == id {
			return p, true
		}
	}
	return model.AIProviderPreset{}, false
}
