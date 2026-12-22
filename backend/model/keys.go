package model

// KeyType 支持的密钥类型。
const (
	KeyEd25519 = "ed25519"
	KeyRSA     = "rsa"
	KeyECDSA   = "ecdsa"
)

// KeyMeta 托管密钥元数据(keys.json)。私钥文件存于 <configDir>/keys/。
type KeyMeta struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	KeyType     string `json:"keyType"`
	Bits        uint32 `json:"bits"`
	Comment     string `json:"comment"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
	Filename    string `json:"filename"`
	CreatedAt   uint64 `json:"createdAt"` // Unix 秒
	UpdatedAt   uint64 `json:"updatedAt,omitempty"`
	// PublicOnly 仅导入公钥(无托管私钥)时为 true。
	PublicOnly bool `json:"publicOnly,omitempty"`
	// SortOrder 列表显示顺序(1 起连续递增); 旧数据缺失时为 0, 加载时按原名称展示顺序迁移补齐。
	SortOrder uint32 `json:"sortOrder,omitempty"`
}

// KeyImportRequest 导入密钥入参(支持私钥/公钥文本, 口令与注释)。
type KeyImportRequest struct {
	Name       string `json:"name"`
	Content    string `json:"content"`
	Passphrase string `json:"passphrase,omitempty"`
	Comment    string `json:"comment,omitempty"`
}

// KeyGenerateRequest 生成密钥入参。
type KeyGenerateRequest struct {
	Name       string `json:"name"`
	KeyType    string `json:"keyType"`
	Bits       uint32 `json:"bits"`
	Comment    string `json:"comment"`
	Passphrase string `json:"passphrase,omitempty"`
}

// KeyDeployRequest 一键部署公钥入参。
type KeyDeployRequest struct {
	KeyID    string `json:"keyId"`
	Host     string `json:"host"`
	Port     uint16 `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	// VerifyHostKey 是否校验目标主机密钥(跟随全局设置), 默认 false 跳过。
	VerifyHostKey bool `json:"verifyHostKey,omitempty"`
}
