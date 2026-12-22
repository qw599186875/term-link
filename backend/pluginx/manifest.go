// Package pluginx 实现 TermLink 本地插件框架 v1。
//
// 插件安装在 <数据目录>/plugins/<插件ID>/，清单为 plugin.json；
// 后端进程使用基于标准输入/输出的 NDJSON + JSON-RPC 2.0 通信：
//   - 宿主 → 插件：请求调用插件方法(面板动作)，插件返回统一结果对象；
//   - 插件 → 宿主：host.call 请求调用宿主能力，必须拥有对应权限。
//
// 插件私有数据位于 <数据目录>/plugin-data/<插件ID>/，只能经宿主 storage 能力访问；
// 插件日志独立写入 <数据目录>/logs/plugins/<插件ID>.log，便于隔离故障与审计。
package pluginx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"termlink/backend/model"
)

const (
	// ProtocolVersion 当前支持的插件协议版本。
	ProtocolVersion = 1
	// DefaultTimeoutSecs 单次插件方法调用的默认超时(秒)。
	DefaultTimeoutSecs = 30
	// MaxTimeoutSecs 单次调用允许的最大超时(秒)。
	MaxTimeoutSecs = 300
	// ManifestFile 插件清单文件名。
	ManifestFile = "plugin.json"
	// maxAgentTools 单个插件最多声明的 AI 工具数量。
	maxAgentTools = 20
	// maxAgentToolSchemaBytes 单个 AI 工具 inputSchema 的最大字节数。
	maxAgentToolSchemaBytes = 16 << 10
	// maxCapabilities 单个插件最多声明的能力包数量。
	maxCapabilities = 20
	// maxCapabilitySchemaBytes 单个能力包 inputSchema 的最大字节数。
	maxCapabilitySchemaBytes = 16 << 10
	// maxCapabilityTags 单个能力包最多声明的标签数量。
	maxCapabilityTags = 8
)

var (
	// pluginIDRe 插件 id: 小写字母/数字/点/下划线/短横线。
	pluginIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)
	// nativeEntryRe 原生插件处理器标识: 字母/数字开头, 后接字母/数字/点/下划线/短横线。
	nativeEntryRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,63}$`)
	panelIDRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	// agentToolNameRe AI 工具短名: 小写字母开头, 2-40 位小写字母/数字/下划线/短横线。
	agentToolNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,39}$`)
	// capabilityIDRe 能力包 id: 2-80 位小写字母/数字/点/下划线/短横线, 以字母或数字开头(如 notes.dedupe)。
	capabilityIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,79}$`)
	versionRe      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,31}$`)
	permissionMap  = map[string]model.PluginPermissionInfo{
		model.PluginPermStorage: {
			ID:          model.PluginPermStorage,
			Name:        "私有存储",
			Description: "读写本插件独立的私有数据目录(保存配置、密钥参数等)，不能访问其它目录。",
		},
		model.PluginPermClipboard: {
			ID:          model.PluginPermClipboard,
			Name:        "剪贴板",
			Description: "向系统剪贴板写入或读取文本(复制结果、复制参数/分享码等)。",
		},
		model.PluginPermSessions: {
			ID:          model.PluginPermSessions,
			Name:        "会话列表(只读)",
			Description: "只读获取已保存会话的名称、协议、主机、端口与用户名，不包含密码、私钥等任何凭据。",
		},
	}
	// permissionOrder 权限展示与校验的固定顺序。
	permissionOrder = []string{model.PluginPermStorage, model.PluginPermClipboard, model.PluginPermSessions}
)

// manifest 插件清单 plugin.json 的结构。
type manifest struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Version         string              `json:"version"`
	Description     string              `json:"description,omitempty"`
	Author          string              `json:"author,omitempty"`
	ProtocolVersion int                 `json:"protocolVersion"`
	MinAppVersion   string              `json:"minAppVersion,omitempty"`
	Backend         model.PluginBackend `json:"backend"`
	Permissions     []string            `json:"permissions"`
	Contributes     struct {
		Panels       []model.PluginPanel      `json:"panels"`
		AgentTools   []model.PluginAgentTool  `json:"agentTools,omitempty"`
		Capabilities []model.PluginCapability `json:"capabilities,omitempty"`
	} `json:"contributes"`
}

