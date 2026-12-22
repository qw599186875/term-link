package model

// 凭据类型(全局凭据库)。
const (
	CredentialPassword   = "password"   // 密码
	CredentialPrivateKey = "privateKey" // 私钥(PEM 文本或路径)
)

// Credential 全局凭据条目。
// Value/Passphrase 在启用主密码且解锁时加密存储, 读取时解密为明文供连接使用。
type Credential struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Type       string `json:"type"` // password | privateKey
	Value      string `json:"value"`
	Passphrase string `json:"passphrase,omitempty"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
	// SortOrder 列表显示顺序(1 起连续递增); 旧数据缺失时为 0, 加载时按原数组顺序迁移补齐。
	SortOrder uint32 `json:"sortOrder,omitempty"`
}
