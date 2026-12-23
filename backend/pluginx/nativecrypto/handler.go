package nativecrypto

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"termlink/backend/pluginx"
)

// Handler 通用加解密插件原生处理器(实现 pluginx.NativeHandler)。
type Handler struct{}

// NewHandler 创建原生加解密处理器。
func NewHandler() *Handler {
	return &Handler{}
}

// fail 返回业务失败(ok=false + 中文错误), 不产生协议层错误。
func fail(msg string) (map[string]any, error) {
	return map[string]any{"ok": false, "error": msg, "message": msg}, nil
}

// okState 返回成功结果与状态字段。
func okState(message string, state map[string]any) (map[string]any, error) {
	return map[string]any{"ok": true, "message": message, "state": state}, nil
}

// failErr 将 error 转为业务失败; err 为 nil 时返回 ok。
func failErr(err error) (map[string]any, error) {
	if err == nil {
		return nil, nil
	}
	return fail(err.Error())
}

// Call 处理插件方法调用。
func (h *Handler) Call(_ context.Context, method string, params map[string]any, host pluginx.NativeHost) (map[string]any, error) {
	if params == nil {
		params = map[string]any{}
	}
	switch method {
	case "meta.catalog":
		return okState("", map[string]any{"algorithms": catalog()})
	case "crypto.run":
		return h.cryptoRun(params)
	case "crypto.random":
		return h.cryptoRandom(params)
	case "configs.list", "configs.tree":
		return h.configsList(host)
	case "configs.load":
		return h.configsLoad(host, params)
	case "configs.save":
		return h.configsSave(host, params)
	case "configs.delete":
		return h.configsDelete(host, params)
	case "configs.rename":
		return h.configsRename(host, params)
	case "configs.move":
		return h.configsMove(host, params)
	case "configs.reorder":
		return h.configsReorder(host, params)
	case "configs.export":
		return h.configsExport(host, params)
	case "configs.import":
		return h.configsImport(host, params)
	case "configs.share":
		return h.configsShare(host, params)
	case "configs.importShare":
		return h.configsImportShare(host, params)
	case "folders.create":
		return h.foldersCreate(host, params)
	case "folders.rename":
		return h.foldersRename(host, params)
	case "folders.delete":
		return h.foldersDelete(host, params)
	case "folders.move":
		return h.foldersMove(host, params)
	case "folders.reorder":
		return h.foldersReorder(host, params)
	// 旧版兼容入口(供旧配置/外部脚本调用; 网页面板使用新方法)
	case "sm2.generateKeyPair", "sm4.generateKey", "params.copy", "params.paste",
		"result.copy", "result.upper", "io.clear", "crypto.encrypt", "crypto.decrypt", "crypto.hash":
		return h.legacyCall(method, params, host)
	}
	return nil, fmt.Errorf("未知插件方法: %s", method)
}

// ---------- 运算类方法 ----------

