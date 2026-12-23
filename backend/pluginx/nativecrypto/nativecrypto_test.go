package nativecrypto

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"termlink/backend/pluginx"
)

// fakeHost 内存宿主能力桩(模拟 storage 的 JSON 落盘与剪贴板)。
type fakeHost struct {
	storage map[string]any
	clip    string
}

func newFakeHost() *fakeHost {
	return &fakeHost{storage: map[string]any{}}
}

func (f *fakeHost) Call(capName, method string, params map[string]any) (any, error) {
	switch capName {
	case "storage":
		key, _ := params["key"].(string)
		switch method {
		case "get":
			return map[string]any{"value": f.storage[key]}, nil
		case "set":
			raw, err := json.Marshal(params["value"])
			if err != nil {
				return nil, err
			}
			var v any
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, err
			}
			f.storage[key] = v
			return map[string]any{"ok": true}, nil
		}
	case "clipboard":
		switch method {
		case "read":
			return map[string]any{"text": f.clip}, nil
		case "write":
			f.clip, _ = params["text"].(string)
			return map[string]any{"ok": true}, nil
		}
	}
	return nil, errors.New("不支持的宿主能力: " + capName + "." + method)
}

// callRaw 调用处理器并返回 JSON 归一化后的结果(与 pluginx 真实调用路径一致)。
func callRaw(t *testing.T, h *Handler, host pluginx.NativeHost, method string, params map[string]any) map[string]any {
	t.Helper()
	res, err := h.Call(context.Background(), method, params, host)
	if err != nil {
		t.Fatalf("调用 %s 传输错误: %v", method, err)
	}
	if res == nil {
		t.Fatalf("调用 %s 返回 nil", method)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("结果无法序列化: %v", err)
	}
	var norm map[string]any
	if err := json.Unmarshal(raw, &norm); err != nil {
		t.Fatalf("结果无法反序列化: %v", err)
	}
	return norm
}

// mustState 断言成功并返回 state。
func mustState(t *testing.T, res map[string]any, method string) map[string]any {
	t.Helper()
	if ok, _ := res["ok"].(bool); !ok {
		t.Fatalf("%s 应成功, 实际失败: %v", method, res["error"])
	}
	st, _ := res["state"].(map[string]any)
	if st == nil {
		t.Fatalf("%s 缺少 state: %+v", method, res)
	}
	return st
}

// mustFail 断言业务失败。
func mustFail(t *testing.T, res map[string]any, method string) string {
	t.Helper()
	if ok, _ := res["ok"].(bool); ok {
		t.Fatalf("%s 应失败, 实际成功: %+v", method, res)
	}
	msg, _ := res["error"].(string)
	if msg == "" {
		t.Fatalf("%s 失败时缺少错误说明: %+v", method, res)
	}
	return msg
}

// runCrypto 调用 crypto.run 并返回 state。
func runCrypto(t *testing.T, h *Handler, host pluginx.NativeHost, action, algorithm string, params map[string]any, input, inFmt, outFmt string) map[string]any {
	t.Helper()
	p := map[string]any{
		"action":       action,
		"algorithm":    algorithm,
		"params":       params,
		"input":        input,
		"inputFormat":  inFmt,
		"outputFormat": outFmt,
	}
	res := callRaw(t, h, host, "crypto.run", p)
	return mustState(t, res, "crypto.run/"+action)
}

func TestHashesAndCatalog(t *testing.T) {
	h := NewHandler()
	host := newFakeHost()

	cat := mustState(t, callRaw(t, h, host, "meta.catalog", nil), "meta.catalog")
	algs, _ := cat["algorithms"].([]any)
	if len(algs) < 15 {
		t.Fatalf("算法目录数量异常: %d", len(algs))
	}

	st := runCrypto(t, h, host, "hash", "sm3", nil, "abc", "utf8", "hex")
	if st["output"] != "66c7f0f462eeedd9d1f2d46bdc10e4e24167c4875cf2f7a2297da02b8f4ba8e0" {
		t.Fatalf("SM3(abc) 不匹配: %v", st["output"])
	}
	st = runCrypto(t, h, host, "hash", "sha256", nil, "abc", "utf8", "hex")
	if st["output"] != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("SHA256(abc) 不匹配: %v", st["output"])
	}
	st = runCrypto(t, h, host, "hash", "md5", nil, "abc", "utf8", "base64")
	wantMD5 := base64.StdEncoding.EncodeToString(mustHex(t, "900150983cd24fb0d6963f7d28e17f72"))
	if st["output"] != wantMD5 {
		t.Fatalf("MD5(abc) base64 不匹配: %v", st["output"])
	}

	// HMAC-SHA256 RFC 4231 Test Case 1
	key := strings.Repeat("0b", 20)
	st = runCrypto(t, h, host, "hash", "hmac", map[string]any{"key": key, "keyFormat": "hex", "hashAlg": "SHA256"}, "Hi There", "utf8", "hex")
	if st["output"] != "b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7" {
		t.Fatalf("HMAC-SHA256 向量不匹配: %v", st["output"])
	}

	// PBKDF2-HMAC-SHA256 已知向量
	st = runCrypto(t, h, host, "deriveKey", "pbkdf2", map[string]any{
		"salt": "salt", "iterations": 1, "keyLen": 32, "hashAlg": "SHA256",
	}, "password", "utf8", "hex")
	if st["output"] != "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b" {
		t.Fatalf("PBKDF2 向量不匹配: %v", st["output"])
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("非法 hex: %v", err)
	}
	return b
}

