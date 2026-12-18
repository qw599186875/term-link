package model

// DockerContainer 远端容器概要(列表展示用, 不含密码类敏感信息; Env 中敏感值由前端打码)。
type DockerContainer struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Image      string   `json:"image"`
	State      string   `json:"state"`
	Status     string   `json:"status"`
	RunningFor string   `json:"runningFor"`
	Ports      string   `json:"ports"`
	// RestartPolicy 重启策略(no / always / unless-stopped / on-failure / on-failure:N)。
	RestartPolicy string `json:"restartPolicy"`
	RestartCount  int    `json:"restartCount"`
	ExitCode      int    `json:"exitCode"`
	CreatedAt     string `json:"createdAt"`
	// Health 健康检查状态(healthy/unhealthy/starting, 未配置时为空)。
	Health string `json:"health"`
	// Command 容器启动命令拼接后的文本。
	Command string `json:"command"`
	// Env 容器环境变量 KEY=VALUE 列表。
	Env []string `json:"env"`
	// Mounts 挂载卷摘要(宿主路径:容器路径 (模式))。
	Mounts []string `json:"mounts"`
	// Networks 所属网络名列表。
	Networks []string `json:"networks"`
}

// DockerImage 远端镜像概要。
type DockerImage struct {
	ID         string `json:"id"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	Size       string `json:"size"`
	CreatedAt  string `json:"createdAt"`
	// Dangling 是否为悬空镜像(<none>:<none>)。
	Dangling bool `json:"dangling"`
	// Used 是否被容器使用(Containers 字段非空)。
	Used bool `json:"used"`
	// UsedBy 使用该镜像的容器名(逗号分隔, 可为空)。
	UsedBy string `json:"usedBy"`
}

// DockerImagesResult 镜像列表查询结果。
type DockerImagesResult struct {
	Available bool          `json:"available"`
	Message   string        `json:"message,omitempty"`
	Images    []DockerImage `json:"images"`
}

// DockerExecResult 容器内命令执行结果。
type DockerExecResult struct {
	Output   string `json:"output"`
	ExitCode int    `json:"exitCode"`
	// TimedOut 是否因超时被强制结束。
	TimedOut bool `json:"timedOut"`
}

// DockerListResult docker 列表查询结果; 远端未安装 docker 或无权限时
// Available=false 且 Message 给出原因, 前端据此显示兜底提示。
type DockerListResult struct {
	Available  bool              `json:"available"`
	Message    string            `json:"message,omitempty"`
	Containers []DockerContainer `json:"containers"`
}
