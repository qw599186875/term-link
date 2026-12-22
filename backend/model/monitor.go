package model

// ProcessInfo 远端进程信息。
type ProcessInfo struct {
	PID  uint32 `json:"pid"`
	PPID uint32 `json:"ppid"`
	// Name 进程名(ps comm, 不含参数); User 所属用户。
	Name      string  `json:"name"`
	User      string  `json:"user"`
	CPU       float64 `json:"cpu"`
	Mem       float64 `json:"mem"`
	RssKB     uint64  `json:"rssKb"`
	VszKB     uint64  `json:"vszKb"`
	State     string  `json:"state"`
	StartTime string  `json:"startTime"`
	Elapsed   string  `json:"elapsed"`
	Command   string  `json:"command"`
	// Protected 是否为系统关键进程(禁止终止); ProtectReason 为保护原因。
	Protected     bool   `json:"protected,omitempty"`
	ProtectReason string `json:"protectReason,omitempty"`
}

// ServiceInfo 远端 systemd 服务信息。
type ServiceInfo struct {
	Name        string `json:"name"`
	LoadState   string `json:"loadState"`
	ActiveState string `json:"activeState"`
	SubState    string `json:"subState"`
	Description string `json:"description"`
	// Enabled 开机自启状态(systemctl list-unit-files): enabled/disabled/static/masked/indirect/…
	Enabled string `json:"enabled"`
	// Protected 是否为关键系统服务(禁止停止/重启/禁用/改配置); ProtectReason 为保护原因。
	Protected     bool   `json:"protected,omitempty"`
	ProtectReason string `json:"protectReason,omitempty"`
}

// MonitorWindowInfo 独立监控窗口上下文(窗口名由后端生成并写入 URL)。
type MonitorWindowInfo struct {
	Window    string `json:"window"`
	ConnID    string `json:"connId"`
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
}

// DiskInfo 远端文件系统(挂载点)使用信息, 供简版监控条/详情展示多分区。
// Category 为「物理」的条目才计入快照顶层的容量汇总; 虚拟/容器挂载只做明细展示。
type DiskInfo struct {
	Name    string  `json:"name"`
	Device  string  `json:"device"`
	Type    string  `json:"type"`
	Model   string  `json:"model"`
	Status  string  `json:"status"`
	UUID    string  `json:"uuid"`
	Mount   string  `json:"mount"`
	FSType  string  `json:"fsType"`
	TotalGB float64 `json:"totalGb"`
	UsedGB  float64 `json:"usedGb"`
	AvailGB float64 `json:"availGb"`
	Percent float64 `json:"percent"`
	Mounted bool    `json:"mounted"`
	// Virtual 是否虚拟/容器挂载(overlay/tmpfs/网络文件系统等), 不参与物理盘汇总。
	Virtual bool `json:"virtual"`
	// Category 挂载分类: 物理 / 虚拟 / 容器。
	Category string `json:"category"`
	// MountCount 同一设备/同一类虚拟文件系统被重复挂载的次数(聚合展示用, 至少为 1)。
	MountCount int `json:"mountCount"`
}

// 磁盘挂载分类常量。
const (
	DiskCategoryPhysical  = "物理"
	DiskCategoryVirtual   = "虚拟"
	DiskCategoryContainer = "容器"
)

// UnavailableItem 单个不可用指标段的诊断信息(用于前端逐项说明原因)。
type UnavailableItem struct {
	// Section 指标段 key: cpu/memory/uptime/disk/inode/network/processes/services/nics/ports/firewall/system/hardware/ipmi
	Section string `json:"section"`
	// Reason 原因枚举: permission(无权限) / missing-command(命令不存在) / unsupported(系统或文件系统不支持)
	// / parse-failed(输出解析失败) / no-data(未采集到数据)
	Reason string `json:"reason"`
	// Detail 原始错误或说明摘要(可为空)。
	Detail string `json:"detail"`
}

