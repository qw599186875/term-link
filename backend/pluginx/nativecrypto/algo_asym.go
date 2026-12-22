package nativecrypto

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"math/big"
	"strings"

	"github.com/emmansun/gmsm/sm2"
)

// ---------- 密钥解析工具 ----------

// pickCurve 选择标准椭圆曲线。
func pickCurve(name string) elliptic.Curve {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "P384", "P-384", "SECP384R1":
		return elliptic.P384()
	default:
		return elliptic.P256()
	}
}

// keyFormatOf 返回密钥文本编码格式(未填写时默认 hex)。
func keyFormatOf(p map[string]any) string {
	return normalizeFormat(getString(p, "keyFormat"), "hex")
}

// decodeKeyText 解析密钥文本: 支持 PEM 时由调用方处理, 这里仅按 hex/base64 解码。
func decodeKeyText(text, format, label string) ([]byte, error) {
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("请输入%s", label)
	}
	data, err := decodeData(text, format, label)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%s为空", label)
	}
	return data, nil
}

// parseSM2PublicKey 解析 SM2 公钥(65 字节非压缩点, 04 开头)。
func parseSM2PublicKey(text string, format string) (*ecdsa.PublicKey, error) {
	data, err := decodeKeyText(text, format, "SM2 公钥")
	if err != nil {
		return nil, err
	}
	pub, err := sm2.NewPublicKey(data)
	if err != nil {
		return nil, errors.New("SM2 公钥格式不正确（需为 04 开头的 65 字节非压缩点）")
	}
	return pub, nil
}

// parseSM2PrivateKey 解析 SM2 私钥(32 字节, 不足时左侧补零)。
func parseSM2PrivateKey(text string, format string) (*sm2.PrivateKey, error) {
	data, err := decodeKeyText(text, format, "SM2 私钥")
	if err != nil {
		return nil, err
	}
	if len(data) > 32 {
		return nil, fmt.Errorf("SM2 私钥长度应为 32 字节，当前 %d 字节", len(data))
	}
	if len(data) < 32 {
		padded := make([]byte, 32)
		copy(padded[32-len(data):], data)
		data = padded
	}
	priv, err := sm2.NewPrivateKey(data)
	if err != nil {
		return nil, errors.New("SM2 私钥无效（数值超出有效范围）")
	}
	return priv, nil
}

// parsePEMBlock 解析首个 PEM 块。
func parsePEMBlock(text, label string) (*pem.Block, error) {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return nil, fmt.Errorf("请输入%s", label)
	}
	// 兼容用户粘贴时把换行转义成字面量 \n 的情况。
	if !strings.Contains(clean, "\n") && strings.Contains(clean, `\n`) {
		clean = strings.ReplaceAll(clean, `\n`, "\n")
	}
	block, _ := pem.Decode([]byte(clean))
	if block == nil {
		return nil, fmt.Errorf("%s不是合法的 PEM 文本", label)
	}
	return block, nil
}

// parseRSAPublicKey 解析 RSA 公钥(PKIX 或 PKCS#1 PEM)。
func parseRSAPublicKey(text string) (*rsa.PublicKey, error) {
	block, err := parsePEMBlock(text, "RSA 公钥")
	if err != nil {
		return nil, err
	}
	if pub, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		if rsaPub, ok := pub.(*rsa.PublicKey); ok {
			return rsaPub, nil
		}
		return nil, errors.New("公钥不是 RSA 类型")
	}
	if pub, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return pub, nil
	}
	return nil, errors.New("RSA 公钥解析失败（需为 PKIX 或 PKCS#1 PEM）")
}

