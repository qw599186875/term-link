package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"termlink/backend/aix"
	"termlink/backend/model"
)

// ---- AI Provider 管理(阶段 A) ----
// API Key 加密存储(复用 crypto.EncryptField/DecryptField), 列表接口不回传明文;
// 主密码已启用但处于锁定状态时, 保存/读取密钥会提示先解锁, 避免明文落盘。

// AIProviderPresets 返回内置厂商预设列表(前端下拉自动填充 Base URL 与推荐模型)。
func (a *App) AIProviderPresets() []model.AIProviderPreset {
	return aix.Presets()
}

// AIProviderList 返回 AI Provider 列表(脱敏: 不含明文 API Key, 仅 hasKey 与掩码)。
func (a *App) AIProviderList() []model.AIProvider {
	list := a.store.AIProviders()
	out := make([]model.AIProvider, 0, len(list))
	for _, p := range list {
		out = append(out, a.maskProvider(p))
	}
	return out
}

// AIProviderSave 新增或更新 AI Provider。
// 约定: item.APIKey 为空表示"保持原密钥不变"(编辑场景); 填写则替换。
// 返回脱敏后的配置。
func (a *App) AIProviderSave(item model.AIProvider) (model.AIProvider, error) {
	item.Name = strings.TrimSpace(item.Name)
	item.BaseURL = strings.TrimRight(strings.TrimSpace(item.BaseURL), "/")
	item.Model = strings.TrimSpace(item.Model)
	item.Preset = strings.TrimSpace(item.Preset)
	item.ProxyURL = strings.TrimSpace(item.ProxyURL)
	item.Kind = strings.TrimSpace(item.Kind)
	if item.Kind == "" {
		item.Kind = model.AIKindOpenAI
	}
	if item.Kind != model.AIKindOpenAI && item.Kind != model.AIKindAzure && item.Kind != model.AIKindCLI {
		return model.AIProvider{}, fmt.Errorf("不支持的 Provider 类型: %s", item.Kind)
	}
	if item.Name == "" {
		return model.AIProvider{}, errors.New("请填写 Provider 名称")
	}
	if item.Kind == model.AIKindCLI {
		// 本地 Agent CLI: 不要求 Base URL/API Key; 校验适配器与命令, 并清空不再使用的 HTTP 配置。
		item.CLIAdapter = strings.TrimSpace(item.CLIAdapter)
		if item.CLIAdapter == "" {
			item.CLIAdapter = aix.CLIAdapterCustom
		}
		if _, ok := aix.CLIAdapterByID(item.CLIAdapter); !ok {
			return model.AIProvider{}, fmt.Errorf("不支持的本地 Agent 适配器: %s", item.CLIAdapter)
		}
		item.CLICommand = strings.TrimSpace(item.CLICommand)
		item.CLIWorkDir = strings.TrimSpace(item.CLIWorkDir)
		if item.CLIAdapter == aix.CLIAdapterCustom && item.CLICommand == "" {
			return model.AIProvider{}, errors.New("自定义本地 Agent 需要填写可执行命令")
		}
		if len(item.CLIArgs) > 32 {
			return model.AIProvider{}, errors.New("本地 Agent 参数模板项过多（最多 32 项）")
		}
		for _, arg := range item.CLIArgs {
			if len(arg) > 4000 {
				return model.AIProvider{}, errors.New("本地 Agent 参数模板单项过长")
			}
		}
		if len(item.CLIModelsArgs) > 16 {
			return model.AIProvider{}, errors.New("本地 Agent 模型探测参数项过多（最多 16 项）")
		}
		for _, arg := range item.CLIModelsArgs {
			if len(arg) > 1000 {
				return model.AIProvider{}, errors.New("本地 Agent 模型探测参数单项过长")
			}
		}
		item.BaseURL = ""
		item.ProxyURL = ""
		item.Headers = nil
	} else {
		if item.BaseURL == "" {
			return model.AIProvider{}, errors.New("请填写 Base URL")
		}
		if !strings.HasPrefix(item.BaseURL, "http://") && !strings.HasPrefix(item.BaseURL, "https://") {
			return model.AIProvider{}, errors.New("Base URL 需以 http:// 或 https:// 开头")
		}
		// 切回 HTTP Provider 时清空本地 Agent 专用字段, 避免残留。
		item.CLIAdapter = ""
		item.CLICommand = ""
		item.CLIArgs = nil
		item.CLIWorkDir = ""
		item.CLIModelsArgs = nil
	}
	// 清理模型列表: 去空去重, 保持原顺序。
	item.Models = cleanModels(item.Models)
	if item.TimeoutSecs < 0 || item.TimeoutSecs > 600 {
		return model.AIProvider{}, errors.New("超时需在 0-600 秒之间")
	}

	existing, exists := a.store.AIProviderByID(item.ID)
	if item.ID != "" && !exists {
		return model.AIProvider{}, errors.New("要更新的 AI Provider 不存在")
	}
	rec := item
	// 密钥处理: 留空保留旧密文; 新值加密(主密码锁定且有主密码时报错, 不落明文)。
	if strings.TrimSpace(item.APIKey) == "" {
		if exists {
			rec.APIKey = existing.APIKey
		} else {
			rec.APIKey = ""
		}
	} else {
		enc, err := a.encryptAIKey(strings.TrimSpace(item.APIKey))
		if err != nil {
			return model.AIProvider{}, err
		}
		rec.APIKey = enc
	}
	if rec.Kind == model.AIKindCLI {
		// 本地 Agent 复用 CLI 自身登录态, 不需要也不保留 API Key。
		rec.APIKey = ""
	}
	rec.HasKey = false
	rec.KeyMasked = ""
	rec.UpdatedAt = time.Now().Format(time.RFC3339)
	if !exists {
		if rec.ID == "" {
			rec.ID = fmt.Sprintf("ai-%d", time.Now().UnixNano())
		}
		// 新建第一条自动设为默认, 减少首次使用门槛。
		if len(a.store.AIProviders()) == 0 {
			rec.IsDefault = true
		}
		if err := a.store.AddAIProvider(rec); err != nil {
			return model.AIProvider{}, err
		}
	} else {
		if err := a.store.UpdateAIProvider(rec); err != nil {
			return model.AIProvider{}, err
		}
	}
	// 返回脱敏后的最新记录(以落盘结果为准)。
	saved, ok := a.store.AIProviderByID(rec.ID)
	if !ok {
		return a.maskProvider(rec), nil
	}
	return a.maskProvider(saved), nil
}

