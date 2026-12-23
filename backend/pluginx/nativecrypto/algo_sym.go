package nativecrypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/rc4"
	"errors"
	"fmt"
	"strings"

	"github.com/emmansun/gmsm/sm4"
	"golang.org/x/crypto/chacha20"
)

// newSymBlock 按算法创建分组密码(校验密钥长度)。
func newSymBlock(algo string, key []byte) (cipher.Block, error) {
	switch algo {
	case "sm4":
		if len(key) != 16 {
			return nil, fmt.Errorf("SM4 密钥必须为 16 字节，当前 %d 字节", len(key))
		}
		b, err := sm4.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("SM4 初始化失败: %v", err)
		}
		return b, nil
	case "aes":
		b, err := aes.NewCipher(key)
		if err != nil {
			return nil, errors.New("AES 密钥长度必须为 16、24 或 32 字节")
		}
		return b, nil
	case "des":
		if len(key) != 8 {
			return nil, fmt.Errorf("DES 密钥必须为 8 字节，当前 %d 字节", len(key))
		}
		b, err := des.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("DES 初始化失败: %v", err)
		}
		return b, nil
	case "3des":
		if len(key) != 24 {
			return nil, fmt.Errorf("3DES 密钥必须为 24 字节，当前 %d 字节", len(key))
		}
		b, err := des.NewTripleDESCipher(key)
		if err != nil {
			return nil, fmt.Errorf("3DES 初始化失败: %v", err)
		}
		return b, nil
	default:
		return nil, fmt.Errorf("不支持的对称算法: %s", algo)
	}
}

// decodeKeyParam 解析密钥/IV 参数(按 keyFormat / ivFormat)。
func decodeParamBytes(p map[string]any, valueKey, formatKey, label string) ([]byte, error) {
	text := getString(p, valueKey)
	if text == "" {
		return nil, fmt.Errorf("请输入%s", label)
	}
	return decodeData(text, getString(p, formatKey), label)
}

// symmetricEncrypt 对称加密(分组模式 + 流密码)。
func symmetricEncrypt(algo string, p map[string]any, plain []byte) ([]byte, error) {
	key, err := decodeParamBytes(p, "key", "keyFormat", "密钥")
	if err != nil {
		return nil, err
	}
	switch algo {
	case "rc4":
		c, err := rc4.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("RC4 初始化失败: %v", err)
		}
		out := make([]byte, len(plain))
		c.XORKeyStream(out, plain)
		return out, nil
	case "chacha20":
		if len(key) != chacha20.KeySize {
			return nil, fmt.Errorf("ChaCha20 密钥必须为 32 字节，当前 %d 字节", len(key))
		}
		nonce, err := decodeParamBytes(p, "iv", "ivFormat", "Nonce")
		if err != nil {
			return nil, err
		}
		if len(nonce) != chacha20.NonceSize {
			return nil, fmt.Errorf("ChaCha20 Nonce 必须为 12 字节，当前 %d 字节", len(nonce))
		}
		c, err := chacha20.NewUnauthenticatedCipher(key, nonce)
		if err != nil {
			return nil, fmt.Errorf("ChaCha20 初始化失败: %v", err)
		}
		out := make([]byte, len(plain))
		c.XORKeyStream(out, plain)
		return out, nil
	}

	block, err := newSymBlock(algo, key)
	if err != nil {
		return nil, err
	}
	mode := strings.ToUpper(getString(p, "mode"))
	if mode == "" {
		mode = "CBC"
	}
	if mode == "GCM" {
		if block.BlockSize() != 16 {
			return nil, errors.New("GCM 模式仅支持 128 位分组算法（SM4/AES）")
		}
		iv, err := decodeParamBytes(p, "iv", "ivFormat", "IV / Nonce")
		if err != nil {
			return nil, err
		}
		gcm, err := newGCM(block, len(iv))
		if err != nil {
			return nil, err
		}
		out := gcm.Seal(nil, iv, plain, []byte(getString(p, "aad")))
		return out, nil
	}

	padding := normalizePadding(getString(p, "padding"))
	if mode == "ECB" {
		data, err := padForMode(plain, block.BlockSize(), padding)
		if err != nil {
			return nil, err
		}
		return encryptECB(block, data), nil
	}

	iv, err := decodeParamBytes(p, "iv", "ivFormat", "IV")
	if err != nil {
		return nil, err
	}
	if len(iv) != block.BlockSize() {
		return nil, fmt.Errorf("%s 模式 IV 长度必须为 %d 字节，当前 %d 字节", mode, block.BlockSize(), len(iv))
	}
	switch mode {
	case "CBC":
		data, err := padForMode(plain, block.BlockSize(), padding)
		if err != nil {
			return nil, err
		}
		out := make([]byte, len(data))
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, data)
		return out, nil
	case "CTR":
		out := make([]byte, len(plain))
		cipher.NewCTR(block, iv).XORKeyStream(out, plain)
		return out, nil
	case "CFB":
		out := make([]byte, len(plain))
		cipher.NewCFBEncrypter(block, iv).XORKeyStream(out, plain)
		return out, nil
	case "OFB":
		out := make([]byte, len(plain))
		cipher.NewOFB(block, iv).XORKeyStream(out, plain)
		return out, nil
	default:
		return nil, fmt.Errorf("不支持的加密模式: %s", mode)
	}
}

