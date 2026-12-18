package vncx

import (
	"bytes"
	"crypto/des"
	"testing"
)

func TestReverseBits(t *testing.T) {
	cases := map[byte]byte{0x00: 0x00, 0xFF: 0xFF, 0x01: 0x80, 0x80: 0x01, 'a': 0x86}
	for in, want := range cases {
		if got := reverseBits(in); got != want {
			t.Fatalf("reverseBits(%02x) = %02x, want %02x", in, got, want)
		}
	}
}

func TestVncAuthKey(t *testing.T) {
	// 超过 8 字节截断, 不足补 0
	key := vncAuthKey("1234567890")
	for i := 0; i < 8; i++ {
		if key[i] != reverseBits("12345678"[i]) {
			t.Fatalf("key[%d] 错误", i)
		}
	}
	short := vncAuthKey("ab")
	if short[2] != 0 || short[7] != 0 {
		t.Fatalf("不足 8 字节应补 0: %v", short)
	}
}

func TestVncAuthResponseRoundTrip(t *testing.T) {
	challenge := []byte{
		0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70, 0x80,
		0x90, 0xA0, 0xB0, 0xC0, 0xD0, 0xE0, 0xF0, 0x01,
	}
	resp, err := vncAuthResponse("secret", challenge)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp) != 16 {
		t.Fatalf("响应长度应为 16, got %d", len(resp))
	}
	if bytes.Equal(resp, challenge) {
		t.Fatal("响应不应等于明文挑战")
	}
	// 用相同密钥解密两个 8 字节分组应还原挑战
	key := vncAuthKey("secret")
	block, err := des.NewCipher(key[:])
	if err != nil {
		t.Fatal(err)
	}
	dec := make([]byte, 16)
	block.Decrypt(dec[0:8], resp[0:8])
	block.Decrypt(dec[8:16], resp[8:16])
	if !bytes.Equal(dec, challenge) {
		t.Fatalf("DES 解密未还原挑战: %x", dec)
	}
	if _, err := vncAuthResponse("secret", challenge[:15]); err == nil {
		t.Fatal("挑战长度不足应报错")
	}
}

func TestVncAuthKeyIgnoredAfter8(t *testing.T) {
	// VNC 密码仅前 8 字节参与密钥
	a, _ := vncAuthResponse("12345678abc", make([]byte, 16))
	b, _ := vncAuthResponse("12345678xyz", make([]byte, 16))
	if !bytes.Equal(a, b) {
		t.Fatal("超过 8 字节的部分不应影响认证响应")
	}
}