// parseRSAPrivateKey 解析 RSA 私钥(PKCS#1 或 PKCS#8 PEM)。
func parseRSAPrivateKey(text string) (*rsa.PrivateKey, error) {
	block, err := parsePEMBlock(text, "RSA 私钥")
	if err != nil {
		return nil, err
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rsaKey, ok := key.(*rsa.PrivateKey); ok {
			return rsaKey, nil
		}
		return nil, errors.New("私钥不是 RSA 类型")
	}
	return nil, errors.New("RSA 私钥解析失败（需为 PKCS#1 或 PKCS#8 PEM，不支持加密私钥）")
}

// parseECPrivateKey 解析 ECDSA/ECDH 私钥(PEM 或 hex/base64 原始标量)。
func parseECPrivateKey(text, curveName string) (*ecdsa.PrivateKey, error) {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return nil, errors.New("请输入椭圆曲线私钥")
	}
	if strings.Contains(clean, "BEGIN ") {
		block, err := parsePEMBlock(clean, "椭圆曲线私钥")
		if err != nil {
			return nil, err
		}
		if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			return key, nil
		}
		if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			if ecKey, ok := key.(*ecdsa.PrivateKey); ok {
				return ecKey, nil
			}
			return nil, errors.New("私钥不是椭圆曲线类型")
		}
		return nil, errors.New("椭圆曲线私钥解析失败（需为 SEC1 或 PKCS#8 PEM）")
	}
	data, err := decodeData(clean, "hex", "私钥")
	if err != nil {
		return nil, err
	}
	curve := pickCurve(curveName)
	byteLen := (curve.Params().BitSize + 7) / 8
	if len(data) > byteLen {
		return nil, fmt.Errorf("私钥长度超出曲线长度（应为 %d 字节以内）", byteLen)
	}
	k := new(big.Int).SetBytes(data)
	if k.Sign() <= 0 || k.Cmp(curve.Params().N) >= 0 {
		return nil, errors.New("椭圆曲线私钥数值超出有效范围")
	}
	x, y := curve.ScalarBaseMult(data)
	priv := &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{Curve: curve, X: x, Y: y},
		D:         k,
	}
	return priv, nil
}

// parseECPublicKey 解析 ECDSA/ECDH 公钥(PEM 或 04 开头非压缩点 hex/base64)。
func parseECPublicKey(text, curveName string) (*ecdsa.PublicKey, error) {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return nil, errors.New("请输入椭圆曲线公钥")
	}
	if strings.Contains(clean, "BEGIN ") {
		block, err := parsePEMBlock(clean, "椭圆曲线公钥")
		if err != nil {
			return nil, err
		}
		pub, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, errors.New("椭圆曲线公钥解析失败（需为 PKIX PEM）")
		}
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok {
			return nil, errors.New("公钥不是椭圆曲线类型")
		}
		return ecPub, nil
	}
	data, err := decodeData(clean, "hex", "公钥")
	if err != nil {
		return nil, err
	}
	curve := pickCurve(curveName)
	byteLen := (curve.Params().BitSize + 7) / 8
	if len(data) == 1+2*byteLen && data[0] == 0x04 {
		x, y := elliptic.Unmarshal(curve, data)
		if x == nil {
			return nil, errors.New("公钥不在指定椭圆曲线上")
		}
		return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
	}
	if len(data) == 2*byteLen {
		uncompressed := make([]byte, 1+2*byteLen)
		uncompressed[0] = 0x04
		copy(uncompressed[1:], data)
		x, y := elliptic.Unmarshal(curve, uncompressed)
		if x == nil {
			return nil, errors.New("公钥不在指定椭圆曲线上")
		}
		return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
	}
	return nil, fmt.Errorf("椭圆曲线公钥格式不正确（需为 PEM 或 %d 字节非压缩点）", 1+2*byteLen)
}

// digestHash 按算法名返回 crypto.Hash 与摘要构造函数(用于 RSA/ECDSA)。
func digestHash(name string) (crypto.Hash, func() hash.Hash, error) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "SHA1", "SHA-1":
		return crypto.SHA1, sha1.New, nil
	case "SHA384", "SHA-384":
		return crypto.SHA384, sha512.New384, nil
	case "SHA512", "SHA-512":
		return crypto.SHA512, sha512.New, nil
	case "", "SHA256", "SHA-256":
		return crypto.SHA256, sha256.New, nil
	}
	return 0, nil, fmt.Errorf("不支持的摘要算法: %s", name)
}

