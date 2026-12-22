package nativecrypto

import (
	"errors"
	"fmt"
	"strings"
)

// runRequest 一次运算请求(参数已规范化)。
type runRequest struct {
	Action       string
	Algorithm    string
	Params       map[string]any
	Input        []byte
	OutputFormat string
	Signature    []byte
}

// isSymAlgo 判断是否为对称算法。
func isSymAlgo(id string) bool {
	switch id {
	case "sm4", "aes", "des", "3des", "rc4", "chacha20":
		return true
	}
	return false
}

// isDigestAlgo 判断是否为纯摘要算法。
func isDigestAlgo(id string) bool {
	switch id {
	case "sm3", "md5", "sha1", "sha224", "sha256", "sha384", "sha512":
		return true
	}
	return false
}

// actionAllowed 校验算法是否支持该动作。
func actionAllowed(alg Algorithm, action string) bool {
	for _, a := range alg.Actions {
		if a == action {
			return true
		}
	}
	return false
}

// execute 按算法与动作执行运算, 返回结果状态字段(output / valid / key / publicKey / privateKey 等)。
func execute(alg Algorithm, req runRequest) (map[string]any, error) {
	outFmt := normalizeFormat(req.OutputFormat, "hex")
	if !actionAllowed(alg, req.Action) {
		return nil, fmt.Errorf("%s 不支持该操作: %s", alg.Name, req.Action)
	}
	p := req.Params

	// 生成密钥类动作
	if req.Action == "generateKey" {
		switch {
		case isSymAlgo(alg.ID):
			if outFmt == "utf8" {
				return nil, errors.New("生成密钥的输出格式请选择 Hex 或 Base64")
			}
			key, err := randomBytes(symKeySize(alg.ID))
			if err != nil {
				return nil, err
			}
			out, err := encodeData(key, outFmt)
			if err != nil {
				return nil, err
			}
			return map[string]any{"key": out, "keyFormat": outFmt, "bytes": len(key)}, nil
		case alg.ID == "hmac":
			n := getInt(p, "keyLen", 32)
			if n < 1 || n > 256 {
				return nil, errors.New("HMAC 密钥长度需在 1 ~ 256 字节之间")
			}
			if outFmt == "utf8" {
				return nil, errors.New("生成密钥的输出格式请选择 Hex 或 Base64")
			}
			key, err := randomBytes(n)
			if err != nil {
				return nil, err
			}
			out, err := encodeData(key, outFmt)
			if err != nil {
				return nil, err
			}
			return map[string]any{"key": out, "keyFormat": outFmt, "bytes": n}, nil
		case alg.ID == "sm2":
			format := keyFormatOf(p)
			return generateSM2KeyPair(format)
		case alg.ID == "rsa":
			return generateRSAKeyPair(p)
		case alg.ID == "ecdsa" || alg.ID == "ecdh":
			return generateECKeyPair(p)
		}
		return nil, fmt.Errorf("%s 不支持生成密钥", alg.Name)
	}

	// 对称加解密
	if isSymAlgo(alg.ID) {
		var out []byte
		var err error
		if req.Action == "encrypt" {
			out, err = symmetricEncrypt(alg.ID, p, req.Input)
		} else {
			out, err = symmetricDecrypt(alg.ID, p, req.Input)
		}
		if err != nil {
			return nil, err
		}
		encoded, err := encodeData(out, outFmt)
		if err != nil {
			return nil, err
		}
		return map[string]any{"output": encoded, "bytes": len(out)}, nil
	}

	// 纯摘要
	if isDigestAlgo(alg.ID) {
		sum, err := runHash(alg.ID, req.Input)
		if err != nil {
			return nil, err
		}
		encoded, err := encodeData(sum, outFmt)
		if err != nil {
			return nil, err
		}
		return map[string]any{"output": encoded, "bytes": len(sum)}, nil
	}

	switch alg.ID {
	case "hmac":
		sum, err := runHMAC(p, req.Input)
		if err != nil {
			return nil, err
		}
		encoded, err := encodeData(sum, outFmt)
		if err != nil {
			return nil, err
		}
		return map[string]any{"output": encoded, "bytes": len(sum)}, nil
	case "pbkdf2":
		key, err := runPBKDF2(req.Input, p)
		if err != nil {
			return nil, err
		}
		encoded, err := encodeData(key, outFmt)
		if err != nil {
			return nil, err
		}
		return map[string]any{"output": encoded, "bytes": len(key)}, nil
	case "codec":
		encoded, err := encodeData(req.Input, outFmt)
		if err != nil {
			return nil, err
		}
		return map[string]any{"output": encoded, "bytes": len(req.Input)}, nil
	case "sm2":
		data, err := runSM2(req.Action, p, req.Input, req.Signature)
		if err != nil {
			return nil, err
		}
		return finishAsymResult(data, outFmt)
	case "rsa":
		data, err := runRSA(req.Action, p, req.Input, req.Signature)
		if err != nil {
			return nil, err
		}
		return finishAsymResult(data, outFmt)
	case "ecdsa":
		data, err := runECDSA(req.Action, p, req.Input, req.Signature)
		if err != nil {
			return nil, err
		}
		return finishAsymResult(data, outFmt)
	case "ecdh":
		secret, err := runECDH(p)
		if err != nil {
			return nil, err
		}
		encoded, err := encodeData(secret, outFmt)
		if err != nil {
			return nil, err
		}
		return map[string]any{"output": encoded, "bytes": len(secret)}, nil
	}
	return nil, fmt.Errorf("不支持的算法: %s", alg.ID)
}

// finishAsymResult 将非对称运算返回的原始字节按输出格式编码; 验签结果原样返回。
func finishAsymResult(data map[string]any, outFmt string) (map[string]any, error) {
	if raw, ok := data["bytes"].([]byte); ok {
		encoded, err := encodeData(raw, outFmt)
		if err != nil {
			return nil, err
		}
		return map[string]any{"output": encoded, "bytes": len(raw)}, nil
	}
	if valid, ok := data["valid"].(bool); ok {
		return map[string]any{"valid": valid}, nil
	}
	if len(data) > 0 {
		return data, nil
	}
	return nil, errors.New("运算未返回结果")
}

// normalizeAction 规范化动作名为目录使用的驼峰形式。
func normalizeAction(raw string) string {
	a := strings.ToLower(strings.TrimSpace(raw))
	switch a {
	case "generatekey", "generate":
		return "generateKey"
	case "derivekey", "derive":
		return "deriveKey"
	case "encrypt", "decrypt", "hash", "sign", "verify", "encode", "decode":
		return a
	}
	return a
}
