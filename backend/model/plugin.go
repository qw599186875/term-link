package model

import "encoding/json"

// 插件运行/授权状态常量。
const (
	PluginStatusStopped = "stopped" // 已启用但进程尚未启动(按需启动)或已正常停止
	PluginStatusRunning = "running" // 进程运行中
	PluginStatusPending = "pending" // 已发现但尚未确认权限/启用
	PluginStatusError   = "error"   // 进程异常退出或启动失败
)

// 插件能力(权限)标识。首批仅开放以下三类。
const (
	PluginPermStorage   = "storage"   // 插件私有数据读写(位于插件独立数据目录)
	PluginPermClipboard = "clipboard" // 读写系统剪贴板
	PluginPermSessions  = "sessions"  // 只读列出已保存会话摘要(不含凭据)
)

// 插件 AI 工具(agentTools)风险等级, 与 SSH 助手命令风险语义保持一致。
const (
	PluginToolRiskRead        = "read"        // 只读工具: 各模式均可自动执行
	PluginToolRiskWrite       = "write"       // 写操作: 建议模式不自动执行, 标准模式直接执行
	PluginToolRiskDestructive = "destructive" // 危险操作: 标准模式需用户二次确认后执行
)

// PluginPermissionInfo 权限的中文名称与说明, 用于安装/启用前的确认界面。
type PluginPermissionInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// PluginBackend 插件后端进程配置。
type PluginBackend struct {
	// Type 后端类型: exec=可执行文件 | script=脚本(由宿主对应运行时执行) | native=主程序内原生处理器。
	Type string `json:"type"`
	// Runtime 脚本运行时, 仅 Type=script 时有效; 支持 python(本机 Python 3)与 js(内嵌 goja JavaScript 引擎)。
	Runtime string `json:"runtime,omitempty"`
	// Entry 入口: exec/script 时为相对插件目录的入口文件(禁止绝对路径与 .. 越界);
	// native 时为原生处理器标识(如 crypto), 由宿主注册的处理器按标识分发。
	Entry string `json:"entry"`
	// Args 追加到入口之前的额外启动参数。
	Args []string `json:"args,omitempty"`
	// TimeoutSecs 单次方法调用超时(秒), 0 用默认 30, 上限 300。
	TimeoutSecs int `json:"timeoutSecs,omitempty"`
}

// PluginPanelUI 面板界面形态: schema=宿主渲染的声明式面板, web=插件自带 ui 目录网页(受控 iframe 加载)。
type PluginPanelUI struct {
	// Type 界面类型: schema(声明式, 由前端 SchemaPanel 渲染) | web(插件网页, 由受控 iframe 加载)。
	Type string `json:"type"`
	// Schema 声明式界面描述(对象), 仅 Type=schema 时有效; 后端原样透传并做基础校验。
	Schema any `json:"schema,omitempty"`
	// Entry web 面板入口页(相对插件目录, 必须位于 ui/ 目录下且为 .html/.htm), 如 ui/index.html。
	// 仅 Type=web 时有效, 页面通过宿主注入的 window.termlink 与插件后端/宿主通信。
	Entry string `json:"entry,omitempty"`
}

// 插件面板打开位置常量。
const (
	PluginOpenLocationTab    = "tab"    // 在主窗口标签页打开
	PluginOpenLocationWindow = "window" // 在独立原生窗口打开
)

// PluginPanel 插件贡献的功能面板(可在标签页或独立窗口打开)。
type PluginPanel struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	// OpenLocation 插件清单声明的默认打开位置: tab=标签页 | window=独立窗口; 留空等价 tab。
	OpenLocation string `json:"openLocation,omitempty"`
	// OpenLocationOverride 用户在插件管理中的覆盖设置: 空串表示未覆盖(跟随清单声明), 否则为 tab/window。
	// 该字段由宿主填充, 不来自插件清单。
	OpenLocationOverride string `json:"openLocationOverride,omitempty"`
	// EffectiveOpenLocation 最终生效的打开位置(用户覆盖 > 清单声明 > tab), 由宿主计算填充。
	EffectiveOpenLocation string        `json:"effectiveOpenLocation,omitempty"`
	UI                    PluginPanelUI `json:"ui"`
}