// computeDigest 计算摘要。
func computeDigest(f func() hash.Hash, input []byte) []byte {
	h := f()
	_, _ = h.Write(input)
	return h.Sum(nil)
}

// ---------- SM2 ----------

// sm2Order 解析密文拼接顺序, 返回加解密选项。
func sm2SplicingOrder(raw string) (*sm2.EncrypterOpts, *sm2.DecrypterOpts) {
	if strings.EqualFold(strings.TrimSpace(raw), "C1C2C3") {
		return sm2.NewPlainEncrypterOpts(sm2.MarshalUncompressed, sm2.C1C2C3), sm2.NewPlainDecrypterOpts(sm2.C1C2C3)
	}
	return sm2.NewPlainEncrypterOpts(sm2.MarshalUncompressed, sm2.C1C3C2), sm2.NewPlainDecrypterOpts(sm2.C1C3C2)
}

// runSM2 执行 SM2 加解密/签名验签(返回原始结果字节或验签结果)。
func runSM2(action string, p map[string]any, input, sig []byte) (map[string]any, error) {
	format := keyFormatOf(p)
	switch action {
	case "encrypt":
		pub, err := parseSM2PublicKey(getString(p, "publicKey"), format)
		if err != nil {
			return nil, err
		}
		encOpts, _ := sm2SplicingOrder(getString(p, "cipherMode"))
		out, err := sm2.Encrypt(rand.Reader, pub, input, encOpts)
		if err != nil {
			return nil, fmt.Errorf("SM2 加密失败: %v", err)
		}
		return map[string]any{"bytes": out}, nil
	case "decrypt":
		priv, err := parseSM2PrivateKey(getString(p, "privateKey"), format)
		if err != nil {
			return nil, err
		}
		_, decOpts := sm2SplicingOrder(getString(p, "cipherMode"))
		out, err := priv.Decrypt(rand.Reader, input, decOpts)
		if err != nil {
			return nil, errors.New("SM2 解密失败（私钥、密文格式或 C1C3C2/C1C2C3 不匹配）")
		}
		return map[string]any{"bytes": out}, nil
	case "sign":
		priv, err := parseSM2PrivateKey(getString(p, "privateKey"), format)
		if err != nil {
			return nil, err
		}
		uid := []byte(getString(p, "userId"))
		out, err := priv.Sign(rand.Reader, input, sm2.NewSM2SignerOption(true, uid))
		if err != nil {
			return nil, fmt.Errorf("SM2 签名失败: %v", err)
		}
		return map[string]any{"bytes": out}, nil
	case "verify":
		pub, err := parseSM2PublicKey(getString(p, "publicKey"), format)
		if err != nil {
			return nil, err
		}
		uid := []byte(getString(p, "userId"))
		valid := sm2.VerifyASN1WithSM2(pub, uid, input, sig)
		return map[string]any{"valid": valid}, nil
	}
	return nil, fmt.Errorf("SM2 不支持的动作: %s", action)
}

// generateSM2KeyPair 生成 SM2 密钥对(原始字节输出, 编码由调用方处理)。
func generateSM2KeyPair(format string) (map[string]any, error) {
	priv, err := sm2.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("生成 SM2 密钥对失败: %v", err)
	}
	byteLen := (sm2.P256().Params().BitSize + 7) / 8
	privBytes := make([]byte, byteLen)
	priv.D.FillBytes(privBytes)
	pubBytes := elliptic.Marshal(sm2.P256(), priv.X, priv.Y)
	return map[string]any{
		"publicKey":  encodeOrBlank(pubBytes, format),
		"privateKey": encodeOrBlank(privBytes, format),
		"keyFormat":  format,
	}, nil
}