// AIProviderDelete 删除 AI Provider。
func (a *App) AIProviderDelete(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("Provider ID 不能为空")
	}
	return a.store.DeleteAIProvider(id)
}

// AIProviderTest 测试已保存的 AI Provider 连接(拉模型列表, 失败时用最小对话探测)。
// 结果通过 AITestResult.OK/Message 返回, 不抛业务错误, 方便前端直接展示。
func (a *App) AIProviderTest(id string) model.AITestResult {
	p, ok := a.store.AIProviderByID(id)
	if !ok {
		return model.AITestResult{OK: false, Message: "AI Provider 不存在"}
	}
	if p.Kind == model.AIKindCLI {
		// 本地 Agent: 探测可执行命令并运行 --version。
		start := time.Now()
		msg, err := aix.TestCLIProvider(p)
		latency := time.Since(start).Milliseconds()
		if err != nil {
			return model.AITestResult{OK: false, Message: err.Error(), LatencyMs: latency}
		}
		return model.AITestResult{OK: true, Message: msg, LatencyMs: latency}
	}
	key, err := a.decryptAIKey(p)
	if err != nil {
		return model.AITestResult{OK: false, Message: err.Error()}
	}
	client, err := aix.NewClient(p, key)
	if err != nil {
		return model.AITestResult{OK: false, Message: err.Error()}
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	models, source, err := client.TestConnection(ctx)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return model.AITestResult{OK: false, Message: err.Error(), LatencyMs: latency}
	}
	msg := fmt.Sprintf("连接成功，获取到 %d 个可用模型", len(models))
	if source == "chat" {
		msg = "连接成功（通过对话接口探测）"
	}
	return model.AITestResult{OK: true, Message: msg, LatencyMs: latency, Models: models, ModelCount: len(models)}
}