// cryptoRun 执行一次加解密/摘要/签名/密钥生成等运算。
func (h *Handler) cryptoRun(params map[string]any) (map[string]any, error) {
	action := normalizeAction(getString(params, "action"))
	if action == "" {
		return fail("缺少 action(操作类型)")
	}
	algorithm := strings.ToLower(getString(params, "algorithm"))
	alg, ok := algorithmMap()[algorithm]
	if !ok {
		return fail(fmt.Sprintf("不支持的算法: %s", algorithm))
	}
	rawParams, _ := params["params"].(map[string]any)
	cleaned, err := cleanParams(algorithm, legacyParamsToNew(algorithm, rawParams))
	if err != nil {
		return fail(err.Error())
	}
	// 生成密钥不需要输入, 其余动作按输入格式解析。
	inputFormat := normalizeFormat(getString(params, "inputFormat"), "")
	if inputFormat == "" {
		if action == "decrypt" || action == "decode" {
			// 解密/解码输入多为密文或编码串, 未指定格式时默认自动识别。
			inputFormat = "auto"
		} else {
			inputFormat = "utf8"
		}
	}
	// 未指定输出格式时按动作取默认: 解密/解码默认输出 UTF-8 文本, 其余(加密/摘要/签名等)默认输出 Hex。
	defaultOutputFormat := "hex"
	if action == "decrypt" || action == "decode" {
		defaultOutputFormat = "utf8"
	}
	outputFormat := normalizeFormat(getString(params, "outputFormat"), defaultOutputFormat)
	inputText := getRawString(params, "input")
	resolvedInputFormat := inputFormat
	if inputFormat == "auto" {
		resolvedInputFormat = detectInputFormat(inputText)
	}
	input, err := decodeData(inputText, resolvedInputFormat, "输入")
	if err != nil {
		return fail(err.Error())
	}
	var sig []byte
	if action == "verify" {
		sigText := getRawString(params, "signature")
		if strings.TrimSpace(sigText) == "" {
			return fail("请输入待验证的签名")
		}
		sigFormat := normalizeFormat(getString(params, "signatureFormat"), "hex")
		sig, err = decodeData(sigText, sigFormat, "签名")
		if err != nil {
			return fail(err.Error())
		}
	}
	data, err := execute(alg, runRequest{
		Action:       action,
		Algorithm:    algorithm,
		Params:       cleaned,
		Input:        input,
		OutputFormat: outputFormat,
		Signature:    sig,
	})
	if err != nil {
		return fail(err.Error())
	}
	state := map[string]any{}
	for k, v := range data {
		state[k] = v
	}
	state["action"] = action
	state["algorithm"] = algorithm
	state["outputFormat"] = outputFormat
	message := runMessage(action, alg.Name, data)
	if inputFormat == "auto" && action != "generateKey" {
		// 自动识别时回显实际采用的输入格式, 便于用户确认密文/编码是否解析正确。
		state["inputFormatUsed"] = resolvedInputFormat
		message += "（输入自动识别为 " + formatDisplayName(resolvedInputFormat) + "）"
	}
	return okState(message, state)
}

// runMessage 根据动作与结果生成中文提示。
func runMessage(action, algName string, data map[string]any) string {
	switch action {
	case "encrypt":
		return algName + " 加密完成"
	case "decrypt":
		return algName + " 解密完成"
	case "hash":
		return algName + " 摘要计算完成"
	case "sign":
		return algName + " 签名完成"
	case "verify":
		if valid, _ := data["valid"].(bool); valid {
			return "验签通过"
		}
		return "验签失败：签名与数据或公钥不匹配"
	case "generateKey":
		return "密钥生成完成"
	case "deriveKey":
		return "密钥派生完成"
	case "encode", "decode":
		return "编码转换完成"
	}
	return "运算完成"
}

// cryptoRandom 生成密码学安全随机字节。
func (h *Handler) cryptoRandom(params map[string]any) (map[string]any, error) {
	n := getInt(params, "bytes", 16)
	if n < 1 || n > 4096 {
		return fail("随机长度需在 1 ~ 4096 字节之间")
	}
	format := normalizeFormat(getString(params, "format"), "hex")
	if format == "utf8" {
		return fail("随机数据输出格式仅支持 Hex 或 Base64")
	}
	buf, err := randomBytes(n)
	if err != nil {
		return nil, err
	}
	val, err := encodeData(buf, format)
	if err != nil {
		return fail(err.Error())
	}
	return okState("已生成随机数据", map[string]any{"value": val, "bytes": n, "format": format})
}

// ---------- 配置树方法 ----------

// listState 组装配置树状态字段。
func listState(st ConfigStore) map[string]any {
	return map[string]any{"folders": st.Folders, "configs": st.Configs}
}

// configsList 返回完整配置树。
func (h *Handler) configsList(host pluginx.NativeHost) (map[string]any, error) {
	st, err := storeAPI{host: host}.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	return okState("", listState(st))
}

// pickID 从参数中取 id: 优先顶层 id, 其次 state.selectedConfig。
func pickID(params map[string]any) string {
	if id := getString(params, "id"); id != "" {
		return id
	}
	if st, ok := params["state"].(map[string]any); ok {
		return getString(st, "selectedConfig")
	}
	return ""
}

// pickName 从参数中取名称: 优先 name, 其次 prompt。
func pickName(params map[string]any) string {
	if n := getString(params, "name"); n != "" {
		return n
	}
	return getString(params, "prompt")
}

// configsLoad 读取单个配置。
func (h *Handler) configsLoad(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	id := pickID(params)
	if id == "" {
		return fail("请先选择要加载的配置")
	}
	st, err := storeAPI{host: host}.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	idx := findConfigIndex(st, id)
	if idx < 0 {
		return fail("配置不存在或已被删除")
	}
	state := listState(st)
	state["config"] = st.Configs[idx]
	return okState("已加载配置: "+st.Configs[idx].Name, state)
}

