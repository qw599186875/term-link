package nativecrypto

// 算法目录: 描述前端需要渲染的参数表单与可用动作, 前后端共用同一份定义,
// 避免各写一套字段导致参数名不一致。

// FieldOption 下拉选项。
type FieldOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Field 参数字段定义。
type Field struct {
	Key         string        `json:"key"`
	Label       string        `json:"label"`
	Type        string        `json:"type"` // text | textarea | select | number | checkbox
	Mono        bool          `json:"mono,omitempty"`
	Secret      bool          `json:"secret,omitempty"`
	Placeholder string        `json:"placeholder,omitempty"`
	Hint        string        `json:"hint,omitempty"`
	Options     []FieldOption `json:"options,omitempty"`
	Default     any           `json:"default,omitempty"`
	Min         int           `json:"min,omitempty"`
	Max         int           `json:"max,omitempty"`
	// WhenKey 条件显示: 仅当参数 WhenKey 的取值属于 WhenIn(非空时)/不属于 WhenNotIn(非空时)才显示。
	WhenKey   string   `json:"whenKey,omitempty"`
	WhenIn    []string `json:"whenIn,omitempty"`
	WhenNotIn []string `json:"whenNotIn,omitempty"`
}

// Algorithm 算法定义。
type Algorithm struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Family      string   `json:"family"` // symmetric | asymmetric | kdf | digest | codec
	Description string   `json:"description,omitempty"`
	Actions     []string `json:"actions"`
	Fields      []Field  `json:"fields"`
}

func opts(pairs ...string) []FieldOption {
	out := make([]FieldOption, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, FieldOption{Label: pairs[i], Value: pairs[i+1]})
	}
	return out
}

func selectField(key, label string, def string, options []FieldOption) Field {
	return Field{Key: key, Label: label, Type: "select", Options: options, Default: def}
}

func textField(key, label string, secret bool) Field {
	return Field{Key: key, Label: label, Type: "text", Mono: true, Secret: secret}
}

// keyFormatField 密钥/IV 字节串编码格式选择(hex/base64/utf8)。
func keyFormatField(key, label, def string) Field {
	return selectField(key, label, def, opts("Hex", "hex", "Base64", "base64", "UTF-8 文本", "utf8"))
}

func symModeField() Field {
	return selectField("mode", "分组模式", "CBC", opts(
		"CBC", "CBC", "ECB", "ECB", "CTR", "CTR", "CFB", "CFB", "OFB", "OFB", "GCM", "GCM",
	))
}

func paddingField() Field {
	return selectField("padding", "填充方式", "PKCS7", opts(
		"PKCS7", "PKCS7", "PKCS5", "PKCS5", "ZeroPadding（零填充）", "Zero",
		"ISO10126", "ISO10126", "ISO7816", "ISO7816", "None 不填充", "None",
	)).withWhen("mode", []string{"CBC", "ECB"}, nil)
}

func (f Field) withWhen(key string, in, notIn []string) Field {
	f.WhenKey = key
	f.WhenIn = in
	f.WhenNotIn = notIn
	return f
}

func symFields(blockSizeBits int) []Field {
	keyHint := "按密钥格式解析; AES 支持 16/24/32 字节, SM4 需 16 字节"
	ivHint := "CBC/CTR/CFB/OFB 需等于分组长度(16 字节); GCM 推荐 12 字节"
	if blockSizeBits == 64 {
		keyHint = "DES 需 8 字节; 3DES 需 24 字节"
		ivHint = "CBC/CTR/CFB/OFB 需等于分组长度(8 字节)"
	}
	fields := []Field{
		{Key: "key", Label: "密钥", Type: "text", Mono: true, Secret: true, Placeholder: "密钥字节串", Hint: keyHint},
		keyFormatField("keyFormat", "密钥格式", "hex"),
		symModeField(),
		(Field{Key: "iv", Label: "IV / Nonce", Type: "text", Mono: true, Placeholder: "初始向量或 Nonce", Hint: ivHint}).
			withWhen("mode", []string{"CBC", "CTR", "CFB", "OFB", "GCM"}, nil),
		keyFormatField("ivFormat", "IV 格式", "hex").
			withWhen("mode", []string{"CBC", "CTR", "CFB", "OFB", "GCM"}, nil),
		paddingField(),
		(Field{Key: "aad", Label: "GCM 附加认证数据 (AAD)", Type: "text", Mono: true, Placeholder: "可选, 按 UTF-8 文本参与认证"}).
			withWhen("mode", []string{"GCM"}, nil),
	}
	return fields
}