// AIProviderFetchModels 拉取模型列表并保存到 Provider 配置。
func (a *App) AIProviderFetchModels(id string) model.AITestResult {
	p, ok := a.store.AIProviderByID(id)
	if !ok {
		return model.AITestResult{OK: false, Message: "AI Provider 不存在"}
	}
	if p.Kind == model.AIKindCLI {
		// 本地 Agent: 探测 CLI 可选模型(如 CodeBuddy 从 --help 的 Currently supported 解析, Qoder 走 --list-models)。
		start := time.Now()
		models, err := aix.ListCLIModels(p)
		latency := time.Since(start).Milliseconds()
		if err != nil {
			return model.AITestResult{OK: false, Message: err.Error(), LatencyMs: latency}
		}
		p.Models = models
		p.UpdatedAt = time.Now().Format(time.RFC3339)
		if err := a.store.UpdateAIProvider(p); err != nil {
			return model.AITestResult{OK: false, Message: err.Error(), LatencyMs: latency}
		}
		return model.AITestResult{
			OK: true, Message: fmt.Sprintf("已探测到 %d 个可选模型", len(models)),
			LatencyMs: latency, Models: models, ModelCount: len(models),
		}
	}
	key, err := a.decryptAIKey(p)
	if err != nil {
		return model.AITestResult{OK: false, Message: err.Error()}
	}
	client, err := aix.NewClient(p, key)
	if err != nil {
		return model.AITestResult{OK: false, Message: err.Error()}
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	models, err := client.ListModels(ctx)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return model.AITestResult{OK: false, Message: err.Error(), LatencyMs: latency}
	}
	p.Models = models
	p.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := a.store.UpdateAIProvider(p); err != nil {
		return model.AITestResult{OK: false, Message: err.Error(), LatencyMs: latency}
	}
	return model.AITestResult{
		OK: true, Message: fmt.Sprintf("已获取 %d 个模型", len(models)),
		LatencyMs: latency, Models: models, ModelCount: len(models),
	}
}

// AISqlAssist SQL 助手: 生成 / 优化 / 解释 SQL。
// 只返回建议与提取出的 SQL, 不执行任何语句(执行由用户在 SQL 面板手动确认)。
func (a *App) AISqlAssist(req model.AISqlAssistRequest) (model.AISqlAssistResult, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case model.AISqlActionGenerate:
		if strings.TrimSpace(req.Prompt) == "" {
			return model.AISqlAssistResult{}, errors.New("请填写要生成的 SQL 需求")
		}
	case model.AISqlActionOptimize, model.AISqlActionExplain:
		if strings.TrimSpace(req.SQL) == "" {
			return model.AISqlAssistResult{}, errors.New("请先在编辑器中选中或输入 SQL")
		}
	default:
		return model.AISqlAssistResult{}, fmt.Errorf("不支持的 AI 动作: %s", req.Action)
	}

	p, err := a.pickAIProvider(req.ProviderID)
	if err != nil {
		return model.AISqlAssistResult{}, err
	}
	client, err := a.newAIChatClient(p)
	if err != nil {
		return model.AISqlAssistResult{}, err
	}
	if p.Kind != model.AIKindCLI && strings.TrimSpace(p.Model) == "" {
		return model.AISqlAssistResult{}, errors.New("该 AI Provider 未配置默认模型，请先在 设置 → AI 助手 中填写")
	}

	// 库表结构上下文: 仅在勾选且数据库连接可用时尽力收集, 失败不影响 AI 调用。
	dialect := strings.TrimSpace(req.Protocol)
	if dialect == "" && strings.TrimSpace(req.ConnectionID) != "" {
		// 前端未传方言时从已连接数据库补取, 保证提示词里始终有方言。
		if conn, cerr := a.sqlConn(req.ConnectionID); cerr == nil && conn != nil {
			dialect = conn.Dialect()
		}
	}
	schemaText := ""
	if req.IncludeSchema && strings.TrimSpace(req.ConnectionID) != "" {
		schemaText, dialect = a.collectSchemaContext(req, dialect)
	}

	messages := aix.BuildSQLMessages(aix.SQLAssistInput{
		Action:     action,
		Prompt:     req.Prompt,
		SQL:        req.SQL,
		ErrorText:  req.ErrorText,
		Dialect:    dialect,
		Database:   req.Database,
		Schema:     req.Schema,
		SchemaText: schemaText,
	})
	timeout := time.Duration(p.TimeoutSecs) * time.Second
	if p.TimeoutSecs <= 0 {
		timeout = aix.DefaultTimeoutSecs * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout+5*time.Second)
	defer cancel()
	resp, err := client.Chat(ctx, aix.ChatRequest{Model: p.Model, Messages: messages})
	if err != nil {
		return model.AISqlAssistResult{}, fmt.Errorf("AI 请求失败: %w", err)
	}
	usage := resp.Usage
	return model.AISqlAssistResult{
		Content:      resp.Content,
		SQL:          aix.ExtractSQL(resp.Content),
		ProviderID:   p.ID,
		ProviderName: p.Name,
		Model:        resp.Model,
		Usage:        &usage,
	}, nil
}