// configsSave 新增或更新配置; 兼容旧版传 state+prompt 的调用方式。
func (h *Handler) configsSave(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	var rawCfg map[string]any
	if cfg, ok := params["config"].(map[string]any); ok {
		rawCfg = cfg
	} else if lenLegacyState(params) {
		rawCfg = legacyStateToConfig(params)
	} else {
		rawCfg = params
	}
	id := getString(rawCfg, "id")
	name, err := validateName(getString(rawCfg, "name"), "配置名称")
	if err != nil {
		return fail(err.Error())
	}
	algorithm := strings.ToLower(getString(rawCfg, "algorithm"))
	if _, ok := algorithmMap()[algorithm]; !ok {
		return fail(fmt.Sprintf("不支持的算法: %s", algorithm))
	}
	rawParams, _ := rawCfg["params"].(map[string]any)
	cleaned, err := cleanParams(algorithm, legacyParamsToNew(algorithm, rawParams))
	if err != nil {
		return fail(err.Error())
	}
	folderID := getString(rawCfg, "folderId")
	if !folderExists(st, folderID) {
		return fail("目标文件夹不存在")
	}
	now := nowISO()
	// 同文件夹内重名校验。
	for i := range st.Configs {
		c := st.Configs[i]
		if c.ID == id || c.FolderID != folderID {
			continue
		}
		if c.Name == name {
			return fail(fmt.Sprintf("同文件夹下已存在同名配置: %s", name))
		}
	}
	if id != "" {
		idx := findConfigIndex(st, id)
		if idx < 0 {
			return fail("要更新的配置不存在")
		}
		old := st.Configs[idx]
		old.Name = name
		old.Algorithm = algorithm
		old.Params = cleaned
		if old.FolderID != folderID {
			old.FolderID = folderID
			old.SortOrder = nextConfigSort(st, folderID)
		}
		old.UpdatedAt = now
		if old.CreatedAt == "" {
			old.CreatedAt = now
		}
		st.Configs[idx] = old
		if err := api.saveStore(st); err != nil {
			return fail(err.Error())
		}
		state := listState(st)
		state["config"] = old
		return okState("已更新配置: "+name, state)
	}
	rec := ConfigRecord{
		ID:        newRandomID("cfg_"),
		Name:      name,
		FolderID:  folderID,
		Algorithm: algorithm,
		Params:    cleaned,
		SortOrder: nextConfigSort(st, folderID),
		CreatedAt: now,
		UpdatedAt: now,
	}
	st.Configs = append(st.Configs, rec)
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	state := listState(st)
	state["config"] = rec
	return okState("已保存配置: "+name, state)
}

// lenLegacyState 判断是否为旧版 state 传参调用。
func lenLegacyState(params map[string]any) bool {
	_, ok := params["state"].(map[string]any)
	return ok
}

// configsDelete 删除配置。
func (h *Handler) configsDelete(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	id := pickID(params)
	if id == "" {
		return fail("请先选择要删除的配置")
	}
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	idx := findConfigIndex(st, id)
	if idx < 0 {
		return fail("配置不存在或已被删除")
	}
	name := st.Configs[idx].Name
	st.Configs = append(st.Configs[:idx], st.Configs[idx+1:]...)
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	return okState("已删除配置: "+name, listState(st))
}

// configsRename 重命名配置。
func (h *Handler) configsRename(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	id := pickID(params)
	if id == "" {
		return fail("请先选择要重命名的配置")
	}
	name, err := validateName(pickName(params), "配置名称")
	if err != nil {
		return fail(err.Error())
	}
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	idx := findConfigIndex(st, id)
	if idx < 0 {
		return fail("配置不存在或已被删除")
	}
	for i, c := range st.Configs {
		if i != idx && c.FolderID == st.Configs[idx].FolderID && c.Name == name {
			return fail(fmt.Sprintf("同文件夹下已存在同名配置: %s", name))
		}
	}
	oldName := st.Configs[idx].Name
	st.Configs[idx].Name = name
	st.Configs[idx].UpdatedAt = nowISO()
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	state := listState(st)
	state["config"] = st.Configs[idx]
	return okState(fmt.Sprintf("已重命名配置: %s → %s", oldName, name), state)
}