// NicInfo 网卡信息。
// Type 为类型分类(物理/虚拟/网桥/容器/回环/其他), Virtual 表示是否虚拟类网卡, Driver 为驱动名(可为空)。
type NicInfo struct {
	Name      string   `json:"name"`
	State     string   `json:"state"`
	MAC       string   `json:"mac"`
	IPs       []string `json:"ips"`
	Gateway   string   `json:"gateway"`
	IsDefault bool     `json:"isDefault"`
	SpeedMbps int64    `json:"speedMbps"`
	MTU       int      `json:"mtu"`
	RxBytes   uint64   `json:"rxBytes"`
	TxBytes   uint64   `json:"txBytes"`
	RxRate    uint64   `json:"rxRate"`
	TxRate    uint64   `json:"txRate"`
	// Type 网卡类型: 物理/虚拟/网桥/容器/回环/其他。
	Type string `json:"type"`
	// Virtual 是否虚拟类网卡(非物理、非回环)。
	Virtual bool `json:"virtual"`
	// Driver 内核驱动名(如 e1000e/virtio_net), 读不到时为空。
	Driver string `json:"driver"`
}

// 网卡类型常量与默认展示顺序(物理在前)。
const (
	NICTypePhysical  = "物理"
	NICTypeBridge    = "网桥"
	NICTypeVirtual   = "虚拟"
	NICTypeContainer = "容器"
	NICTypeLoopback  = "回环"
	NICTypeOther     = "其他"
)

// NICTypeOrder 网卡类型默认分组顺序。
var NICTypeOrder = []string{NICTypePhysical, NICTypeBridge, NICTypeVirtual, NICTypeContainer, NICTypeLoopback, NICTypeOther}

// PortInfo 监听/占用端口信息。
type PortInfo struct {
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	State    string `json:"state"`
	Listen   bool   `json:"listen"`
	PID      uint32 `json:"pid"`
	Process  string `json:"process"`
	User     string `json:"user"`
}

// FirewallRule 统一后的防火墙规则。
type FirewallRule struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Port      string `json:"port"`
	Protocol  string `json:"protocol"`
	Direction string `json:"direction"`
	Action    string `json:"action"`
	Source    string `json:"source"`
	Enabled   bool   `json:"enabled"`
	Raw       string `json:"raw"`
}

// FirewallZone firewalld 单个 zone 的规则集合。
type FirewallZone struct {
	Name       string   `json:"name"`
	Target     string   `json:"target"`
	Active     bool     `json:"active"`
	Interfaces []string `json:"interfaces"`
	Sources    []string `json:"sources"`
	Services   []string `json:"services"`
	Ports      []string `json:"ports"`
	RichRules  []string `json:"richRules"`
	Masquerade bool     `json:"masquerade"`
}

// FirewallInfo 防火墙状态与规则。
// Rules 为扁平规则列表(兼容 iptables/ufw/nftables 旧展示); Zones 为 firewalld 的分区结构。
type FirewallInfo struct {
	Type        string         `json:"type"`
	Status      string         `json:"status"`
	Running     bool           `json:"running"`
	Message     string         `json:"message"`
	Rules       []FirewallRule `json:"rules"`
	DefaultZone string         `json:"defaultZone,omitempty"`
	Panic       bool           `json:"panic,omitempty"`
	Zones       []FirewallZone `json:"zones,omitempty"`
	// Available 主机上已安装的防火墙类型(按优先级排序), 供前端切换查看类型。
	Available []string `json:"available,omitempty"`
}

// ServiceConfigFile systemd 服务单元文件(主文件或 drop-in 片段)。
type ServiceConfigFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	DropIn  bool   `json:"dropIn"`
}

// ServiceConfig 服务配置查看结果。
type ServiceConfig struct {
	Unit     string              `json:"unit"`
	Files    []ServiceConfigFile `json:"files"`
	Writable bool                `json:"writable"`
	Message  string              `json:"message,omitempty"`
}

// SystemInfo 系统基本信息。
type SystemInfo struct {
	Hostname   string  `json:"hostname"`
	OS         string  `json:"os"`
	Kernel     string  `json:"kernel"`
	Arch       string  `json:"arch"`
	CPUModel   string  `json:"cpuModel"`
	CPUCores   int     `json:"cpuCores"`
	CPUFreqMHz float64 `json:"cpuFreqMhz"`
	MemoryMB   float64 `json:"memoryMb"`
	SwapMB     float64 `json:"swapMb"`
}