func TestExtendedPaddingHashAndBase64URL(t *testing.T) {
	h := NewHandler()
	host := newFakeHost()

	// SHA-224 标准向量
	st := runCrypto(t, h, host, "hash", "sha224", nil, "abc", "utf8", "hex")
	if st["output"] != "23097d223405d8228642a477bda255b32aadbce4bda0b3f7e36c9da7" {
		t.Fatalf("SHA224(abc) 不匹配: %v", st["output"])
	}
	// HMAC-SHA224 应可用
	hm := runCrypto(t, h, host, "hash", "hmac", map[string]any{
		"key": "0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b", "keyFormat": "hex", "hashAlg": "SHA224",
	}, "Hi There", "utf8", "hex")
	if out, _ := hm["output"].(string); len(out) != 56 {
		t.Fatalf("HMAC-SHA224 输出长度应为 28 字节(56 hex), 实际 %q", out)
	}

	// 填充模式实现校验
	isoPad, err := iso7816Pad([]byte("abc"), 8)
	if err != nil || len(isoPad) != 8 || string(isoPad) != "abc\x80\x00\x00\x00\x00" {
		t.Fatalf("ISO7816 填充异常: %x err=%v", isoPad, err)
	}
	if out, err := iso7816Unpad(isoPad, 8); err != nil || string(out) != "abc" {
		t.Fatalf("ISO7816 去填充异常: %q err=%v", out, err)
	}
	if _, err := iso7816Unpad([]byte{1, 2, 3, 4, 5, 6, 7, 8}, 8); err == nil {
		t.Fatal("无 0x80 标记的 ISO7816 填充应报错")
	}
	iso10126, err := iso10126Pad([]byte("abc"), 8)
	if err != nil || len(iso10126) != 8 || iso10126[7] != 5 {
		t.Fatalf("ISO10126 填充异常: %x err=%v", iso10126, err)
	}
	if out, err := iso10126Unpad(iso10126, 8); err != nil || string(out) != "abc" {
		t.Fatalf("ISO10126 去填充异常: %q err=%v", out, err)
	}
	if _, err := iso10126Unpad([]byte{1, 2, 3, 4, 5, 6, 7, 0}, 8); err == nil {
		t.Fatal("填充长度非法时应报错")
	}
	for in, want := range map[string]string{
		"pkcs7": "PKCS7", "pkcs5": "PKCS5", "zero": "Zero", "zeropadding": "Zero",
		"iso10126": "ISO10126", "iso7816": "ISO7816", "iso7816-4": "ISO7816", "none": "None",
	} {
		if got := normalizePadding(in); got != want {
			t.Fatalf("normalizePadding(%q)=%q, 期望 %q", in, got, want)
		}
	}

	// 各填充模式加解密往返(SM4 CBC/ECB 与 3DES CBC); None 需输入长度为分组整数倍
	key16 := strings.Repeat("11", 16)
	iv16 := strings.Repeat("01", 16)
	iv8 := strings.Repeat("02", 8)
	key24 := strings.Repeat("22", 24)
	plain := "padding test 12345"      // 18 字节, 非分组整数倍
	plainAligned := "padding aligned!" // 16 字节
	for _, pad := range []string{"PKCS7", "PKCS5", "ISO10126", "ISO7816"} {
		for _, mode := range []string{"CBC", "ECB"} {
			p := map[string]any{"key": key16, "keyFormat": "hex", "mode": mode, "padding": pad}
			if mode == "CBC" {
				p["iv"], p["ivFormat"] = iv16, "hex"
			}
			enc := runCrypto(t, h, host, "encrypt", "sm4", p, plain, "utf8", "hex")
			dec := runCrypto(t, h, host, "decrypt", "sm4", p, enc["output"].(string), "hex", "utf8")
			if dec["output"] != plain {
				t.Fatalf("SM4 %s/%s 加解密不匹配: %q", mode, pad, dec["output"])
			}
		}
	}
	for _, pad := range []string{"PKCS7", "PKCS5", "ISO10126", "ISO7816", "Zero", "None"} {
		text := plain
		if pad == "None" {
			text = plainAligned
		}
		p := map[string]any{"key": key24, "keyFormat": "hex", "mode": "CBC", "padding": pad, "iv": iv8, "ivFormat": "hex"}
		enc := runCrypto(t, h, host, "encrypt", "3des", p, text, "utf8", "base64url")
		dec := runCrypto(t, h, host, "decrypt", "3des", p, enc["output"].(string), "base64url", "utf8")
		if dec["output"] != text {
			t.Fatalf("3DES CBC/%s(base64url) 加解密不匹配: %q", pad, dec["output"])
		}
	}
	// None 填充对非对齐输入应报错
	bad := callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "encrypt", "algorithm": "sm4",
		"params": map[string]any{"key": key16, "keyFormat": "hex", "mode": "CBC", "padding": "None", "iv": iv16, "ivFormat": "hex"},
		"input":  "abc", "inputFormat": "utf8", "outputFormat": "hex",
	})
	if !strings.Contains(mustFail(t, bad, "None 填充未对齐"), "整数倍") {
		t.Fatal("None 填充未对齐的提示应包含整数倍")
	}

	// Base64 URL-safe: 编解码往返与加密输出互认
	raw := []byte{0xfb, 0xff, 0xfe, 0xfd, 0x3e, 0x3f}
	wantURL := base64.URLEncoding.EncodeToString(raw)
	encRes := runCrypto(t, h, host, "encode", "codec", nil, string(raw), "utf8", "base64url")
	if encRes["output"] != wantURL {
		t.Fatalf("base64url 编码不匹配: %q, 期望 %q", encRes["output"], wantURL)
	}
	decRes := runCrypto(t, h, host, "decode", "codec", nil, wantURL, "base64url", "base64")
	if decRes["output"] != base64.StdEncoding.EncodeToString(raw) {
		t.Fatalf("base64url 解码结果不匹配: %v", decRes["output"])
	}
	// 缺少末尾填充的 URL-safe Base64 也应可解析
	trimmedURL := strings.TrimRight(wantURL, "=")
	decRes = runCrypto(t, h, host, "decode", "codec", nil, trimmedURL, "base64url", "base64")
	if decRes["output"] != base64.StdEncoding.EncodeToString(raw) {
		t.Fatalf("无填充 base64url 解码结果不匹配: %v", decRes["output"])
	}
}

