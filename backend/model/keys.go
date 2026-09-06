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
}