// configsMove 移动配置到指定文件夹。
func (h *Handler) configsMove(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	id := pickID(params)
	if id == "" {
		return fail("请先选择要移动的配置")
	}
	folderID := getString(params, "folderId")
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	if !folderExists(st, folderID) {
		return fail("目标文件夹不存在")
	}
	idx := findConfigIndex(st, id)
	if idx < 0 {
		return fail("配置不存在或已被删除")
	}
	if st.Configs[idx].FolderID != folderID {
		st.Configs[idx].FolderID = folderID
		st.Configs[idx].SortOrder = nextConfigSort(st, folderID)
	}
	st.Configs[idx].UpdatedAt = nowISO()
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	state := listState(st)
	state["config"] = st.Configs[idx]
	return okState("已移动配置: "+st.Configs[idx].Name, state)
}

// configsReorder 按给定 ID 顺序重排某文件夹下配置。
func (h *Handler) configsReorder(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	folderID := getString(params, "folderId")
	ids := toStringSlice(params["ids"])
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	order := make(map[string]int, len(ids))
	for i, id := range ids {
		order[id] = i
	}
	// 列内已给出的按新顺序, 未列出的保持原相对次序排在后面。
	next := 0
	for _, c := range st.Configs {
		if c.FolderID == folderID {
			if _, ok := order[c.ID]; ok {
				next++
			}
		}
	}
	for i := range st.Configs {
		if st.Configs[i].FolderID != folderID {
			continue
		}
		if pos, ok := order[st.Configs[i].ID]; ok {
			st.Configs[i].SortOrder = pos
		} else {
			st.Configs[i].SortOrder = next
			next++
		}
	}
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	return okState("已调整配置顺序", listState(st))
}

// configsExport 导出单个配置为 JSON 文件。
func (h *Handler) configsExport(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	id := pickID(params)
	if id == "" {
		return fail("请先选择要导出的配置")
	}
	st, err := storeAPI{host: host}.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	idx := findConfigIndex(st, id)
	if idx < 0 {
		return fail("配置不存在或已被删除")
	}
	rec := st.Configs[idx]
	payload := map[string]any{
		"type":       "termlink.crypto.config",
		"version":    2,
		"exportedAt": nowISO(),
		"config": map[string]any{
			"name":      rec.Name,
			"algorithm": rec.Algorithm,
			"params":    rec.Params,
		},
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":      true,
		"message": "已导出配置: " + rec.Name,
		"file": map[string]any{
			"name":    "termlink-crypto-" + safeFileName(rec.Name) + ".json",
			"content": string(raw),
		},
		"state": map[string]any{"config": rec},
	}, nil
}

// unsafeFileCharsRe 文件名非法字符。
var unsafeFileCharsRe = regexp.MustCompile(`[\\/:*?"<>|\s]+`)

// safeFileName 生成安全的文件名片段。
func safeFileName(name string) string {
	out := strings.Trim(unsafeFileCharsRe.ReplaceAllString(name, "_"), "._")
	runes := []rune(out)
	if len(runes) > 40 {
		out = string(runes[:40])
	}
	if out == "" {
		out = "config"
	}
	return out
}

// configsImport 从导出文件导入配置。
func (h *Handler) configsImport(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	fileObj, _ := params["file"].(map[string]any)
	content, _ := fileObj["content"].(string)
	if strings.TrimSpace(content) == "" {
		return fail("未选择要导入的配置文件")
	}
	var data any
	if err := json.Unmarshal([]byte(content), &data); err != nil {
		return fail("导入文件不是合法的 JSON: " + err.Error())
	}
	records, err := extractImportRecords(data)
	if err != nil {
		return fail(err.Error())
	}
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	firstID, renamed := mergeImports(&st, records)
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	msg := fmt.Sprintf("已导入 %d 个配置", len(records))
	if len(renamed) > 0 {
		msg += "（重名已自动改名: " + strings.Join(renamed, "、") + "）"
	}
	state := listState(st)
	if idx := findConfigIndex(st, firstID); idx >= 0 {
		state["config"] = st.Configs[idx]
	}
	return okState(msg, state)
}

// configsShare 生成配置分享码(写入剪贴板字段, 由宿主写入系统剪贴板)。
func (h *Handler) configsShare(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	id := pickID(params)
	if id == "" {
		return fail("请先选择要分享的配置")
	}
	st, err := storeAPI{host: host}.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	idx := findConfigIndex(st, id)
	if idx < 0 {
		return fail("配置不存在或已被删除")
	}
	rec := st.Configs[idx]
	payload := map[string]any{"name": rec.Name, "algorithm": rec.Algorithm, "params": rec.Params}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	code := "TLCRYPTO1:" + base64.StdEncoding.EncodeToString(raw)
	return map[string]any{
		"ok":        true,
		"message":   "分享码已复制到剪贴板（包含密钥/私钥，请仅通过可信渠道分享）",
		"clipboard": code,
		"state":     map[string]any{"config": rec},
	}, nil
}

