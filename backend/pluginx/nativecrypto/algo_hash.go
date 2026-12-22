package nativecrypto

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"
	"hash"
	"strings"

	"github.com/emmansun/gmsm/sm3"
	"golang.org/x/crypto/pbkdf2"
)

// hashFactory 按名称返回摘要构造函数。
func hashFactory(name string) (func() hash.Hash, error) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "SM3":
		return sm3.New, nil
	case "MD5":
		return md5.New, nil
	case "SHA1", "SHA-1":
		return sha1.New, nil
	case "SHA224", "SHA-224":
		return sha256.New224, nil
	case "SHA256", "SHA-256":
		return sha256.New, nil
	case "SHA384", "SHA-384":
		return sha512.New384, nil
	case "SHA512", "SHA-512":
		return sha512.New, nil
	}
	return nil, fmt.Errorf("不支持的摘要算法: %s", name)
}

// runHash 计算摘要。
func runHash(alg string, input []byte) ([]byte, error) {
	f, err := hashFactory(alg)
	if err != nil {
		return nil, err
	}
	h := f()
	_, _ = h.Write(input)
	return h.Sum(nil), nil
}

// runHMAC 计算 HMAC。
func runHMAC(p map[string]any, input []byte) ([]byte, error) {
	alg := getString(p, "hashAlg")
	if alg == "" {
		alg = "SHA256"
	}
	f, err := hashFactory(alg)
	if err != nil {
		return nil, err
	}
	key, err := decodeParamBytes(p, "key", "keyFormat", "HMAC 密钥")
	if err != nil {
		return nil, err
	}
	h := hmac.New(f, key)
	_, _ = h.Write(input)
	return h.Sum(nil), nil
}

// runPBKDF2 按 PBKDF2-HMAC 派生密钥。
func runPBKDF2(password []byte, p map[string]any) ([]byte, error) {
	alg := getString(p, "hashAlg")
	if alg == "" {
		alg = "SHA256"
	}
	f, err := hashFactory(alg)
	if err != nil {
		return nil, err
	}
	salt := getString(p, "salt")
	iterations := getInt(p, "iterations", 10000)
	keyLen := getInt(p, "keyLen", 32)
	if iterations < 1 || iterations > 10000000 {
		return nil, errors.New("迭代次数需在 1 ~ 10000000 之间")
	}
	if keyLen < 1 || keyLen > 256 {
		return nil, errors.New("派生长度需在 1 ~ 256 字节之间")
	}
	return pbkdf2.Key(password, []byte(salt), iterations, keyLen, f), nil
}
