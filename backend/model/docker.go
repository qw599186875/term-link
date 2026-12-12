package model

// DockerContainer 远端容器概要(仅展示用字段, 不含敏感信息)。
type DockerContainer struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Image      string `json:"image"`
	State      string `json:"state"`
	Status     string `json:"status"`
	RunningFor string `json:"runningFor"`
	Ports      string `json:"ports"`
}

// DockerListResult docker 列表查询结果; 远端未安装 docker 或无权限时
// Available=false 且 Message 给出原因, 前端据此显示兜底提示。
type DockerListResult struct {
	Available  bool              `json:"available"`
	Message    string            `json:"message,omitempty"`
	Containers []DockerContainer `json:"containers"`
}