// TestSM4CBCZeroPaddingVector 固定 SM4-CBC/ZeroPadding 测试向量:
// 同一串文本按 UTF-8(32 字节)与按 Hex(16 字节)输入结果不同, 用于避免输入格式语义混淆。
func TestSM4CBCZeroPaddingVector(t *testing.T) {
	h := NewHandler()
	host := newFakeHost()
	params := map[string]any{
		"key":       "4A65463855397748464F4D6673303033",
		"keyFormat": "hex",
		"iv":        "2092603DC7C046DCA20B61E086161C68",
		"ivFormat":  "hex",
		"mode":      "CBC",
		"padding":   "ZeroPadding",
	}
	const (
		text        = "1864b7c93fb74ebf714831e1b86491df"
		wantUTF8Hex = "bd00b72c87fd1c02a391706d27e741e1b150f0e5986f96cf36b6275d8bb0eb5e"
		wantHexHex  = "82bf4f28f13cf67da13152f421df1adf"
	)
	// 明文按 UTF-8 文本处理: 32 字节(正好是分组整数倍, ZeroPadding 不再补块)。
	encText := runCrypto(t, h, host, "encrypt", "sm4", params, text, "utf8", "hex")
	if encText["output"] != wantUTF8Hex {
		t.Fatalf("SM4-CBC ZeroPadding(UTF-8 文本输入) 结果不匹配: got %v want %s", encText["output"], wantUTF8Hex)
	}
	decText := runCrypto(t, h, host, "decrypt", "sm4", params, wantUTF8Hex, "hex", "utf8")
	if decText["output"] != text {
		t.Fatalf("SM4-CBC ZeroPadding(UTF-8 文本输入) 解密不匹配: got %v", decText["output"])
	}
	// 明文按 Hex 处理: 解码为 16 字节(1 个分组)。
	encHex := runCrypto(t, h, host, "encrypt", "sm4", params, text, "hex", "hex")
	if encHex["output"] != wantHexHex {
		t.Fatalf("SM4-CBC ZeroPadding(Hex 输入) 结果不匹配: got %v want %s", encHex["output"], wantHexHex)
	}
	decHex := runCrypto(t, h, host, "decrypt", "sm4", params, wantHexHex, "hex", "hex")
	if decHex["output"] != text {
		t.Fatalf("SM4-CBC ZeroPadding(Hex 输入) 解密不匹配: got %v", decHex["output"])
	}
}

// TestDetectInputFormat 验证解密/解码输入格式的自动探测规则(Hex → Base64/URL-safe → 文本)。
func TestDetectInputFormat(t *testing.T) {
	raw := []byte{0x14, 0xfb, 0xff, 0xfe, 0xfd, 0x3e, 0x3f, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09}
	b64 := base64.StdEncoding.EncodeToString(raw)
	b64url := base64.URLEncoding.EncodeToString(raw)
	cases := []struct {
		name, input, want string
	}{
		{"空白", "   ", "utf8"},
		{"小写 hex", "1864b7c93fb74ebf714831e1b86491df", "hex"},
		{"冒号分隔 hex", "DE:AD:BE:EF", "hex"},
		{"0x 前缀 hex", "0xDEADBEEF", "hex"},
		{"标准 base64", b64, "base64"},
		{"URL-safe base64", b64url, "base64url"},
		{"普通文本", "你好 TermLink 加解密 hello", "utf8"},
		{"短英文文本不误判", "test", "utf8"},
	}
	for _, c := range cases {
		if got := detectInputFormat(c.input); got != c.want {
			t.Fatalf("%s: detectInputFormat(%q) = %q, 期望 %q", c.name, c.input, got, c.want)
		}
	}
}

