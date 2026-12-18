package vncx

import (
	"crypto/des"
)

// vncAuthKey 将 VNC 密码转为 DES 密钥: 每字节 bit 反转, 不足 8 字节补 0(超过截断)。
func vncAuthKey(password string) [8]byte {
	var key [8]byte
	n := len(password)
	if n > 8 {
		n = 8
	}
	for i := 0; i < n; i++ {
		key[i] = reverseBits(password[i])
	}
	return key
}

func reverseBits(b byte) byte {
	b = (b&0xF0)>>4 | (b&0x0F)<<4
	b = (b&0xCC)>>2 | (b&0x33)<<2
	b = (b&0xAA)>>1 | (b&0x55)<<1
	return b
}

// vncAuthResponse 计算 VNC 认证响应: 16 字节挑战分两块用 DES-ECB 加密。
func vncAuthResponse(password string, challenge []byte) ([]byte, error) {
	if len(challenge) != 16 {
		return nil, errBadChallenge
	}
	key := vncAuthKey(password)
	block, err := des.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	out := make([]byte, 16)
	block.Encrypt(out[0:8], challenge[0:8])
	block.Encrypt(out[8:16], challenge[8:16])
	return out, nil
}