// configsImportShare 从分享码导入配置。
func (h *Handler) configsImportShare(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	text := getString(params, "text")
	if text == "" {
		text = getString(params, "prompt")
	}
	text = strings.Join(strings.Fields(text), "")
	if text == "" {
		return fail("请粘贴分享码")
	}
	const prefix = "TLCRYPTO1:"
	if !strings.HasPrefix(text, prefix) {
		return fail("分享码格式不正确（应以 TLCRYPTO1: 开头）")
	}
	raw, err := base64.StdEncoding.DecodeString(text[len(prefix):])
	if err != nil {
		return fail("分享码已损坏或格式不正确")
	}
	var data any
	if err := json.Unmarshal(raw, &data); err != nil {
		return fail("分享码已损坏或格式不正确")
	}
	records, err := extractImportRecords(data)
	if err != nil {
		return fail(err.Error())
	}
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	firstID, renamed := mergeImports(&st, records)
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	msg := "已导入分享配置"
	if len(renamed) > 0 {
		msg += "（" + strings.Join(renamed, "、") + "）"
	}
	state := listState(st)
	if idx := findConfigIndex(st, firstID); idx >= 0 {
		state["config"] = st.Configs[idx]
	}
	return okState(msg, state)
}

// ---------- 文件夹方法 ----------

// foldersCreate 新建配置文件夹。
func (h *Handler) foldersCreate(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	name, err := validateName(getString(params, "name"), "文件夹名称")
	if err != nil {
		return fail(err.Error())
	}
	parentID := getString(params, "parentId")
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	if !folderExists(st, parentID) {
		return fail("上级文件夹不存在")
	}
	for _, f := range st.Folders {
		if f.ParentID == parentID && f.Name == name {
			return fail(fmt.Sprintf("同目录下已存在同名文件夹: %s", name))
		}
	}
	folder := Folder{
		ID:        newRandomID("fld_"),
		Name:      name,
		ParentID:  parentID,
		SortOrder: nextFolderSort(st, parentID),
		CreatedAt: nowISO(),
	}
	st.Folders = append(st.Folders, folder)
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	state := listState(st)
	state["folder"] = folder
	return okState("已新建文件夹: "+name, state)
}

// foldersRename 重命名文件夹。
func (h *Handler) foldersRename(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	id := getString(params, "id")
	name, err := validateName(pickName(params), "文件夹名称")
	if err != nil {
		return fail(err.Error())
	}
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	idx := findFolderIndex(st, id)
	if idx < 0 {
		return fail("文件夹不存在或已被删除")
	}
	for i, f := range st.Folders {
		if i != idx && f.ParentID == st.Folders[idx].ParentID && f.Name == name {
			return fail(fmt.Sprintf("同目录下已存在同名文件夹: %s", name))
		}
	}
	st.Folders[idx].Name = name
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	state := listState(st)
	state["folder"] = st.Folders[idx]
	return okState("已重命名文件夹: "+name, state)
}

// foldersDelete 删除文件夹(其中配置与子文件夹移动到其上级目录, 不删除数据)。
func (h *Handler) foldersDelete(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	id := getString(params, "id")
	if id == "" {
		return fail("请先选择要删除的文件夹")
	}
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	idx := findFolderIndex(st, id)
	if idx < 0 {
		return fail("文件夹不存在或已被删除")
	}
	parentID := st.Folders[idx].ParentID
	name := st.Folders[idx].Name
	st.Folders = append(st.Folders[:idx], st.Folders[idx+1:]...)
	for i := range st.Folders {
		if st.Folders[i].ParentID == id {
			st.Folders[i].ParentID = parentID
		}
	}
	for i := range st.Configs {
		if st.Configs[i].FolderID == id {
			st.Configs[i].FolderID = parentID
		}
	}
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	return okState("已删除文件夹: "+name+"（其中内容已移至上级目录）", listState(st))
}