// TestAutoDetectDecryptInput 验证解密/解码在 auto 输入格式下自动识别 Hex/Base64 并回显识别结果。
func TestAutoDetectDecryptInput(t *testing.T) {
	h := NewHandler()
	host := newFakeHost()
	params := map[string]any{
		"key":       "4A65463855397748464F4D6673303033",
		"keyFormat": "hex",
		"iv":        "2092603DC7C046DCA20B61E086161C68",
		"ivFormat":  "hex",
		"mode":      "CBC",
		"padding":   "ZeroPadding",
	}
	const (
		plainText = "1864b7c93fb74ebf714831e1b86491df"
		cipherHex = "bd00b72c87fd1c02a391706d27e741e1b150f0e5986f96cf36b6275d8bb0eb5e"
	)
	cipherRaw, err := hex.DecodeString(cipherHex)
	if err != nil {
		t.Fatalf("测试向量密文解析失败: %v", err)
	}
	cipherB64 := base64.StdEncoding.EncodeToString(cipherRaw)
	// Hex 输入自动识别
	st := runCrypto(t, h, host, "decrypt", "sm4", params, cipherHex, "auto", "utf8")
	if st["output"] != plainText || st["inputFormatUsed"] != "hex" {
		t.Fatalf("Hex 输入自动识别解密异常: output=%v used=%v", st["output"], st["inputFormatUsed"])
	}
	// Base64 输入自动识别
	st = runCrypto(t, h, host, "decrypt", "sm4", params, cipherB64, "auto", "utf8")
	if st["output"] != plainText || st["inputFormatUsed"] != "base64" {
		t.Fatalf("Base64 输入自动识别解密异常: output=%v used=%v", st["output"], st["inputFormatUsed"])
	}
	// 手动指定格式时严格按所选格式, 不附加自动识别标记
	st = runCrypto(t, h, host, "decrypt", "sm4", params, cipherHex, "hex", "utf8")
	if st["output"] != plainText {
		t.Fatalf("手动指定 Hex 解密异常: output=%v", st["output"])
	}
	if _, ok := st["inputFormatUsed"]; ok {
		t.Fatalf("手动指定格式不应返回 inputFormatUsed: %v", st["inputFormatUsed"])
	}
	// 解码动作同样支持自动识别
	st = runCrypto(t, h, host, "decode", "codec", nil, hex.EncodeToString([]byte("hello")), "auto", "utf8")
	if st["output"] != "hello" || st["inputFormatUsed"] != "hex" {
		t.Fatalf("codec 自动识别解码异常: output=%v used=%v", st["output"], st["inputFormatUsed"])
	}
}

// TestOutputDefaultsByAction 验证未指定输入/输出格式时的默认行为:
// 加密默认输出 Hex, 解密/解码自动识别输入并默认输出 UTF-8 文本, 并返回实际采用的输出格式。
func TestOutputDefaultsByAction(t *testing.T) {
	h := NewHandler()
	host := newFakeHost()
	params := map[string]any{
		"key":       "4A65463855397748464F4D6673303033",
		"keyFormat": "hex",
		"iv":        "2092603DC7C046DCA20B61E086161C68",
		"ivFormat":  "hex",
		"mode":      "CBC",
		"padding":   "ZeroPadding",
	}
	const (
		plainText = "1864b7c93fb74ebf714831e1b86491df"
		cipherHex = "bd00b72c87fd1c02a391706d27e741e1b150f0e5986f96cf36b6275d8bb0eb5e"
	)
	// 加密: 输入按 UTF-8 文本, 未指定 outputFormat 默认输出 Hex。
	enc := mustState(t, callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "encrypt", "algorithm": "sm4", "params": params, "input": plainText,
	}), "crypto.run/encrypt")
	if enc["output"] != cipherHex || enc["outputFormat"] != "hex" {
		t.Fatalf("默认加密输出异常: output=%v fmt=%v", enc["output"], enc["outputFormat"])
	}
	// 解密: 未指定 inputFormat/outputFormat, 自动识别 Hex 输入并输出 UTF-8 文本。
	dec := mustState(t, callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "decrypt", "algorithm": "sm4", "params": params, "input": cipherHex,
	}), "crypto.run/decrypt")
	if dec["output"] != plainText || dec["inputFormatUsed"] != "hex" || dec["outputFormat"] != "utf8" {
		t.Fatalf("默认解密输出异常: output=%v used=%v fmt=%v", dec["output"], dec["inputFormatUsed"], dec["outputFormat"])
	}
	// 解码: 未指定格式时自动识别 Hex 输入并输出文本。
	decCodec := mustState(t, callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "decode", "algorithm": "codec", "input": hex.EncodeToString([]byte("hello")),
	}), "crypto.run/decode")
	if decCodec["output"] != "hello" || decCodec["inputFormatUsed"] != "hex" || decCodec["outputFormat"] != "utf8" {
		t.Fatalf("默认解码输出异常: output=%v used=%v fmt=%v", decCodec["output"], decCodec["inputFormatUsed"], decCodec["outputFormat"])
	}
	// 结果转换: 把文本结果按目标格式重新编码(模拟面板结果区的格式转换)。
	conv := mustState(t, callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "encode", "algorithm": "codec", "input": "hello", "inputFormat": "utf8", "outputFormat": "base64",
	}), "crypto.run/encode")
	if conv["output"] != base64.StdEncoding.EncodeToString([]byte("hello")) || conv["outputFormat"] != "base64" {
		t.Fatalf("文本转 Base64 异常: output=%v fmt=%v", conv["output"], conv["outputFormat"])
	}
	// 二进制结果转 UTF-8 文本应报错, 便于调用方改用 Hex/Base64。
	res := callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "encode", "algorithm": "codec", "input": "14fbfffe", "inputFormat": "hex", "outputFormat": "utf8",
	})
	if msg := mustFail(t, res, "crypto.run/encode"); !strings.Contains(msg, "不是合法 UTF-8 文本") {
		t.Fatalf("二进制转文本的错误提示不符合预期: %s", msg)
	}
}

