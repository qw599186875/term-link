package model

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

// PluginPermissionInfo 权限的中文名称与说明, 用于安装/启用前的确认界面。
type PluginPermissionInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// PluginBackend 插件后端进程配置。
type PluginBackend struct {
	// Type 后端类型: exec=可执行文件 | script=脚本(由宿主对应运行时执行)。
	Type string `json:"type"`
	// Runtime 脚本运行时, 仅 Type=script 时有效; 支持 python(本机 Python 3)与 js(内嵌 goja JavaScript 引擎)。
	Runtime string `json:"runtime,omitempty"`
	// Entry 相对插件目录的入口文件(禁止绝对路径与 .. 越界)。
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

// PluginPanel 插件贡献的功能面板(可在标签页或独立窗口打开)。
type PluginPanel struct {
	ID          string        `json:"id"`
	Title       string        `json:"title"`
	Description string        `json:"description,omitempty"`
	UI          PluginPanelUI `json:"ui"`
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