// encodeOrBlank 编码字节; 失败时返回空串(调用方会在后续校验发现)。
func encodeOrBlank(data []byte, format string) string {
	s, err := encodeData(data, format)
	if err != nil {
		return ""
	}
	return s
}

// ---------- RSA ----------

// rsaOAEPHash 返回 OAEP 使用的摘要。
func rsaOAEPHash(name string) (hash.Hash, crypto.Hash, error) {
	h, f, err := digestHash(name)
	if err != nil {
		return nil, 0, err
	}
	return f(), h, nil
}

// runRSA 执行 RSA 加解密/签名验签。
func runRSA(action string, p map[string]any, input, sig []byte) (map[string]any, error) {
	switch action {
	case "encrypt":
		pub, err := parseRSAPublicKey(getString(p, "publicKey"))
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(getString(p, "rsaPadding"), "OAEP") {
			h, _, err := rsaOAEPHash(getString(p, "oaepHash"))
			if err != nil {
				return nil, err
			}
			out, err := rsa.EncryptOAEP(h, rand.Reader, pub, input, nil)
			if err != nil {
				return nil, fmt.Errorf("RSA-OAEP 加密失败: %v", err)
			}
			return map[string]any{"bytes": out}, nil
		}
		out, err := rsa.EncryptPKCS1v15(rand.Reader, pub, input)
		if err != nil {
			return nil, fmt.Errorf("RSA 加密失败(明文过长或公钥无效): %v", err)
		}
		return map[string]any{"bytes": out}, nil
	case "decrypt":
		priv, err := parseRSAPrivateKey(getString(p, "privateKey"))
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(getString(p, "rsaPadding"), "OAEP") {
			h, _, err := rsaOAEPHash(getString(p, "oaepHash"))
			if err != nil {
				return nil, err
			}
			out, err := rsa.DecryptOAEP(h, rand.Reader, priv, input, nil)
			if err != nil {
				return nil, errors.New("RSA-OAEP 解密失败（私钥或填充/摘要不匹配）")
			}
			return map[string]any{"bytes": out}, nil
		}
		out, err := rsa.DecryptPKCS1v15(rand.Reader, priv, input)
		if err != nil {
			return nil, errors.New("RSA 解密失败（私钥不匹配或密文无效）")
		}
		return map[string]any{"bytes": out}, nil
	case "sign":
		priv, err := parseRSAPrivateKey(getString(p, "privateKey"))
		if err != nil {
			return nil, err
		}
		h, f, err := digestHash(getString(p, "sigHash"))
		if err != nil {
			return nil, err
		}
		digest := computeDigest(f, input)
		var out []byte
		if strings.EqualFold(getString(p, "sigPadding"), "PKCS1v15") {
			out, err = rsa.SignPKCS1v15(rand.Reader, priv, h, digest)
		} else {
			out, err = rsa.SignPSS(rand.Reader, priv, h, digest, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: h})
		}
		if err != nil {
			return nil, fmt.Errorf("RSA 签名失败: %v", err)
		}
		return map[string]any{"bytes": out}, nil
	case "verify":
		pub, err := parseRSAPublicKey(getString(p, "publicKey"))
		if err != nil {
			return nil, err
		}
		h, f, err := digestHash(getString(p, "sigHash"))
		if err != nil {
			return nil, err
		}
		digest := computeDigest(f, input)
		var verr error
		if strings.EqualFold(getString(p, "sigPadding"), "PKCS1v15") {
			verr = rsa.VerifyPKCS1v15(pub, h, digest, sig)
		} else {
			verr = rsa.VerifyPSS(pub, h, digest, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthAuto, Hash: h})
		}
		return map[string]any{"valid": verr == nil}, nil
	}
	return nil, fmt.Errorf("RSA 不支持的动作: %s", action)
}