func TestSymmetricRoundTrips(t *testing.T) {
	h := NewHandler()
	host := newFakeHost()

	type tc struct {
		name   string
		alg    string
		params map[string]any
	}
	iv16 := strings.Repeat("01", 16)
	iv8 := strings.Repeat("02", 8)
	key16 := strings.Repeat("11", 16)
	key24 := strings.Repeat("22", 24)
	key8 := strings.Repeat("33", 8)
	cases := []tc{
		{"sm4-cbc", "sm4", map[string]any{"key": key16, "keyFormat": "hex", "mode": "CBC", "padding": "PKCS7", "iv": iv16, "ivFormat": "hex"}},
		{"sm4-ecb", "sm4", map[string]any{"key": key16, "keyFormat": "hex", "mode": "ECB", "padding": "PKCS7"}},
		{"sm4-ctr", "sm4", map[string]any{"key": key16, "keyFormat": "hex", "mode": "CTR", "iv": iv16, "ivFormat": "hex"}},
		{"sm4-gcm", "sm4", map[string]any{"key": key16, "keyFormat": "hex", "mode": "GCM", "iv": strings.Repeat("03", 12), "ivFormat": "hex", "aad": "aad-data"}},
		{"aes-cbc", "aes", map[string]any{"key": strings.Repeat("44", 32), "keyFormat": "hex", "mode": "CBC", "padding": "Zero", "iv": iv16, "ivFormat": "hex"}},
		{"aes-gcm", "aes", map[string]any{"key": key16, "keyFormat": "hex", "mode": "GCM", "iv": strings.Repeat("04", 12), "ivFormat": "hex"}},
		{"des-cbc", "des", map[string]any{"key": key8, "keyFormat": "hex", "mode": "CBC", "padding": "PKCS7", "iv": iv8, "ivFormat": "hex"}},
		{"3des-cbc", "3des", map[string]any{"key": key24, "keyFormat": "hex", "mode": "CBC", "padding": "PKCS7", "iv": iv8, "ivFormat": "hex"}},
		{"rc4", "rc4", map[string]any{"key": key16, "keyFormat": "hex"}},
		{"chacha20", "chacha20", map[string]any{"key": strings.Repeat("55", 32), "keyFormat": "hex", "iv": strings.Repeat("06", 12), "ivFormat": "hex"}},
	}
	plain := "你好 TermLink 加解密 hello 123"
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			enc := runCrypto(t, h, host, "encrypt", c.alg, c.params, plain, "utf8", "base64")
			cipherB64, _ := enc["output"].(string)
			if cipherB64 == "" {
				t.Fatal("加密输出为空")
			}
			decParams := map[string]any{}
			for k, v := range c.params {
				decParams[k] = v
			}
			dec := runCrypto(t, h, host, "decrypt", c.alg, decParams, cipherB64, "base64", "utf8")
			if dec["output"] != plain {
				t.Fatalf("加解密结果不匹配: %q", dec["output"])
			}
		})
	}

	// 错误路径: 错误密钥长度 / 错误 IV / GCM 被篡改
	bad := callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "encrypt", "algorithm": "sm4",
		"params": map[string]any{"key": "11", "keyFormat": "hex", "mode": "CBC", "iv": iv16},
		"input":  "abc", "outputFormat": "hex",
	})
	mustFail(t, bad, "sm4 错误密钥")
	bad = callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "encrypt", "algorithm": "aes",
		"params": map[string]any{"key": key16, "mode": "CBC"}, "input": "abc", "outputFormat": "hex",
	})
	if !strings.Contains(mustFail(t, bad, "aes 缺 IV"), "IV") {
		t.Fatal("缺少 IV 的提示应包含 IV")
	}
}