// foldersMove 移动文件夹到另一个文件夹下。
func (h *Handler) foldersMove(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	id := getString(params, "id")
	if id == "" {
		return fail("请先选择要移动的文件夹")
	}
	parentID := getString(params, "parentId")
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	idx := findFolderIndex(st, id)
	if idx < 0 {
		return fail("文件夹不存在或已被删除")
	}
	if !folderExists(st, parentID) {
		return fail("目标上级文件夹不存在")
	}
	// 禁止移动到自身或自身子孙目录(形成环)。
	if parentID == id || isDescendantFolder(st, parentID, id) {
		return fail("不能把文件夹移动到自己或其子文件夹中")
	}
	for i, f := range st.Folders {
		if i != idx && f.ParentID == parentID && f.Name == st.Folders[idx].Name {
			return fail(fmt.Sprintf("目标目录下已存在同名文件夹: %s", f.Name))
		}
	}
	if st.Folders[idx].ParentID != parentID {
		st.Folders[idx].ParentID = parentID
		st.Folders[idx].SortOrder = nextFolderSort(st, parentID)
	}
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	state := listState(st)
	state["folder"] = st.Folders[idx]
	return okState("已移动文件夹: "+st.Folders[idx].Name, state)
}

// isDescendantFolder 判断 candidateID 是否为 ancestorID 的子孙文件夹。
func isDescendantFolder(st ConfigStore, candidateID, ancestorID string) bool {
	if candidateID == "" {
		return false
	}
	parent := make(map[string]string, len(st.Folders))
	for _, f := range st.Folders {
		parent[f.ID] = f.ParentID
	}
	cur := candidateID
	seen := map[string]bool{}
	for cur != "" && !seen[cur] {
		seen[cur] = true
		if cur == ancestorID {
			return true
		}
		cur = parent[cur]
	}
	return false
}

// foldersReorder 按给定顺序重排同一上级下的文件夹。
func (h *Handler) foldersReorder(host pluginx.NativeHost, params map[string]any) (map[string]any, error) {
	parentID := getString(params, "parentId")
	ids := toStringSlice(params["ids"])
	api := storeAPI{host: host}
	st, err := api.loadStore()
	if err != nil {
		return fail(err.Error())
	}
	order := make(map[string]int, len(ids))
	for i, id := range ids {
		order[id] = i
	}
	next := len(ids)
	for i := range st.Folders {
		if st.Folders[i].ParentID != parentID {
			continue
		}
		if pos, ok := order[st.Folders[i].ID]; ok {
			st.Folders[i].SortOrder = pos
		} else {
			st.Folders[i].SortOrder = next
			next++
		}
	}
	if err := api.saveStore(st); err != nil {
		return fail(err.Error())
	}
	return okState("已调整文件夹顺序", listState(st))
}

// toStringSlice 将 any 转为字符串切片(忽略非法项)。
func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		if ss, ok := v.([]string); ok {
			return ss
		}
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// stateOf 读取旧版调用中的 state 对象。
func stateOf(params map[string]any) map[string]any {
	st, _ := params["state"].(map[string]any)
	if st == nil {
		st = map[string]any{}
	}
	return st
}

// legacyStateToConfig 旧版 state + prompt 调用转为新配置结构。
func legacyStateToConfig(params map[string]any) map[string]any {
	st := stateOf(params)
	algorithm := strings.ToLower(getString(st, "algorithm"))
	return map[string]any{
		"id":        getString(st, "selectedConfig"),
		"name":      pickName(params),
		"algorithm": algorithm,
		"params":    legacyFlatStateParams(st, algorithm),
	}
}

// legacyFlatStateParams 从旧版扁平 state 提取算法参数(保留旧键名, 后续由 legacyParamsToNew 映射)。
func legacyFlatStateParams(st map[string]any, algorithm string) map[string]any {
	out := map[string]any{}
	switch algorithm {
	case "sm2":
		out["sm2PublicKey"] = getString(st, "sm2PublicKey")
		out["sm2PrivateKey"] = getString(st, "sm2PrivateKey")
		out["sm2CipherMode"] = getString(st, "sm2CipherMode")
	case "sm4":
		out["sm4Key"] = getString(st, "sm4Key")
		out["sm4Iv"] = getString(st, "sm4Iv")
		out["sm4Mode"] = getString(st, "sm4Mode")
	default:
		for k := range st {
			if k == "algorithm" || k == "input" || k == "output" || k == "outputFormat" || k == "configs" || k == "selectedConfig" {
				continue
			}
			if s, ok := st[k].(string); ok {
				out[k] = s
			}
		}
	}
	return out
}