// generateRSAKeyPair 生成 RSA 密钥对(PEM 文本)。
func generateRSAKeyPair(p map[string]any) (map[string]any, error) {
	bits := getInt(p, "keyBits", 2048)
	if bits < 1024 || bits > 8192 {
		return nil, errors.New("RSA 密钥位数需在 1024 ~ 8192 之间")
	}
	priv, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return nil, fmt.Errorf("生成 RSA 密钥对失败: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("导出 RSA 公钥失败: %v", err)
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("导出 RSA 私钥失败: %v", err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})
	return map[string]any{
		"publicKey":  string(pubPEM),
		"privateKey": string(privPEM),
		"keyBits":    bits,
	}, nil
}

// ---------- ECDSA / ECDH ----------

// runECDSA 执行 ECDSA 签名验签。
func runECDSA(action string, p map[string]any, input, sig []byte) (map[string]any, error) {
	switch action {
	case "sign":
		priv, err := parseECPrivateKey(getString(p, "privateKey"), getString(p, "curve"))
		if err != nil {
			return nil, err
		}
		_, f, err := digestHash(getString(p, "sigHash"))
		if err != nil {
			return nil, err
		}
		out, err := ecdsa.SignASN1(rand.Reader, priv, computeDigest(f, input))
		if err != nil {
			return nil, fmt.Errorf("ECDSA 签名失败: %v", err)
		}
		return map[string]any{"bytes": out}, nil
	case "verify":
		pub, err := parseECPublicKey(getString(p, "publicKey"), getString(p, "curve"))
		if err != nil {
			return nil, err
		}
		_, f, err := digestHash(getString(p, "sigHash"))
		if err != nil {
			return nil, err
		}
		valid := ecdsa.VerifyASN1(pub, computeDigest(f, input), sig)
		return map[string]any{"valid": valid}, nil
	}
	return nil, fmt.Errorf("ECDSA 不支持的动作: %s", action)
}

// runECDH 执行 ECDH 共享密钥派生。
func runECDH(p map[string]any) ([]byte, error) {
	priv, err := parseECPrivateKey(getString(p, "privateKey"), getString(p, "curve"))
	if err != nil {
		return nil, err
	}
	peerPub, err := parseECPublicKey(getString(p, "peerPublicKey"), getString(p, "curve"))
	if err != nil {
		return nil, err
	}
	ecdhPriv, err := priv.ECDH()
	if err != nil {
		return nil, fmt.Errorf("私钥转换为 ECDH 失败: %v", err)
	}
	ecdhPub, err := peerPub.ECDH()
	if err != nil {
		return nil, fmt.Errorf("公钥转换为 ECDH 失败: %v", err)
	}
	secret, err := ecdhPriv.ECDH(ecdhPub)
	if err != nil {
		return nil, errors.New("ECDH 协商失败（公私钥不在同一条曲线）")
	}
	return secret, nil
}

// generateECKeyPair 生成 ECDSA/ECDH 密钥对(PEM 文本, PKCS#8 私钥 + PKIX 公钥)。
func generateECKeyPair(p map[string]any) (map[string]any, error) {
	curveName := getString(p, "curve")
	curve := pickCurve(curveName)
	if !strings.EqualFold(curveName, "P384") && !strings.EqualFold(curveName, "P-384") &&
		!strings.EqualFold(curveName, "P256") && !strings.EqualFold(curveName, "P-256") && curveName != "" {
		return nil, fmt.Errorf("不支持的椭圆曲线: %s", curveName)
	}
	priv, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("生成椭圆曲线密钥对失败: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("导出公钥失败: %v", err)
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("导出私钥失败: %v", err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})
	curveID := "P256"
	if curve == elliptic.P384() {
		curveID = "P384"
	}
	return map[string]any{
		"publicKey":  string(pubPEM),
		"privateKey": string(privPEM),
		"curve":      curveID,
	}, nil
}