// symmetricDecrypt 对称解密。
func symmetricDecrypt(algo string, p map[string]any, encrypted []byte) ([]byte, error) {
	key, err := decodeParamBytes(p, "key", "keyFormat", "密钥")
	if err != nil {
		return nil, err
	}
	switch algo {
	case "rc4":
		c, err := rc4.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("RC4 初始化失败: %v", err)
		}
		out := make([]byte, len(encrypted))
		c.XORKeyStream(out, encrypted)
		return out, nil
	case "chacha20":
		if len(key) != chacha20.KeySize {
			return nil, fmt.Errorf("ChaCha20 密钥必须为 32 字节，当前 %d 字节", len(key))
		}
		nonce, err := decodeParamBytes(p, "iv", "ivFormat", "Nonce")
		if err != nil {
			return nil, err
		}
		if len(nonce) != chacha20.NonceSize {
			return nil, fmt.Errorf("ChaCha20 Nonce 必须为 12 字节，当前 %d 字节", len(nonce))
		}
		c, err := chacha20.NewUnauthenticatedCipher(key, nonce)
		if err != nil {
			return nil, fmt.Errorf("ChaCha20 初始化失败: %v", err)
		}
		out := make([]byte, len(encrypted))
		c.XORKeyStream(out, encrypted)
		return out, nil
	}

	block, err := newSymBlock(algo, key)
	if err != nil {
		return nil, err
	}
	mode := strings.ToUpper(getString(p, "mode"))
	if mode == "" {
		mode = "CBC"
	}
	if mode == "GCM" {
		if block.BlockSize() != 16 {
			return nil, errors.New("GCM 模式仅支持 128 位分组算法（SM4/AES）")
		}
		iv, err := decodeParamBytes(p, "iv", "ivFormat", "IV / Nonce")
		if err != nil {
			return nil, err
		}
		gcm, err := newGCM(block, len(iv))
		if err != nil {
			return nil, err
		}
		out, err := gcm.Open(nil, iv, encrypted, []byte(getString(p, "aad")))
		if err != nil {
			return nil, errors.New("GCM 认证失败（密文被篡改，或密钥/IV/AAD 不匹配）")
		}
		return out, nil
	}

	padding := normalizePadding(getString(p, "padding"))
	if mode == "ECB" {
		if len(encrypted) == 0 || len(encrypted)%block.BlockSize() != 0 {
			return nil, errors.New("密文长度不是分组长度的整数倍")
		}
		plain := decryptECB(block, encrypted)
		return unpadForMode(plain, block.BlockSize(), padding)
	}

	iv, err := decodeParamBytes(p, "iv", "ivFormat", "IV")
	if err != nil {
		return nil, err
	}
	if len(iv) != block.BlockSize() {
		return nil, fmt.Errorf("%s 模式 IV 长度必须为 %d 字节，当前 %d 字节", mode, block.BlockSize(), len(iv))
	}
	switch mode {
	case "CBC":
		if len(encrypted) == 0 || len(encrypted)%block.BlockSize() != 0 {
			return nil, errors.New("密文长度不是分组长度的整数倍")
		}
		plain := make([]byte, len(encrypted))
		cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, encrypted)
		return unpadForMode(plain, block.BlockSize(), padding)
	case "CTR":
		out := make([]byte, len(encrypted))
		cipher.NewCTR(block, iv).XORKeyStream(out, encrypted)
		return out, nil
	case "CFB":
		out := make([]byte, len(encrypted))
		cipher.NewCFBDecrypter(block, iv).XORKeyStream(out, encrypted)
		return out, nil
	case "OFB":
		out := make([]byte, len(encrypted))
		cipher.NewOFB(block, iv).XORKeyStream(out, encrypted)
		return out, nil
	default:
		return nil, fmt.Errorf("不支持的解密模式: %s", mode)
	}
}