// ---- 内部辅助 ----

// newAIChatClient 按 Provider 类型构造统一对话客户端:
// 本地 Agent CLI(kind=cli)走 CLI 无头调用, 其余走 OpenAI 兼容/Azure HTTP 客户端。
func (a *App) newAIChatClient(p model.AIProvider) (aix.ChatClient, error) {
	if p.Kind == model.AIKindCLI {
		return aix.NewCLIClient(p)
	}
	apiKey, err := a.decryptAIKey(p)
	if err != nil {
		return nil, err
	}
	return aix.NewClient(p, apiKey)
}

// encryptAIKey 加密 API Key。已启用主密码但锁定时拒绝保存, 避免明文落盘。
func (a *App) encryptAIKey(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	if !a.crypto.IsUnlocked() {
		if a.store.HasCryptoMeta() {
			return "", errors.New("主密码已锁定，请先解锁后再保存 API Key")
		}
		// 未启用主密码: 与凭据一致, 明文存储。
		return plain, nil
	}
	return a.crypto.EncryptField(plain)
}

// decryptAIKey 解密 API Key。未启用主密码时存储为明文, 原样返回。
func (a *App) decryptAIKey(p model.AIProvider) (string, error) {
	if p.APIKey == "" {
		return "", nil
	}
	if !a.crypto.IsUnlocked() {
		if a.store.HasCryptoMeta() {
			return "", errors.New("主密码已锁定，请先解锁后再使用该 AI Provider")
		}
		return p.APIKey, nil
	}
	plain, err := a.crypto.DecryptField(p.APIKey)
	if err != nil {
		// 手工编辑文件写入明文等场景: 解密失败时按明文使用。
		return p.APIKey, nil
	}
	return plain, nil
}

// decryptProviderKeyPlain 返回 APIKey 解密为明文的副本(用于主密码换密钥/移除时的重加密流程)。
// 解密失败视为原值即明文, 不清空也不报错。
func (a *App) decryptProviderKeyPlain(p model.AIProvider) model.AIProvider {
	if p.APIKey == "" {
		return p
	}
	if plain, err := a.crypto.DecryptField(p.APIKey); err == nil {
		p.APIKey = plain
	}
	return p
}

// maskProvider 返回脱敏副本(清空 APIKey, 填 HasKey/KeyMasked)。
func (a *App) maskProvider(p model.AIProvider) model.AIProvider {
	hasKey := p.APIKey != ""
	masked := ""
	if hasKey {
		if plain, err := a.decryptAIKey(p); err == nil && plain != "" {
			masked = MaskAIKey(plain)
		} else {
			masked = "****"
		}
	}
	p.APIKey = ""
	p.HasKey = hasKey
	p.KeyMasked = masked
	return p
}

// MaskAIKey 生成 API Key 掩码(保留前后少量字符, 中间用 **** 代替)。
func MaskAIKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	r := []rune(key)
	switch {
	case len(r) <= 8:
		return "****"
	case len(r) <= 12:
		return string(r[:2]) + "****" + string(r[len(r)-2:])
	default:
		return string(r[:3]) + "****" + string(r[len(r)-4:])
	}
}

// cleanModels 去空、去重并保持原顺序。
func cleanModels(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, m := range in {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if _, ok := seen[m]; ok {
			continue
		}
		seen[m] = struct{}{}
		out = append(out, m)
	}
	return out
}