// PermissionCatalog 返回所有可申请权限的中文说明(固定顺序)。
func PermissionCatalog() []model.PluginPermissionInfo {
	out := make([]model.PluginPermissionInfo, 0, len(permissionOrder))
	for _, id := range permissionOrder {
		out = append(out, permissionMap[id])
	}
	return out
}

// permissionDetails 按声明顺序返回权限说明; 未知权限跳过(校验阶段已拦截)。
func permissionDetails(perms []string) []model.PluginPermissionInfo {
	out := make([]model.PluginPermissionInfo, 0, len(perms))
	for _, p := range perms {
		if info, ok := permissionMap[p]; ok {
			out = append(out, info)
		}
	}
	return out
}

// normalizePermissions 去空白、去重并校验权限是否为宿主支持的能力。
func normalizePermissions(perms []string) ([]string, error) {
	seen := make(map[string]bool, len(perms))
	out := make([]string, 0, len(perms))
	for _, raw := range perms {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if _, ok := permissionMap[p]; !ok {
			return nil, fmt.Errorf("不支持的权限: %s（支持: %s）", p, strings.Join(permissionOrder, "、"))
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out, nil
}

// safeRelPath 校验并规范化插件内相对路径: 禁止绝对路径、盘符、盘根与 .. 越界。
func safeRelPath(raw string) (string, error) {
	p := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if p == "" {
		return "", errors.New("路径为空")
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, ":") {
		return "", fmt.Errorf("不允许绝对路径: %s", raw)
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", fmt.Errorf("路径不允许越出插件目录: %s", raw)
		}
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("非法路径: %s", raw)
	}
	return clean, nil
}

// readManifest 读取并解析插件目录中的 plugin.json(不校验入口文件存在性)。
func readManifest(dir string) (*manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败: %w", ManifestFile, err)
	}
	if len(raw) > 256*1024 {
		return nil, errors.New("plugin.json 过大(上限 256KB)")
	}
	return parseManifest(raw)
}

// parseManifest 解析 plugin.json 并规范化字段(不校验入口文件存在性与权限列表)。
func parseManifest(raw []byte) (*manifest, error) {
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", ManifestFile, err)
	}
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	m.Version = strings.TrimSpace(m.Version)
	m.Description = strings.TrimSpace(m.Description)
	m.Author = strings.TrimSpace(m.Author)
	m.MinAppVersion = strings.TrimSpace(m.MinAppVersion)
	m.Backend.Type = strings.ToLower(strings.TrimSpace(m.Backend.Type))
	m.Backend.Runtime = strings.ToLower(strings.TrimSpace(m.Backend.Runtime))
	m.Backend.Entry = strings.TrimSpace(m.Backend.Entry)
	for i, p := range m.Contributes.Panels {
		p.ID = strings.TrimSpace(p.ID)
		p.Title = strings.TrimSpace(p.Title)
		p.Description = strings.TrimSpace(p.Description)
		p.UI.Type = strings.ToLower(strings.TrimSpace(p.UI.Type))
		p.UI.Entry = strings.TrimSpace(p.UI.Entry)
		p.OpenLocation = strings.ToLower(strings.TrimSpace(p.OpenLocation))
		// 覆盖设置与生效位置仅由宿主计算填充, 忽略清单中的同名字段。
		p.OpenLocationOverride = ""
		p.EffectiveOpenLocation = ""
		m.Contributes.Panels[i] = p
	}
	for i, t := range m.Contributes.AgentTools {
		t.Name = strings.TrimSpace(t.Name)
		t.Title = strings.TrimSpace(t.Title)
		t.Description = strings.TrimSpace(t.Description)
		t.Method = strings.TrimSpace(t.Method)
		t.Risk = strings.ToLower(strings.TrimSpace(t.Risk))
		// 压缩 inputSchema 里的空白(紧凑 JSON 作为工具定义直接下发给模型, 也便于比较/展示)。
		t.InputSchema = compactRawJSON(t.InputSchema)
		m.Contributes.AgentTools[i] = t
	}
	for i, c := range m.Contributes.Capabilities {
		c.ID = strings.TrimSpace(c.ID)
		c.Name = strings.TrimSpace(c.Name)
		c.Description = strings.TrimSpace(c.Description)
		c.Method = strings.TrimSpace(c.Method)
		c.PreviewMethod = strings.TrimSpace(c.PreviewMethod)
		c.Risk = strings.ToLower(strings.TrimSpace(c.Risk))
		c.InputSchema = compactRawJSON(c.InputSchema)
		c.Tags = normalizeTags(c.Tags)
		m.Contributes.Capabilities[i] = c
	}
	return &m, nil
}