func TestAsymmetricOperations(t *testing.T) {
	h := NewHandler()
	host := newFakeHost()

	// ---- SM2 ----
	kp := runCrypto(t, h, host, "generateKey", "sm2", map[string]any{"keyFormat": "hex"}, "", "utf8", "hex")
	pub, _ := kp["publicKey"].(string)
	priv, _ := kp["privateKey"].(string)
	if len(pub) != 130 || !strings.HasPrefix(pub, "04") || len(priv) != 64 {
		t.Fatalf("SM2 密钥对格式异常: pubLen=%d privLen=%d", len(pub), len(priv))
	}
	for _, mode := range []string{"C1C3C2", "C1C2C3"} {
		p := map[string]any{"publicKey": pub, "privateKey": priv, "keyFormat": "hex", "cipherMode": mode}
		enc := runCrypto(t, h, host, "encrypt", "sm2", p, "SM2 测试消息 "+mode, "utf8", "hex")
		dec := runCrypto(t, h, host, "decrypt", "sm2", p, enc["output"].(string), "hex", "utf8")
		if dec["output"] != "SM2 测试消息 "+mode {
			t.Fatalf("SM2 %s 解密不匹配: %v", mode, dec["output"])
		}
	}
	sign := runCrypto(t, h, host, "sign", "sm2", map[string]any{"privateKey": priv, "keyFormat": "hex", "userId": "1234567812345678"}, "待签名消息", "utf8", "hex")
	sig, _ := sign["output"].(string)
	ver := callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "verify", "algorithm": "sm2",
		"params": map[string]any{"publicKey": pub, "keyFormat": "hex", "userId": "1234567812345678"},
		"input":  "待签名消息", "inputFormat": "utf8", "signature": sig, "signatureFormat": "hex",
	})
	vs := mustState(t, ver, "sm2 verify")
	if vs["valid"] != true {
		t.Fatalf("SM2 验签应通过: %v", vs)
	}
	verBad := callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "verify", "algorithm": "sm2",
		"params": map[string]any{"publicKey": pub, "keyFormat": "hex"},
		"input":  "被篡改消息", "inputFormat": "utf8", "signature": sig, "signatureFormat": "hex",
	})
	if mustState(t, verBad, "sm2 verify bad")["valid"] != false {
		t.Fatal("SM2 错误消息验签应失败")
	}

	// ---- RSA ----
	rkp := runCrypto(t, h, host, "generateKey", "rsa", map[string]any{"keyBits": 1024}, "", "utf8", "hex")
	rpub, _ := rkp["publicKey"].(string)
	rpriv, _ := rkp["privateKey"].(string)
	if !strings.Contains(rpub, "BEGIN PUBLIC KEY") || !strings.Contains(rpriv, "BEGIN PRIVATE KEY") {
		t.Fatalf("RSA 密钥 PEM 异常")
	}
	for _, pad := range []string{"PKCS1v15", "OAEP"} {
		p := map[string]any{"publicKey": rpub, "privateKey": rpriv, "rsaPadding": pad, "oaepHash": "SHA256"}
		enc := runCrypto(t, h, host, "encrypt", "rsa", p, "RSA 消息 "+pad, "utf8", "base64")
		dec := runCrypto(t, h, host, "decrypt", "rsa", p, enc["output"].(string), "base64", "utf8")
		if dec["output"] != "RSA 消息 "+pad {
			t.Fatalf("RSA %s 解密不匹配: %v", pad, dec["output"])
		}
	}
	for _, pad := range []string{"PSS", "PKCS1v15"} {
		sign := runCrypto(t, h, host, "sign", "rsa", map[string]any{"privateKey": rpriv, "sigPadding": pad, "sigHash": "SHA256"}, "RSA 签名消息", "utf8", "base64")
		ver := callRaw(t, h, host, "crypto.run", map[string]any{
			"action": "verify", "algorithm": "rsa",
			"params": map[string]any{"publicKey": rpub, "sigPadding": pad, "sigHash": "SHA256"},
			"input":  "RSA 签名消息", "inputFormat": "utf8", "signature": sign["output"], "signatureFormat": "base64",
		})
		if mustState(t, ver, "rsa verify")["valid"] != true {
			t.Fatalf("RSA %s 验签应通过", pad)
		}
	}

	// ---- ECDSA ----
	ekp := runCrypto(t, h, host, "generateKey", "ecdsa", map[string]any{"curve": "P384"}, "", "utf8", "hex")
	epub, _ := ekp["publicKey"].(string)
	epriv, _ := ekp["privateKey"].(string)
	esign := runCrypto(t, h, host, "sign", "ecdsa", map[string]any{"privateKey": epriv, "curve": "P384", "sigHash": "SHA384"}, "ECDSA 消息", "utf8", "hex")
	ever := callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "verify", "algorithm": "ecdsa",
		"params": map[string]any{"publicKey": epub, "curve": "P384", "sigHash": "SHA384"},
		"input":  "ECDSA 消息", "inputFormat": "utf8", "signature": esign["output"], "signatureFormat": "hex",
	})
	if mustState(t, ever, "ecdsa verify")["valid"] != true {
		t.Fatal("ECDSA 验签应通过")
	}

	// ---- ECDH ----
	akp := runCrypto(t, h, host, "generateKey", "ecdh", map[string]any{"curve": "P256"}, "", "utf8", "hex")
	bkp := runCrypto(t, h, host, "generateKey", "ecdh", map[string]any{"curve": "P256"}, "", "utf8", "hex")
	s1 := runCrypto(t, h, host, "deriveKey", "ecdh", map[string]any{
		"privateKey": akp["privateKey"], "peerPublicKey": bkp["publicKey"], "curve": "P256",
	}, "", "utf8", "hex")
	s2 := runCrypto(t, h, host, "deriveKey", "ecdh", map[string]any{
		"privateKey": bkp["privateKey"], "peerPublicKey": akp["publicKey"], "curve": "P256",
	}, "", "utf8", "hex")
	if s1["output"] == "" || s1["output"] != s2["output"] {
		t.Fatalf("ECDH 两端共享密钥应一致: %v vs %v", s1["output"], s2["output"])
	}

	// 错误路径: SM2 错误私钥解密
	bad := callRaw(t, h, host, "crypto.run", map[string]any{
		"action": "decrypt", "algorithm": "sm2",
		"params": map[string]any{"privateKey": strings.Repeat("11", 32), "keyFormat": "hex"},
		"input":  strings.Repeat("ab", 100), "inputFormat": "hex", "outputFormat": "utf8",
	})
	mustFail(t, bad, "sm2 错误解密")
}

func TestCodecRandomAndKeyGen(t *testing.T) {
	h := NewHandler()
	host := newFakeHost()

	// Hex → UTF-8
	st := runCrypto(t, h, host, "decode", "codec", nil, hex.EncodeToString([]byte("你好")), "hex", "utf8")
	if st["output"] != "你好" {
		t.Fatalf("Hex 转 UTF-8 失败: %v", st["output"])
	}
	st = runCrypto(t, h, host, "encode", "codec", nil, "abc", "utf8", "base64")
	if st["output"] != "YWJj" {
		t.Fatalf("UTF-8 转 Base64 失败: %v", st["output"])
	}
	rnd := mustState(t, callRaw(t, h, host, "crypto.random", map[string]any{"bytes": 16, "format": "hex"}), "crypto.random")
	if len(rnd["value"].(string)) != 32 {
		t.Fatalf("随机 Hex 长度异常: %v", rnd["value"])
	}
	key := runCrypto(t, h, host, "generateKey", "aes", nil, "", "utf8", "hex")
	if len(key["key"].(string)) != 32 {
		t.Fatalf("AES 随机密钥长度异常: %v", key["key"])
	}
	sm4key := runCrypto(t, h, host, "generateKey", "sm4", nil, "", "utf8", "base64")
	raw, _ := base64.StdEncoding.DecodeString(sm4key["key"].(string))
	if len(raw) != 16 {
		t.Fatalf("SM4 Base64 密钥长度异常: %d", len(raw))
	}
}