// pickAIProvider 选择 Provider: 指定 id 优先, 否则默认 Provider, 再否则第一条。
func (a *App) pickAIProvider(id string) (model.AIProvider, error) {
	list := a.store.AIProviders()
	if len(list) == 0 {
		return model.AIProvider{}, errors.New("尚未配置 AI Provider，请先在 设置 → AI 助手 中添加")
	}
	if id = strings.TrimSpace(id); id != "" {
		for _, p := range list {
			if p.ID == id {
				return p, nil
			}
		}
		return model.AIProvider{}, errors.New("指定的 AI Provider 不存在")
	}
	for _, p := range list {
		if p.IsDefault {
			return p, nil
		}
	}
	return list[0], nil
}

// identRe 匹配 SQL/提示词中的标识符, 用于挑选需要附带 DDL 的表。
var identRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_$]*`)

// collectSchemaContext 收集当前库的表结构 DDL 上下文。
// 尽力而为: 连接不可用、元数据查询失败或超时都静默降级为空文本, 不阻断 AI 请求。
// 返回 (schemaText, dialect)。
func (a *App) collectSchemaContext(req model.AISqlAssistRequest, dialect string) (string, string) {
	conn, err := a.sqlConn(req.ConnectionID)
	if err != nil || conn == nil {
		return "", dialect
	}
	if dialect == "" {
		dialect = conn.Dialect()
	}
	objs, err := conn.ListObjects(req.Database, req.Schema, "table")
	if err != nil || !objs.Supported || len(objs.Objects) == 0 {
		return "", dialect
	}

	// 表名列表(上限 300, 防超大库拖慢上下文构建)。
	type tableItem struct {
		name    string
		comment string
	}
	tables := make([]tableItem, 0, len(objs.Objects))
	seen := make(map[string]struct{}, len(objs.Objects))
	for _, o := range objs.Objects {
		name := strings.TrimSpace(o.Name)
		key := strings.ToLower(name)
		if name == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		tables = append(tables, tableItem{name: name, comment: strings.TrimSpace(o.Comment)})
		if len(tables) >= 300 {
			break
		}
	}
	if len(tables) == 0 {
		return "", dialect
	}

	// 优先挑选 SQL/需求文本中出现的表, 不足时按列表顺序补齐(无任何匹配时取前 8 张)。
	mentioned := make(map[string]struct{})
	for _, m := range identRe.FindAllString(req.SQL+" "+req.Prompt, -1) {
		mentioned[strings.ToLower(m)] = struct{}{}
	}
	picked := make([]tableItem, 0, 10)
	rest := make([]tableItem, 0, len(tables))
	for _, t := range tables {
		if _, ok := mentioned[strings.ToLower(t.name)]; ok && len(picked) < 10 {
			picked = append(picked, t)
		} else {
			rest = append(rest, t)
		}
	}
	if len(picked) == 0 {
		limit := 8
		if len(rest) < limit {
			limit = len(rest)
		}
		picked = rest[:limit]
	}

	const (
		perTableBudget = 1600
		totalBudget    = 12000
		collectBudget  = 6 * time.Second
	)
	start := time.Now()
	var b strings.Builder
	for _, t := range picked {
		if time.Since(start) > collectBudget || b.Len() > totalBudget {
			break
		}
		meta, err := conn.GetTableMeta(req.Database, req.Schema, t.name)
		if err != nil {
			continue
		}
		ddl := strings.TrimSpace(meta.DDL)
		if ddl == "" && len(meta.Columns) > 0 {
			// 无 DDL 时用列信息拼一个简化结构。
			parts := make([]string, 0, len(meta.Columns))
			for _, c := range meta.Columns {
				col := c.Name + " " + c.DataType
				if c.Comment != "" {
					col += " -- " + c.Comment
				}
				parts = append(parts, col)
			}
			ddl = fmt.Sprintf("CREATE TABLE %s (\n  %s\n);", t.name, strings.Join(parts, ",\n  "))
		}
		if ddl == "" {
			continue
		}
		if t.comment != "" {
			b.WriteString("-- 表: ")
			b.WriteString(t.name)
			b.WriteString(" (")
			b.WriteString(t.comment)
			b.WriteString(")\n")
		} else {
			b.WriteString("-- 表: ")
			b.WriteString(t.name)
			b.WriteString("\n")
		}
		b.WriteString(truncateRunesFinal(ddl, perTableBudget))
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String()), dialect
}

// truncateRunesFinal 按字符截断(用于 DDL 预算控制)。
func truncateRunesFinal(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "\n-- ...(已截断)"
}