// catalog 返回全部算法定义(固定顺序)。
func catalog() []Algorithm {
	return []Algorithm{
		{
			ID: "sm4", Name: "SM4", Family: "symmetric",
			Description: "国密对称分组密码(GB/T 32907), 128 位分组/密钥",
			Actions:     []string{"encrypt", "decrypt", "generateKey"},
			Fields:      symFields(128),
		},
		{
			ID: "aes", Name: "AES", Family: "symmetric",
			Description: "高级加密标准, 支持 AES-128/192/256",
			Actions:     []string{"encrypt", "decrypt", "generateKey"},
			Fields:      symFields(128),
		},
		{
			ID: "des", Name: "DES", Family: "symmetric",
			Description: "传统 64 位分组密码(仅兼容旧系统)",
			Actions:     []string{"encrypt", "decrypt", "generateKey"},
			Fields:      symFields(64),
		},
		{
			ID: "3des", Name: "3DES", Family: "symmetric",
			Description: "三重 DES(Triple DES), 24 字节密钥",
			Actions:     []string{"encrypt", "decrypt", "generateKey"},
			Fields:      symFields(64),
		},
		{
			ID: "rc4", Name: "RC4", Family: "symmetric",
			Description: "流密码 RC4(仅兼容旧系统)",
			Actions:     []string{"encrypt", "decrypt", "generateKey"},
			Fields: []Field{
				{Key: "key", Label: "密钥", Type: "text", Mono: true, Secret: true, Placeholder: "变长密钥(常用 16 字节)", Hint: "按密钥格式解析"},
				keyFormatField("keyFormat", "密钥格式", "hex"),
			},
		},
		{
			ID: "chacha20", Name: "ChaCha20", Family: "symmetric",
			Description: "ChaCha20 流密码(32 字节密钥 + 12 字节 Nonce)",
			Actions:     []string{"encrypt", "decrypt", "generateKey"},
			Fields: []Field{
				{Key: "key", Label: "密钥", Type: "text", Mono: true, Secret: true, Placeholder: "32 字节密钥", Hint: "按密钥格式解析"},
				keyFormatField("keyFormat", "密钥格式", "hex"),
				{Key: "iv", Label: "Nonce (12 字节)", Type: "text", Mono: true, Placeholder: "12 字节 Nonce"},
				keyFormatField("ivFormat", "Nonce 格式", "hex"),
			},
		},
		{
			ID: "sm2", Name: "SM2", Family: "asymmetric",
			Description: "国密椭圆曲线公钥算法(GB/T 32918), 支持加解密与 SM2 签名验签",
			Actions:     []string{"encrypt", "decrypt", "sign", "verify", "generateKey"},
			Fields: []Field{
				{Key: "publicKey", Label: "公钥", Type: "textarea", Mono: true, Placeholder: "04 开头的 65 字节非压缩点(Hex/Base64)"},
				{Key: "privateKey", Label: "私钥", Type: "textarea", Mono: true, Secret: true, Placeholder: "32 字节私钥(Hex/Base64)"},
				selectField("keyFormat", "密钥格式", "hex", opts("Hex", "hex", "Base64", "base64")),
				selectField("cipherMode", "密文格式", "C1C3C2", opts("C1C3C2(标准)", "C1C3C2", "C1C2C3(旧标准)", "C1C2C3")),
				{Key: "userId", Label: "签名用户 ID (UID)", Type: "text", Mono: true, Default: "1234567812345678", Placeholder: "默认 1234567812345678"},
			},
		},
		{
			ID: "rsa", Name: "RSA", Family: "asymmetric",
			Description: "RSA 公钥加解密与签名验签(PEM 格式密钥)",
			Actions:     []string{"encrypt", "decrypt", "sign", "verify", "generateKey"},
			Fields: []Field{
				{Key: "publicKey", Label: "公钥 (PEM)", Type: "textarea", Mono: true, Placeholder: "-----BEGIN PUBLIC KEY-----"},
				{Key: "privateKey", Label: "私钥 (PEM)", Type: "textarea", Mono: true, Secret: true, Placeholder: "-----BEGIN PRIVATE KEY-----"},
				selectField("rsaPadding", "加密填充", "PKCS1v15", opts("PKCS1v15", "PKCS1v15", "OAEP", "OAEP")),
				selectField("oaepHash", "OAEP 摘要", "SHA256", opts("SHA256", "SHA256", "SHA1", "SHA1", "SHA512", "SHA512")).
					withWhen("rsaPadding", []string{"OAEP"}, nil),
				selectField("sigPadding", "签名填充", "PSS", opts("PSS", "PSS", "PKCS1v15", "PKCS1v15")),
				selectField("sigHash", "签名摘要", "SHA256", opts("SHA256", "SHA256", "SHA1", "SHA1", "SHA512", "SHA512", "SHA384", "SHA384")),
				{Key: "keyBits", Label: "密钥位数", Type: "number", Default: 2048, Min: 1024, Max: 8192, Hint: "生成密钥对时使用, 常用 2048/3072"},
			},
		},
		{
			ID: "ecdsa", Name: "ECDSA", Family: "asymmetric",
			Description: "椭圆曲线数字签名(P-256 / P-384)",
			Actions:     []string{"sign", "verify", "generateKey"},
			Fields: []Field{
				selectField("curve", "椭圆曲线", "P256", opts("P-256", "P256", "P-384", "P384")),
				{Key: "privateKey", Label: "私钥", Type: "textarea", Mono: true, Secret: true, Placeholder: "PEM 或 Hex 私钥"},
				{Key: "publicKey", Label: "公钥", Type: "textarea", Mono: true, Placeholder: "PEM 或 04 开头非压缩点 Hex"},
				selectField("sigHash", "签名摘要", "SHA256", opts("SHA256", "SHA256", "SHA384", "SHA384", "SHA512", "SHA512")),
			},
		},
		{
			ID: "ecdh", Name: "ECDH", Family: "asymmetric",
			Description: "椭圆曲线密钥协商(派生共享密钥)",
			Actions:     []string{"deriveKey", "generateKey"},
			Fields: []Field{
				selectField("curve", "椭圆曲线", "P256", opts("P-256", "P256", "P-384", "P384")),
				{Key: "privateKey", Label: "本方私钥", Type: "textarea", Mono: true, Secret: true, Placeholder: "PEM 或 Hex 私钥"},
				{Key: "peerPublicKey", Label: "对端公钥", Type: "textarea", Mono: true, Placeholder: "PEM 或 04 开头非压缩点 Hex"},
			},
		},
		{
			ID: "sm3", Name: "SM3", Family: "digest",
			Description: "国密密码杂凑算法(GB/T 32905), 输出 256 位",
			Actions:     []string{"hash"},
		},
		{
			ID: "md5", Name: "MD5", Family: "digest",
			Description: "MD5 摘要(仅兼容校验用途)",
			Actions:     []string{"hash"},
		},
		{
			ID: "sha1", Name: "SHA-1", Family: "digest",
			Description: "SHA-1 摘要(仅兼容旧系统)",
			Actions:     []string{"hash"},
		},
		{
			ID: "sha224", Name: "SHA-224", Family: "digest",
			Description: "SHA-224 摘要",
			Actions:     []string{"hash"},
		},
		{
			ID: "sha256", Name: "SHA-256", Family: "digest",
			Description: "SHA-256 摘要",
			Actions:     []string{"hash"},
		},
		{
			ID: "sha384", Name: "SHA-384", Family: "digest",
			Description: "SHA-384 摘要",
			Actions:     []string{"hash"},
		},
		{
			ID: "sha512", Name: "SHA-512", Family: "digest",
			Description: "SHA-512 摘要",
			Actions:     []string{"hash"},
		},
		{
			ID: "hmac", Name: "HMAC", Family: "digest",
			Description: "基于密钥的消息认证码",
			Actions:     []string{"hash", "generateKey"},
			Fields: []Field{
				{Key: "key", Label: "HMAC 密钥", Type: "text", Mono: true, Secret: true, Placeholder: "密钥字节串"},
				keyFormatField("keyFormat", "密钥格式", "hex"),
				selectField("hashAlg", "底层摘要", "SHA256", opts("SM3", "SM3", "SHA256", "SHA256", "SHA224", "SHA224", "SHA1", "SHA1", "SHA384", "SHA384", "SHA512", "SHA512", "MD5", "MD5")),
				{Key: "keyLen", Label: "生成密钥长度(字节)", Type: "number", Default: 32, Min: 1, Max: 256},
			},
		},
		{
			ID: "pbkdf2", Name: "PBKDF2", Family: "kdf",
			Description: "基于口令的密钥派生(PBKDF2-HMAC)",
			Actions:     []string{"deriveKey"},
			Fields: []Field{
				{Key: "salt", Label: "盐值 (Salt)", Type: "text", Mono: true, Placeholder: "盐值文本"},
				{Key: "iterations", Label: "迭代次数", Type: "number", Default: 10000, Min: 1, Max: 10000000},
				{Key: "keyLen", Label: "派生长度(字节)", Type: "number", Default: 32, Min: 1, Max: 256},
				selectField("hashAlg", "底层摘要", "SHA256", opts("SHA256", "SHA256", "SM3", "SM3", "SHA224", "SHA224", "SHA1", "SHA1", "SHA512", "SHA512")),
			},
		},
		{
			ID: "codec", Name: "Hex / Base64", Family: "codec",
			Description: "文本与 Hex / Base64 / Base64 URL-safe 编码互转",
			Actions:     []string{"encode", "decode"},
		},
	}
}

// algorithmMap 构建算法 ID → 定义映射。
func algorithmMap() map[string]Algorithm {
	out := make(map[string]Algorithm)
	for _, a := range catalog() {
		out[a.ID] = a
	}
	return out
}

// defaultParams 返回算法参数字段默认值(用于补齐/规范化)。
func defaultParams(alg Algorithm) map[string]any {
	out := make(map[string]any)
	for _, f := range alg.Fields {
		if f.Default != nil {
			switch v := f.Default.(type) {
			case int:
				out[f.Key] = float64(v)
			default:
				out[f.Key] = v
			}
		} else if f.Type == "select" && len(f.Options) > 0 {
			out[f.Key] = f.Options[0].Value
		}
	}
	return out
}