// MemoryModule 内存条信息(dmidecode 可用时)。
type MemoryModule struct {
	Locator      string `json:"locator"`
	SizeMB       uint64 `json:"sizeMb"`
	Speed        string `json:"speed"`
	Type         string `json:"type"`
	Manufacturer string `json:"manufacturer"`
	PartNumber   string `json:"partNumber"`
}

// HardwareInfo 硬件设备信息。
type HardwareInfo struct {
	Manufacturer string         `json:"manufacturer"`
	Product      string         `json:"product"`
	Serial       string         `json:"serial"`
	BIOSVersion  string         `json:"biosVersion"`
	BIOSDate     string         `json:"biosDate"`
	BoardVendor  string         `json:"boardVendor"`
	BoardName    string         `json:"boardName"`
	Memory       []MemoryModule `json:"memory"`
}

// IPMISensor IPMI 传感器读数。
type IPMISensor struct {
	Name    string `json:"name"`
	Reading string `json:"reading"`
	Unit    string `json:"unit"`
	Status  string `json:"status"`
}

// IPMIInfo IPMI/BMC 信息。
type IPMIInfo struct {
	Available bool         `json:"available"`
	Version   string       `json:"version"`
	Message   string       `json:"message"`
	Sensors   []IPMISensor `json:"sensors"`
}

// MonitorSnapshot 远程监控快照(monitor-data 事件负载)。
type MonitorSnapshot struct {
	SessionID        string        `json:"sessionId"`
	CPUPercent       float64       `json:"cpuPercent"`
	CPUCores         []float64     `json:"cpuCores"`
	MemTotalMB       float64       `json:"memTotalMb"`
	MemUsedMB        float64       `json:"memUsedMb"`
	MemPercent       float64       `json:"memPercent"`
	MemAvailableMB   float64       `json:"memAvailableMb"`
	MemBuffersMB     float64       `json:"memBuffersMb"`
	MemCachedMB      float64       `json:"memCachedMb"`
	MemSwapTotalMB   float64       `json:"memSwapTotalMb"`
	MemSwapUsedMB    float64       `json:"memSwapUsedMb"`
	MemSwapPercent   float64       `json:"memSwapPercent"`
	NetRxBytes       uint64        `json:"netRxBytes"`
	NetTxBytes       uint64        `json:"netTxBytes"`
	NetRxRate        uint64        `json:"netRxRate"`
	NetTxRate        uint64        `json:"netTxRate"`
	NetRxTotal       uint64        `json:"netRxTotal"`
	NetTxTotal       uint64        `json:"netTxTotal"`
	DiskTotalGB      float64       `json:"diskTotalGb"`
	DiskUsedGB       float64       `json:"diskUsedGb"`
	DiskPercent      float64       `json:"diskPercent"`
	DiskInodeUsed    uint64        `json:"diskInodeUsed"`
	DiskInodeTotal   uint64        `json:"diskInodeTotal"`
	DiskInodePercent float64       `json:"diskInodePercent"`
	Disks            []DiskInfo    `json:"disks"`
	UptimeSecs       uint64        `json:"uptimeSecs"`
	Load1            float64       `json:"load1"`
	Load5            float64       `json:"load5"`
	Load15           float64       `json:"load15"`
	Processes        []ProcessInfo `json:"processes"`
	// ProcessesTruncated 进程数超过采集上限(2000)时为 true。
	ProcessesTruncated bool          `json:"processesTruncated,omitempty"`
	Services           []ServiceInfo `json:"services"`
	Nics               []NicInfo     `json:"nics"`
	Ports              []PortInfo    `json:"ports"`
	Firewall           FirewallInfo  `json:"firewall"`
	System             SystemInfo    `json:"system"`
	Hardware           HardwareInfo  `json:"hardware"`
	IPMI               IPMIInfo      `json:"ipmi"`
	Timestamp          string        `json:"timestamp"`
	// Unavailable 本次采样不可用的指标段(权限不足/无 /proc/非 systemd 等):
	// cpu/memory/uptime/disk/inode/network/processes/services, 前端据此隐藏对应卡片并提示。
	Unavailable []string `json:"unavailable,omitempty"`
	// UnavailableDetail 与 Unavailable 一一对应的诊断明细(原因 + 原始错误), 旧客户端可忽略。
	UnavailableDetail []UnavailableItem `json:"unavailableDetail,omitempty"`
}
