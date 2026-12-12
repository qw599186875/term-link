package model

// TestConnStep 连接测试的单个步骤结果。
type TestConnStep struct {
	Name       string `json:"name"`
	OK         bool   `json:"ok"`
	Detail     string `json:"detail,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// TestConnReport 会话编辑页「测试连接」的逐步诊断报告。
type TestConnReport struct {
	OK                 bool           `json:"ok"`
	Steps              []TestConnStep `json:"steps"`
	ServerVersion      string         `json:"serverVersion,omitempty"`
	ClientVersion      string         `json:"clientVersion,omitempty"`
	HostKeyType        string         `json:"hostKeyType,omitempty"`
	HostKeyFingerprint string         `json:"hostKeyFingerprint,omitempty"`
}