// newGCM 按 IV 长度创建 GCM(推荐 12 字节, 其它长度使用自定义 Nonce 长度)。
func newGCM(block cipher.Block, ivLen int) (cipher.AEAD, error) {
	if ivLen <= 0 {
		return nil, errors.New("GCM 模式必须提供 IV / Nonce(推荐 12 字节)")
	}
	if ivLen == 12 {
		return cipher.NewGCM(block)
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, ivLen)
	if err != nil {
		return nil, fmt.Errorf("GCM 初始化失败: %v", err)
	}
	return gcm, nil
}

// canonicalPaddingValue 将填充方式别名(不区分大小写/首尾空白)映射为目录选项标准值。
// 兼容外部工具/旧配置常用写法(如 ZeroPadding、NoPadding、ISO7816-4)。
// 第二个返回值为 false 表示不是已知填充方式。
func canonicalPaddingValue(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pkcs7", "pkcs#7", "pkcs7padding", "pkcs7-padding":
		return "PKCS7", true
	case "pkcs5", "pkcs#5", "pkcs5padding", "pkcs5-padding":
		return "PKCS5", true
	case "zero", "zeropadding", "zero-padding", "zero padding":
		return "Zero", true
	case "iso10126", "iso10126padding", "iso10126-padding":
		return "ISO10126", true
	case "iso7816", "iso7816-4", "iso7816padding", "iso7816-padding":
		return "ISO7816", true
	case "none", "nopadding", "no-padding", "no padding":
		return "None", true
	}
	return "", false
}

// normalizePadding 规范化填充方式(PKCS7/PKCS5/Zero/ISO10126/ISO7816/None)。
func normalizePadding(raw string) string {
	if v, ok := canonicalPaddingValue(raw); ok {
		return v
	}
	return "PKCS7"
}

// padForMode 按填充方式补齐到分组长度的整数倍(仅 ECB/CBC 使用)。
func padForMode(data []byte, blockSize int, padding string) ([]byte, error) {
	switch padding {
	case "PKCS7", "PKCS5":
		// 分组密码下 PKCS5 与 PKCS7 填充规则一致(填充字节数 1..blockSize)。
		return pkcs7Pad(data, blockSize)
	case "ISO10126":
		return iso10126Pad(data, blockSize)
	case "ISO7816":
		return iso7816Pad(data, blockSize)
	case "Zero":
		return zeroPad(data, blockSize), nil
	default:
		if len(data)%blockSize != 0 {
			return nil, errors.New("数据长度不是分组长度的整数倍，请选择 PKCS7 或 Zero 填充")
		}
		return data, nil
	}
}

// unpadForMode 按填充方式去除填充。
func unpadForMode(data []byte, blockSize int, padding string) ([]byte, error) {
	switch padding {
	case "PKCS7", "PKCS5":
		return pkcs7Unpad(data, blockSize)
	case "ISO10126":
		return iso10126Unpad(data, blockSize)
	case "ISO7816":
		return iso7816Unpad(data, blockSize)
	case "Zero":
		return zeroUnpad(data), nil
	default:
		return data, nil
	}
}

// encryptECB ECB 模式逐块加密(数据长度需已补齐)。
func encryptECB(block cipher.Block, data []byte) []byte {
	bs := block.BlockSize()
	out := make([]byte, len(data))
	for i := 0; i < len(data); i += bs {
		block.Encrypt(out[i:i+bs], data[i:i+bs])
	}
	return out
}

// decryptECB ECB 模式逐块解密。
func decryptECB(block cipher.Block, data []byte) []byte {
	bs := block.BlockSize()
	out := make([]byte, len(data))
	for i := 0; i < len(data); i += bs {
		block.Decrypt(out[i:i+bs], data[i:i+bs])
	}
	return out
}

// symKeySize 返回对称算法默认密钥字节长度(生成密钥用)。
func symKeySize(algo string) int {
	switch algo {
	case "sm4", "aes":
		return 16
	case "des":
		return 8
	case "3des":
		return 24
	case "chacha20":
		return 32
	case "rc4":
		return 16
	}
	return 16
}