// PluginAgentTool 插件声明向 AI 助手注册的工具(contributes.agentTools)。
// 宿主将其注册为模型可调用的 function tool(名称 plugin_<插件id规整>_<name>),
// 模型调用后由宿主经 pluginx.Manager.Call 转发到插件后端 method。
type PluginAgentTool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description"`
	Method      string          `json:"method"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Risk        string          `json:"risk"`
}

// PluginCapability 插件声明向 AI 暴露的任务能力包(contributes.capabilities)。
// AI 通过 capabilities_list / capabilities_describe / capabilities_run 发现、预览与执行;
// 支持预览的能力提供 previewMethod(只读检查/dry-run, 不产生实际变更)。
type PluginCapability struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Method        string          `json:"method"`
	PreviewMethod string          `json:"previewMethod,omitempty"`
	Preview       bool            `json:"preview,omitempty"` // 是否支持预览(由 previewMethod 推导)
	InputSchema   json.RawMessage `json:"inputSchema"`
	Risk          string          `json:"risk"` // read | write | destructive, 缺省按 write 处理
	Tags          []string        `json:"tags,omitempty"`
}

// PluginInfo 插件清单 + 宿主授权/运行状态(管理界面与面板打开使用)。
type PluginInfo struct {
	ID                 string                 `json:"id"`
	Name               string                 `json:"name"`
	Version            string                 `json:"version"`
	Description        string                 `json:"description,omitempty"`
	Author             string                 `json:"author,omitempty"`
	ProtocolVersion    int                    `json:"protocolVersion"`
	MinAppVersion      string                 `json:"minAppVersion,omitempty"`
	Backend            PluginBackend          `json:"backend"`
	Permissions        []string               `json:"permissions"`        // 清单声明申请的能力
	GrantedPermissions []string               `json:"grantedPermissions"` // 用户已授权的能力
	PermissionDetails  []PluginPermissionInfo `json:"permissionDetails,omitempty"`
	Approved           bool                   `json:"approved"` // 已确认权限
	Enabled            bool                   `json:"enabled"`  // 已启用
	Status             string                 `json:"status"`   // stopped | running | pending | error
	LastError          string                 `json:"lastError,omitempty"`
	PID                int                    `json:"pid,omitempty"`
	Panels             []PluginPanel          `json:"panels"`
	AgentTools         []PluginAgentTool      `json:"agentTools,omitempty"`
	Capabilities       []PluginCapability     `json:"capabilities,omitempty"`
	Builtin            bool                   `json:"builtin,omitempty"`
	Dir                string                 `json:"dir,omitempty"`     // 插件安装目录(只读参考)
	DataDir            string                 `json:"dataDir,omitempty"` // 插件私有数据目录(由宿主管理)
	InstalledAt        string                 `json:"installedAt,omitempty"`
}

// PluginImportPreview 导入 zip 后的暂存预览; 用户确认权限后凭 StagingID 正式安装。
type PluginImportPreview struct {
	StagingID string     `json:"stagingId"`
	Plugin    PluginInfo `json:"plugin"`
}

// PluginPanelInfo 打开面板时从后端获取的完整面板上下文(含所属插件名称)。
type PluginPanelInfo struct {
	PluginID      string      `json:"pluginId"`
	PluginName    string      `json:"pluginName"`
	PluginVersion string      `json:"pluginVersion"`
	Panel         PluginPanel `json:"panel"`
}

// PluginCallResult 插件方法统一返回结构(供 schema 面板消费)。
// 插件 JSON-RPC result 中的 ok 可省略(默认 true); state 会合并进面板状态;
// clipboard 仅在插件拥有 clipboard 权限时有效; file 由前端弹出保存对话框写入。
type PluginCallResult struct {
	OK        bool           `json:"ok"`
	Message   string         `json:"message,omitempty"`
	Error     string         `json:"error,omitempty"`
	State     map[string]any `json:"state,omitempty"`
	Clipboard string         `json:"clipboard,omitempty"`
	File      *PluginFile    `json:"file,omitempty"`
}

// PluginFile 文本文件内容(导出配置/导入配置等宿主文件对话框交互)。
type PluginFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// PluginSessionInfo 通过 sessions 能力暴露给插件的会话摘要(不含密码/私钥/凭据引用)。
type PluginSessionInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username,omitempty"`
}

// PluginStatusPayload plugin-status 事件负载(插件启停/崩溃/安装等状态变化)。
type PluginStatusPayload struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}
