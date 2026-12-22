package nativecrypto

import (
	"encoding/json"
	"strings"

	"termlink/backend/pluginx"
)

// legacyCall 兼容旧版加解密插件方法(状态式调用), 供旧数据脚本/回归调用使用。
func (h *Handler) legacyCall(method string, params map[string]any, host pluginx.NativeHost) (map[string]any, error) {
	st := stateOf(params)
	algorithm := strings.ToLower(getString(st, "algorithm"))
	switch method {
	case "sm2.generateKeyPair":
		data, err := generateSM2KeyPair("hex")
		if err != nil {
			return fail(err.Error())
		}
		return okState("已生成 SM2 密钥对", map[string]any{
			"algorithm":    "sm2",
			"sm2PublicKey": data["publicKey"],
			"sm2PrivateKey": data["privateKey"],
		})
	case "sm4.generateKey":
		key, err := randomBytes(16)
		if err != nil {
			return nil, err
		}
		iv, err := randomBytes(16)
		if err != nil {
			return nil, err
		}
		return okState("已生成 SM4 随机密钥与 IV", map[string]any{
			"algorithm": "sm4",
			"sm4Key":    encodeOrBlank(key, "hex"),
			"sm4Iv":     encodeOrBlank(iv, "hex"),
		})
	case "crypto.encrypt", "crypto.decrypt", "crypto.hash":
		action := strings.TrimPrefix(method, "crypto.")
		if algorithm == "" {
			return fail("请先选择算法")
		}
		outFmt := normalizeFormat(getString(st, "outputFormat"), "hex")
		inputFmt := "utf8"
		resultFmt := outFmt
		if action == "decrypt" {
			inputFmt = outFmt
			// 旧版解密输出固定为 UTF-8 明文文本。
			resultFmt = "utf8"
		}
		runParams := map[string]any{
			"action":       action,
			"algorithm":    algorithm,
			"params":       legacyFlatStateParams(st, algorithm),
			"input":        getRawString(st, "input"),
			"inputFormat":  inputFmt,
			"outputFormat": resultFmt,
		}
		res, err := h.cryptoRun(runParams)
		if err != nil {
			return nil, err
		}
		if ok, _ := res["ok"].(bool); !ok {
			return res, nil
		}
		out := ""
		if s, ok := res["state"].(map[string]any); ok {
			out, _ = s["output"].(string)
		}
		msg, _ := res["message"].(string)
		return okState(msg, map[string]any{"output": out, "algorithm": algorithm})
	case "params.copy":
		snapshot := legacyFlatStateParams(st, algorithm)
		raw, err := json.Marshal(snapshot)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":        true,
			"message":   "参数已复制到剪贴板",
			"clipboard": string(raw),
		}, nil
	case "params.paste":
		res, err := host.Call("clipboard", "read", map[string]any{})
		if err != nil {
			return fail("读取剪贴板失败: " + err.Error())
		}
		text := ""
		if m, ok := res.(map[string]any); ok {
			text, _ = m["text"].(string)
		}
		var patch map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &patch); err != nil || len(patch) == 0 {
			return fail("剪贴板中没有可粘贴的加解密参数")
		}
		out := make(map[string]any, len(st)+len(patch))
		for k, v := range st {
			out[k] = v
		}
		for k, v := range patch {
			if _, ok := v.(string); ok {
				out[k] = v
			}
		}
		return okState("已粘贴参数", out)
	case "result.copy":
		text := getRawString(st, "output")
		if text == "" {
			return fail("没有可复制的结果")
		}
		return map[string]any{"ok": true, "message": "已复制结果", "clipboard": text}, nil
	case "result.upper":
		out := copyState(st)
		text := getRawString(st, "output")
		if text == "" {
			return fail("没有可转换的结果")
		}
		out["output"] = strings.ToUpper(text)
		return okState("已转为大写", out)
	case "io.clear":
		out := copyState(st)
		out["input"] = ""
		out["output"] = ""
		return okState("已清空输入输出", out)
	}
	return nil, nil
}

// copyState 浅拷贝旧版 state map。
func copyState(st map[string]any) map[string]any {
	out := make(map[string]any, len(st))
	for k, v := range st {
		out[k] = v
	}
	return out
}
