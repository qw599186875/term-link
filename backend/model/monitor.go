package model

// ProcessInfo 远端进程信息。
type ProcessInfo struct {
	PID uint32 `json:"pid"`
	// Name 进程名(ps comm, 不含参数); User 所属用户。
	Name      string  `json:"name"`
	User      string  `json:"user"`
	CPU       float64 `json:"cpu"`
	Mem       float64 `json:"mem"`
	RssKB     uint64  `json:"rssKb"`
	State     string  `json:"state"`
	StartTime string  `json:"startTime"`
	Elapsed   string  `json:"elapsed"`
	Command   string  `json:"command"`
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
}

// DiskInfo 远端文件系统(挂载点)使用信息, 供简版监控条/详情展示多分区。
type DiskInfo struct {
	Mount   string  `json:"mount"`
	FSType  string  `json:"fsType"`
	TotalGB float64 `json:"totalGb"`
	UsedGB  float64 `json:"usedGb"`
	Percent float64 `json:"percent"`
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
	Services         []ServiceInfo `json:"services"`
	Timestamp        string        `json:"timestamp"`
	// Unavailable 本次采样不可用的指标段(权限不足/无 /proc/非 systemd 等):
	// cpu/memory/uptime/disk/inode/network/processes/services, 前端据此隐藏对应卡片并提示。
	Unavailable []string `json:"unavailable,omitempty"`
}