func TestConfigTreeCRUDAndShareImport(t *testing.T) {
	h := NewHandler()
	host := newFakeHost()
	// 预置旧版扁平数组配置, 验证读取时自动迁移。
	host.storage[configStorageKey] = []any{
		map[string]any{
			"id": "cfg_old1", "name": "旧SM4配置", "algorithm": "sm4",
			"params":    map[string]any{"sm4Key": strings.Repeat("ab", 16), "sm4Iv": strings.Repeat("cd", 16), "sm4Mode": "CBC"},
			"createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-01T00:00:00Z",
		},
	}

	list := mustState(t, callRaw(t, h, host, "configs.list", nil), "configs.list")
	cfgs := toMaps(t, list["configs"])
	if len(cfgs) != 1 || cfgs[0]["id"] != "cfg_old1" {
		t.Fatalf("旧配置迁移失败: %+v", list["configs"])
	}
	migratedParams, _ := cfgs[0]["params"].(map[string]any)
	if migratedParams["key"] != strings.Repeat("ab", 16) || migratedParams["iv"] != strings.Repeat("cd", 16) || migratedParams["mode"] != "CBC" {
		t.Fatalf("旧参数键未映射为新键: %+v", migratedParams)
	}
	if _, isMap := host.storage[configStorageKey].(map[string]any); !isMap {
		t.Fatalf("迁移后应回写新结构: %T", host.storage[configStorageKey])
	}

	// 新建文件夹(含子文件夹)
	fres := mustState(t, callRaw(t, h, host, "folders.create", map[string]any{"name": "分组A"}), "folders.create")
	folder := fres["folder"].(map[string]any)
	folderID := folder["id"].(string)
	fres2 := mustState(t, callRaw(t, h, host, "folders.create", map[string]any{"name": "子分组", "parentId": folderID}), "folders.create child")
	childID := fres2["folder"].(map[string]any)["id"].(string)
	mustFail(t, callRaw(t, h, host, "folders.create", map[string]any{"name": "分组A"}), "folders.create dup")

	// 新建配置到文件夹
	sres := mustState(t, callRaw(t, h, host, "configs.save", map[string]any{
		"config": map[string]any{
			"name": "AES配置", "algorithm": "aes", "folderId": childID,
			"params": map[string]any{"key": strings.Repeat("11", 16), "mode": "GCM", "iv": strings.Repeat("22", 12), "keyFormat": "hex", "ivFormat": "hex"},
		},
	}), "configs.save")
	cfg := sres["config"].(map[string]any)
	cfgID := cfg["id"].(string)
	if cfgID == "" || cfg["folderId"] != childID {
		t.Fatalf("配置保存结果异常: %+v", cfg)
	}
	mustFail(t, callRaw(t, h, host, "configs.save", map[string]any{
		"config": map[string]any{"name": "AES配置", "algorithm": "aes", "folderId": childID, "params": map[string]any{}},
	}), "configs.save dup")

	// 更新已有配置
	upd := mustState(t, callRaw(t, h, host, "configs.save", map[string]any{
		"config": map[string]any{
			"id": cfgID, "name": "AES配置改名", "algorithm": "aes", "folderId": childID,
			"params": map[string]any{"key": strings.Repeat("11", 16), "mode": "CBC", "iv": strings.Repeat("22", 16)},
		},
	}), "configs.save update")
	if upd["config"].(map[string]any)["name"] != "AES配置改名" {
		t.Fatalf("更新配置失败: %+v", upd["config"])
	}

	// 重命名文件夹 / 移动配置 / 重命名配置
	mustState(t, callRaw(t, h, host, "folders.rename", map[string]any{"id": childID, "name": "子分组2"}), "folders.rename")
	moved := mustState(t, callRaw(t, h, host, "configs.move", map[string]any{"id": cfgID, "folderId": folderID}), "configs.move")
	if moved["config"].(map[string]any)["folderId"] != folderID {
		t.Fatal("移动配置失败")
	}
	renamed := mustState(t, callRaw(t, h, host, "configs.rename", map[string]any{"id": cfgID, "name": "AES最终"}), "configs.rename")
	if renamed["config"].(map[string]any)["name"] != "AES最终" {
		t.Fatal("重命名配置失败")
	}

	// 分享配置 → 导入分享码(重名自动改名)
	share := callRaw(t, h, host, "configs.share", map[string]any{"id": cfgID})
	code, _ := share["clipboard"].(string)
	if !strings.HasPrefix(code, "TLCRYPTO1:") {
		t.Fatalf("分享码格式异常: %q", code)
	}
	imported := mustState(t, callRaw(t, h, host, "configs.importShare", map[string]any{"text": code}), "configs.importShare")
	all := toMaps(t, imported["configs"])
	if len(all) != 3 {
		t.Fatalf("导入分享码后应有 3 个配置(含迁移的旧配置): %d", len(all))
	}
	foundRenamed := false
	for _, c := range all {
		if name, _ := c["name"].(string); strings.HasPrefix(name, "AES最终 (") {
			foundRenamed = true
		}
	}
	if !foundRenamed {
		t.Fatalf("重名导入应自动改名: %+v", all)
	}

	// 导出 → 导入旧版 v1 文件
	exp := callRaw(t, h, host, "configs.export", map[string]any{"id": cfgID})
	file, _ := exp["file"].(map[string]any)
	if file == nil || !strings.HasSuffix(file["name"].(string), ".json") {
		t.Fatalf("导出文件异常: %+v", exp["file"])
	}
	var exported map[string]any
	if err := json.Unmarshal([]byte(file["content"].(string)), &exported); err != nil || exported["type"] != "termlink.crypto.config" {
		t.Fatalf("导出内容异常: %v", err)
	}
	legacyV1 := `{"type":"termlink.crypto.config","version":1,"config":{"name":"导入旧版S M2","algorithm":"sm2","params":{"sm2PublicKey":"04aa","sm2PrivateKey":"bb","sm2CipherMode":"C1C2C3"}}}`
	imp := mustState(t, callRaw(t, h, host, "configs.import", map[string]any{
		"file": map[string]any{"name": "old.json", "content": legacyV1},
	}), "configs.import")
	all = toMaps(t, imp["configs"])
	if len(all) != 4 {
		t.Fatalf("导入后应有 4 个配置, 实际 %d", len(all))
	}
	var sm2Cfg map[string]any
	for _, c := range all {
		if c["algorithm"] == "sm2" {
			sm2Cfg = c
		}
	}
	if sm2Cfg == nil {
		t.Fatal("未找到导入的 SM2 配置")
	}
	sp := sm2Cfg["params"].(map[string]any)
	if sp["publicKey"] != "04aa" || sp["privateKey"] != "bb" || sp["cipherMode"] != "C1C2C3" {
		t.Fatalf("旧版 SM2 参数映射异常: %+v", sp)
	}

	// 删除文件夹: 子文件夹与配置上移到父级, 不丢数据
	del := mustState(t, callRaw(t, h, host, "folders.delete", map[string]any{"id": childID}), "folders.delete")
	_ = del
	mustState(t, callRaw(t, h, host, "folders.delete", map[string]any{"id": folderID}), "folders.delete parent")
	list2 := mustState(t, callRaw(t, h, host, "configs.list", nil), "configs.list after del")
	for _, c := range toMaps(t, list2["configs"]) {
		fid, _ := c["folderId"].(string)
		if c["id"] == cfgID && fid != "" {
			t.Fatalf("删除文件夹后配置应回到根目录: %+v", c)
		}
	}

	// 删除配置
	delRes := mustState(t, callRaw(t, h, host, "configs.delete", map[string]any{"id": cfgID}), "configs.delete")
	if len(toMaps(t, delRes["configs"])) != 3 {
		t.Fatalf("删除配置后应剩 3 项: %d", len(toMaps(t, delRes["configs"])))
	}
}