// compactRawJSON 压缩 JSON 内的多余空白; 非法 JSON 原样返回(由后续校验报错)。
func compactRawJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err == nil {
		return json.RawMessage(buf.Bytes())
	}
	return raw
}

// normalizeTags 去除标签首尾空白、空项并去重(保持声明顺序)。
func normalizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, raw := range tags {
		t := strings.TrimSpace(raw)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// validateObjectInputSchema 校验 inputSchema 为非空 JSON 对象且 type=object,
// label 用于错误信息前缀(如 "AI 工具 text_stats"、"能力 notes.dedupe")。
func validateObjectInputSchema(label string, raw json.RawMessage, maxBytes int) error {
	if len(raw) == 0 {
		return fmt.Errorf("%s 缺少 inputSchema（示例: {\"type\":\"object\",\"properties\":{}}）", label)
	}
	if len(raw) > maxBytes {
		return fmt.Errorf("%s 的 inputSchema 过大(上限 %dKB)", label, maxBytes/1024)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil || schema == nil {
		return fmt.Errorf("%s 的 inputSchema 必须为 JSON 对象", label)
	}
	if typ, _ := schema["type"].(string); typ != "object" {
		return fmt.Errorf("%s 的 inputSchema.type 必须为 object", label)
	}
	if props, ok := schema["properties"]; ok {
		if _, ok := props.(map[string]any); !ok {
			return fmt.Errorf("%s 的 inputSchema.properties 必须为对象", label)
		}
	}
	return nil
}

// validateManifest 全面校验插件清单; exists 用于确认入口文件在插件包内实际存在。
// 返回规范化后的权限列表(去重)。
func validateManifest(m *manifest, exists func(rel string) (bool, error)) ([]string, error) {
	if m == nil {
		return nil, errors.New("插件清单为空")
	}
	if !pluginIDRe.MatchString(m.ID) {
		return nil, errors.New("插件 id 需为 2-64 位小写字母/数字/点/下划线/短横线，且以字母或数字开头")
	}
	if m.Name == "" || len([]rune(m.Name)) > 80 {
		return nil, errors.New("插件名称不能为空且不超过 80 字")
	}
	if !versionRe.MatchString(m.Version) {
		return nil, errors.New("插件版本号格式非法(示例 1.0.0)")
	}
	if len([]rune(m.Description)) > 500 {
		return nil, errors.New("插件描述不超过 500 字")
	}
	if m.ProtocolVersion != ProtocolVersion {
		return nil, fmt.Errorf("不支持的插件协议版本 %d（当前仅支持 %d）", m.ProtocolVersion, ProtocolVersion)
	}
	switch m.Backend.Type {
	case "exec":
		if m.Backend.Runtime != "" {
			return nil, errors.New("backend.type=exec 时不应填写 runtime")
		}
	case "script":
		// 脚本后端支持本机 Python 3 与内嵌 goja JavaScript 引擎(runtime=js, 无需外部运行时)。
		if m.Backend.Runtime != "python" && m.Backend.Runtime != "js" {
			return nil, errors.New("脚本后端 runtime 仅支持 python 或 js（内嵌 JavaScript 引擎）")
		}
	case "native":
		// 原生插件: 由主程序内注册的 Go 处理器执行, 无进程与入口文件。
		if m.Backend.Runtime != "" {
			return nil, errors.New("backend.type=native 时不应填写 runtime")
		}
		if len(m.Backend.Args) > 0 {
			return nil, errors.New("backend.type=native 时不支持 args")
		}
		if !nativeEntryRe.MatchString(strings.TrimSpace(m.Backend.Entry)) {
			return nil, errors.New("原生插件 backend.entry 必须为处理器标识（2-64 位字母/数字/点/下划线/短横线）")
		}
		m.Backend.Entry = strings.TrimSpace(m.Backend.Entry)
	default:
		return nil, errors.New("backend.type 仅支持 exec（可执行文件）、script（脚本）或 native（原生内置）")
	}
	if m.Backend.Type != "native" {
		entry, err := safeRelPath(m.Backend.Entry)
		if err != nil {
			return nil, fmt.Errorf("backend.entry 非法: %w", err)
		}
		m.Backend.Entry = entry
		if len(m.Backend.Args) > 16 {
			return nil, errors.New("backend.args 最多 16 项")
		}
		for _, a := range m.Backend.Args {
			if len(a) > 500 {
				return nil, errors.New("backend.args 单项过长(上限 500 字符)")
			}
		}
	}
	if m.Backend.TimeoutSecs == 0 {
		m.Backend.TimeoutSecs = DefaultTimeoutSecs
	}
	if m.Backend.TimeoutSecs < 1 || m.Backend.TimeoutSecs > MaxTimeoutSecs {
		return nil, fmt.Errorf("backend.timeoutSecs 需在 1-%d 秒之间", MaxTimeoutSecs)
	}
	// 原生插件不存在入口文件, 其余类型必须校验入口文件存在于插件目录内。
	if exists != nil && m.Backend.Type != "native" {
		ok, err := exists(m.Backend.Entry)
		if err != nil {
			return nil, fmt.Errorf("检查后端入口失败: %w", err)
		}
		if !ok {
			return nil, fmt.Errorf("后端入口文件不存在: %s", m.Backend.Entry)
		}
	}
	perms, err := normalizePermissions(m.Permissions)
	if err != nil {
		return nil, err
	}
	m.Permissions = perms
	if len(m.Contributes.Panels) == 0 {
		return nil, errors.New("至少需要声明一个面板(contributes.panels)")
	}
	if len(m.Contributes.Panels) > 20 {
		return nil, errors.New("面板数量过多(上限 20)")
	}
	seen := make(map[string]bool, len(m.Contributes.Panels))
	for i := range m.Contributes.Panels {
		p := &m.Contributes.Panels[i]
		if !panelIDRe.MatchString(p.ID) {
			return nil, fmt.Errorf("面板 id 非法: %q", p.ID)
		}
		if seen[p.ID] {
			return nil, fmt.Errorf("面板 id 重复: %s", p.ID)
		}
		seen[p.ID] = true
		if p.Title == "" || len([]rune(p.Title)) > 80 {
			return nil, fmt.Errorf("面板 %s 标题不能为空且不超过 80 字", p.ID)
		}
		if p.UI.Type != "schema" && p.UI.Type != "web" {
			return nil, fmt.Errorf("面板 %s 的界面类型不支持: %q（支持 schema 声明式面板与 web 网页面板）", p.ID, p.UI.Type)
		}
		switch p.OpenLocation {
		case "", model.PluginOpenLocationTab, model.PluginOpenLocationWindow:
		default:
			return nil, fmt.Errorf("面板 %s 的 openLocation 仅支持 tab（标签页）或 window（独立窗口），留空等价 tab: %q", p.ID, p.OpenLocation)
		}
		if p.UI.Type == "web" {
			// web 面板: 入口页必须位于 ui/ 目录下且为 html 页面, 防止把后端脚本/清单暴露为网页资源。
			if p.UI.Schema != nil {
				return nil, fmt.Errorf("面板 %s 为 web 网页面板，不应同时声明 schema", p.ID)
			}
			if p.UI.Entry == "" {
				return nil, fmt.Errorf("面板 %s 的 web 网页面板缺少 entry（示例: ui/index.html）", p.ID)
			}
			entry, err := safeRelPath(p.UI.Entry)
			if err != nil {
				return nil, fmt.Errorf("面板 %s 的 web entry 非法: %w", p.ID, err)
			}
			if !strings.HasPrefix(entry, "ui/") {
				return nil, fmt.Errorf("面板 %s 的 web entry 必须位于 ui/ 目录下: %s", p.ID, p.UI.Entry)
			}
			lower := strings.ToLower(entry)
			if !strings.HasSuffix(lower, ".html") && !strings.HasSuffix(lower, ".htm") {
				return nil, fmt.Errorf("面板 %s 的 web entry 必须为 .html/.htm 页面: %s", p.ID, p.UI.Entry)
			}
			p.UI.Entry = entry
			if exists != nil {
				ok, err := exists(entry)
				if err != nil {
					return nil, fmt.Errorf("检查面板 %s 网页入口失败: %w", p.ID, err)
				}
				if !ok {
					return nil, fmt.Errorf("面板 %s 的网页入口文件不存在: %s", p.ID, entry)
				}
			}
			continue
		}
		obj, ok := p.UI.Schema.(map[string]any)
		if !ok || len(obj) == 0 {
			return nil, fmt.Errorf("面板 %s 的 schema 必须为非空 JSON 对象", p.ID)
		}
		if _, ok := obj["layout"].(map[string]any); !ok {
			return nil, fmt.Errorf("面板 %s 的 schema 缺少 layout 对象", p.ID)
		}
	}
	if len(m.Contributes.AgentTools) > maxAgentTools {
		return nil, fmt.Errorf("AI 工具数量过多(上限 %d)", maxAgentTools)
	}
	toolNames := make(map[string]bool, len(m.Contributes.AgentTools))
	for i := range m.Contributes.AgentTools {
		t := &m.Contributes.AgentTools[i]
		if !agentToolNameRe.MatchString(t.Name) {
			return nil, fmt.Errorf("AI 工具名称非法: %q（需为 2-40 位小写字母/数字/下划线/短横线，且以字母开头）", t.Name)
		}
		if toolNames[t.Name] {
			return nil, fmt.Errorf("AI 工具名称重复: %s", t.Name)
		}
		toolNames[t.Name] = true
		if host := AgentToolHostName(m.ID, t.Name); len(host) > 64 {
			return nil, fmt.Errorf("AI 工具 %s 的宿主注册名超过 64 字符，请缩短工具名称或插件 id", t.Name)
		}
		if t.Title == "" {
			t.Title = t.Name
		}
		if len([]rune(t.Title)) > 80 {
			return nil, fmt.Errorf("AI 工具 %s 的标题不超过 80 字", t.Name)
		}
		if t.Description == "" || len([]rune(t.Description)) > 500 {
			return nil, fmt.Errorf("AI 工具 %s 的描述不能为空且不超过 500 字", t.Name)
		}
		if !pluginMethodRe.MatchString(t.Method) {
			return nil, fmt.Errorf("AI 工具 %s 的 method 非法: %q", t.Name, t.Method)
		}
		switch t.Risk {
		case model.PluginToolRiskRead, model.PluginToolRiskWrite, model.PluginToolRiskDestructive:
		default:
			return nil, fmt.Errorf("AI 工具 %s 的 risk 必须为 read、write 或 destructive", t.Name)
		}
		if err := validateObjectInputSchema("AI 工具 "+t.Name, t.InputSchema, maxAgentToolSchemaBytes); err != nil {
			return nil, err
		}
	}
	if len(m.Contributes.Capabilities) > maxCapabilities {
		return nil, fmt.Errorf("能力包数量过多(上限 %d)", maxCapabilities)
	}
	capIDs := make(map[string]bool, len(m.Contributes.Capabilities))
	for i := range m.Contributes.Capabilities {
		c := &m.Contributes.Capabilities[i]
		if !capabilityIDRe.MatchString(c.ID) {
			return nil, fmt.Errorf("能力 id 非法: %q（需为 2-80 位小写字母/数字/点/下划线/短横线，且以字母或数字开头）", c.ID)
		}
		if capIDs[c.ID] {
			return nil, fmt.Errorf("能力 id 重复: %s", c.ID)
		}
		capIDs[c.ID] = true
		if c.Name == "" || len([]rune(c.Name)) > 80 {
			return nil, fmt.Errorf("能力 %s 的名称不能为空且不超过 80 字", c.ID)
		}
		if c.Description == "" || len([]rune(c.Description)) > 500 {
			return nil, fmt.Errorf("能力 %s 的描述不能为空且不超过 500 字", c.ID)
		}
		if !pluginMethodRe.MatchString(c.Method) {
			return nil, fmt.Errorf("能力 %s 的 method 非法: %q", c.ID, c.Method)
		}
		if c.PreviewMethod != "" {
			if !pluginMethodRe.MatchString(c.PreviewMethod) {
				return nil, fmt.Errorf("能力 %s 的 previewMethod 非法: %q", c.ID, c.PreviewMethod)
			}
			if c.PreviewMethod == c.Method {
				return nil, fmt.Errorf("能力 %s 的 previewMethod 不能与 method 相同", c.ID)
			}
			// 声明预览方法即表示支持预览。
			c.Preview = true
		}
		if c.Preview && c.PreviewMethod == "" {
			return nil, fmt.Errorf("能力 %s 声明了 preview=true 但缺少 previewMethod", c.ID)
		}
		switch c.Risk {
		case "":
			// 缺省按写操作处理(偏保守): 建议模式不自动执行, 标准模式直接执行。
			c.Risk = model.PluginToolRiskWrite
		case model.PluginToolRiskRead, model.PluginToolRiskWrite, model.PluginToolRiskDestructive:
		default:
			return nil, fmt.Errorf("能力 %s 的 risk 必须为 read、write 或 destructive", c.ID)
		}
		if err := validateObjectInputSchema("能力 "+c.ID, c.InputSchema, maxCapabilitySchemaBytes); err != nil {
			return nil, err
		}
		if len(c.Tags) > maxCapabilityTags {
			return nil, fmt.Errorf("能力 %s 的标签过多(上限 %d 个)", c.ID, maxCapabilityTags)
		}
		for _, tag := range c.Tags {
			if len([]rune(tag)) > 24 {
				return nil, fmt.Errorf("能力 %s 的标签不超过 24 字: %q", c.ID, tag)
			}
		}
	}
	return perms, nil
}

// manifestToInfo 将清单转换为对外展示的插件信息(状态字段由调用方填充)。
func manifestToInfo(m *manifest) model.PluginInfo {
	panels := make([]model.PluginPanel, len(m.Contributes.Panels))
	copy(panels, m.Contributes.Panels)
	agentTools := make([]model.PluginAgentTool, len(m.Contributes.AgentTools))
	copy(agentTools, m.Contributes.AgentTools)
	capabilities := make([]model.PluginCapability, len(m.Contributes.Capabilities))
	copy(capabilities, m.Contributes.Capabilities)
	perms := append([]string(nil), m.Permissions...)
	if perms == nil {
		perms = []string{}
	}
	return model.PluginInfo{
		ID:                m.ID,
		Name:              m.Name,
		Version:           m.Version,
		Description:       m.Description,
		Author:            m.Author,
		ProtocolVersion:   m.ProtocolVersion,
		MinAppVersion:     m.MinAppVersion,
		Backend:           m.Backend,
		Permissions:       perms,
		PermissionDetails: permissionDetails(perms),
		Panels:            panels,
		AgentTools:        agentTools,
		Capabilities:      capabilities,
	}
}

// declaredSet 返回声明权限集合。
func declaredSet(perms []string) map[string]bool {
	out := make(map[string]bool, len(perms))
	for _, p := range perms {
		out[p] = true
	}
	return out
}

// filterGranted 将授权列表限制在清单声明范围内并去重, 保持权限固定顺序。
func filterGranted(declared, granted []string) []string {
	ds := declaredSet(declared)
	gs := make(map[string]bool, len(granted))
	for _, g := range granted {
		gs[g] = true
	}
	out := make([]string, 0, len(declared))
	for _, p := range permissionOrder {
		if ds[p] && gs[p] {
			out = append(out, p)
		}
	}
	return out
}

// coversPermissions 判断 granted 是否覆盖 required 的全部权限。
func coversPermissions(granted, required []string) bool {
	gs := make(map[string]bool, len(granted))
	for _, g := range granted {
		gs[g] = true
	}
	for _, r := range required {
		if !gs[r] {
			return false
		}
	}
	return true
}