// toMaps 将 JSON 解码后的数组转为 map 切片。
func toMaps(t *testing.T, v any) []map[string]any {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		if ms, ok := v.([]map[string]any); ok {
			return ms
		}
		t.Fatalf("期望数组, 实际 %T", v)
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func TestLegacyStateMethods(t *testing.T) {
	h := NewHandler()
	host := newFakeHost()

	res := mustState(t, callRaw(t, h, host, "sm4.generateKey", map[string]any{"state": map[string]any{"algorithm": "sm4"}}), "sm4.generateKey")
	key, _ := res["sm4Key"].(string)
	iv, _ := res["sm4Iv"].(string)
	if len(key) != 32 || len(iv) != 32 {
		t.Fatalf("旧版 SM4 生成密钥结果异常: key=%q iv=%q", key, iv)
	}
	st := map[string]any{"algorithm": "sm4", "sm4Key": key, "sm4Iv": iv, "sm4Mode": "CBC", "outputFormat": "hex", "input": "legacy 加解密"}
	enc := mustState(t, callRaw(t, h, host, "crypto.encrypt", map[string]any{"state": st}), "crypto.encrypt")
	st["input"] = enc["output"].(string)
	dec := mustState(t, callRaw(t, h, host, "crypto.decrypt", map[string]any{"state": st}), "crypto.decrypt")
	if dec["output"] != "legacy 加解密" {
		t.Fatalf("旧版加密/解密不匹配: %v", dec["output"])
	}
	hash := mustState(t, callRaw(t, h, host, "crypto.hash", map[string]any{
		"state": map[string]any{"algorithm": "sm3", "input": "abc", "outputFormat": "hex"},
	}), "crypto.hash")
	if hash["output"] != "66c7f0f462eeedd9d1f2d46bdc10e4e24167c4875cf2f7a2297da02b8f4ba8e0" {
		t.Fatalf("旧版 SM3 摘要不匹配: %v", hash["output"])
	}

	// 复制/粘贴参数
	copyRes := callRaw(t, h, host, "params.copy", map[string]any{"state": st})
	if copyRes["ok"] != true || copyRes["clipboard"] == nil {
		t.Fatalf("params.copy 失败: %+v", copyRes)
	}
	host.clip = copyRes["clipboard"].(string)
	pasted := mustState(t, callRaw(t, h, host, "params.paste", map[string]any{"state": map[string]any{"algorithm": "sm4"}}), "params.paste")
	if pasted["sm4Key"] != key {
		t.Fatalf("粘贴参数未恢复密钥: %+v", pasted)
	}

	// 旧版保存/导出/分享调用(state+prompt)
	save := mustState(t, callRaw(t, h, host, "configs.save", map[string]any{
		"state":  map[string]any{"algorithm": "sm4", "sm4Key": key, "sm4Iv": iv, "sm4Mode": "CBC"},
		"prompt": "旧版保存配置",
	}), "legacy configs.save")
	savedCfg := save["config"].(map[string]any)
	if savedCfg["name"] != "旧版保存配置" {
		t.Fatalf("旧版保存配置名称异常: %+v", savedCfg)
	}
}
