package nativecrypto

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"termlink/backend/pluginx"
)

const (
	// configStorageKey 配置树在插件私有存储中的键名(沿用旧版键名以兼容已有配置)。
	configStorageKey = "configs"
	// maxConfigNameRunes 配置/文件夹名称最大字数。
	maxConfigNameRunes = 60
	// maxParamValueBytes 单个文本参数最大字节数。
	maxParamValueBytes = 16384
)

// Folder 配置文件夹(可嵌套)。
type Folder struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ParentID  string `json:"parentId,omitempty"`
	SortOrder int    `json:"sortOrder"`
	CreatedAt string `json:"createdAt,omitempty"`
}

// ConfigRecord 加解密配置。
type ConfigRecord struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	FolderID  string         `json:"folderId,omitempty"`
	Algorithm string         `json:"algorithm"`
	Params    map[string]any `json:"params"`
	SortOrder int            `json:"sortOrder"`
	CreatedAt string         `json:"createdAt,omitempty"`
	UpdatedAt string         `json:"updatedAt,omitempty"`
}

// ConfigStore 配置树存储结构。
type ConfigStore struct {
	Folders []Folder       `json:"folders"`
	Configs []ConfigRecord `json:"configs"`
}

// storeAPI 通过宿主 storage 能力读写配置树。
type storeAPI struct {
	host pluginx.NativeHost
}

// nowISO 返回 UTC 时间字符串(秒精度, 与旧版一致)。
func nowISO() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z")
}

// newRandomID 生成带前缀的随机 ID。
func newRandomID(prefix string) string {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return prefix + hex.EncodeToString([]byte(time.Now().Format("150405")))[:6]
	}
	return prefix + hex.EncodeToString(buf)
}

// legacyParamsToNew 把旧版扁平参数键映射为新版统一参数键, 并保留新键原值。
func legacyParamsToNew(algorithm string, raw map[string]any) map[string]any {
	out := make(map[string]any, len(raw)+4)
	for k, v := range raw {
		out[k] = v
	}
	move := func(oldKey, newKey string) {
		if _, exists := out[newKey]; exists && getString(out, newKey) != "" {
			return
		}
		if v, ok := raw[oldKey]; ok {
			out[newKey] = v
		}
	}
	switch algorithm {
	case "sm2":
		move("sm2PublicKey", "publicKey")
		move("sm2PrivateKey", "privateKey")
		move("sm2CipherMode", "cipherMode")
	case "sm4":
		move("sm4Key", "key")
		move("sm4Iv", "iv")
		move("sm4Mode", "mode")
	}
	return out
}

// validateSelectValue 校验下拉字段值, 非法时回退默认值。
func validateFieldValue(f Field, value any, defaultVal any) any {
	switch f.Type {
	case "select":
		str := strings.TrimSpace(fmt.Sprint(value))
		for _, opt := range f.Options {
			if opt.Value == str {
				return opt.Value
			}
		}
		if defaultVal != nil {
			return defaultVal
		}
		if len(f.Options) > 0 {
			return f.Options[0].Value
		}
		return ""
	case "number":
		n := 0
		switch v := value.(type) {
		case float64:
			n = int(v)
		case int:
			n = v
		case json.Number:
			if i, err := v.Int64(); err == nil {
				n = int(i)
			}
		case string:
			if _, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &n); err != nil {
				return defaultVal
			}
		default:
			return defaultVal
		}
		if f.Min != 0 && n < f.Min {
			n = f.Min
		}
		if f.Max != 0 && n > f.Max {
			n = f.Max
		}
		return n
	case "checkbox":
		if b, ok := value.(bool); ok {
			return b
		}
		return defaultVal == true
	default:
		str := strings.TrimSpace(fmt.Sprint(value))
		if len(str) > maxParamValueBytes {
			str = str[:maxParamValueBytes]
		}
		return str
	}
}

// cleanParams 按算法目录字段清洗参数(补默认值、去未知字段)。
func cleanParams(algorithm string, raw map[string]any) (map[string]any, error) {
	alg, ok := algorithmMap()[algorithm]
	if !ok {
		return nil, fmt.Errorf("不支持的算法: %s", algorithm)
	}
	out := defaultParams(alg)
	if raw == nil {
		return out, nil
	}
	for _, f := range alg.Fields {
		v, exists := raw[f.Key]
		if !exists || v == nil {
			continue
		}
		// 填充方式兼容 ZeroPadding/NoPadding 等别名, 避免旧配置或外部调用值静默回落到默认 PKCS7。
		if f.Key == "padding" {
			if s, ok := v.(string); ok {
				if canon, ok := canonicalPaddingValue(s); ok {
					v = canon
				}
			}
		}
		out[f.Key] = validateFieldValue(f, v, out[f.Key])
	}
	return out, nil
}

// normalizeStore 规范化从磁盘读入的存储数据(配置参数、空数组)。
func normalizeStore(st ConfigStore) ConfigStore {
	out := ConfigStore{Folders: make([]Folder, 0, len(st.Folders)), Configs: make([]ConfigRecord, 0, len(st.Configs))}
	declared := make(map[string]bool, len(st.Folders))
	for _, f := range st.Folders {
		if f.ID != "" {
			declared[f.ID] = true
		}
	}
	seenFolders := make(map[string]bool, len(st.Folders))
	for _, f := range st.Folders {
		name, err := validateName(f.Name, "文件夹名称")
		if err != nil || f.ID == "" || seenFolders[f.ID] {
			continue
		}
		f.Name = name
		if f.ParentID != "" && (f.ParentID == f.ID || !declared[f.ParentID]) {
			f.ParentID = ""
		}
		seenFolders[f.ID] = true
		out.Folders = append(out.Folders, f)
	}
	// 断开循环父引用(避免前端渲染树时死循环)。
	folderParent := make(map[string]string, len(out.Folders))
	for _, f := range out.Folders {
		folderParent[f.ID] = f.ParentID
	}
	for i := range out.Folders {
		seen := map[string]bool{out.Folders[i].ID: true}
		p := out.Folders[i].ParentID
		for p != "" {
			if seen[p] {
				out.Folders[i].ParentID = ""
				break
			}
			seen[p] = true
			next, ok := folderParent[p]
			if !ok {
				out.Folders[i].ParentID = ""
				break
			}
			p = next
		}
	}
	configIDs := make(map[string]bool)
	for _, c := range st.Configs {
		name, err := validateName(c.Name, "配置名称")
		if err != nil || c.ID == "" || configIDs[c.ID] {
			continue
		}
		cleaned, err := cleanParams(c.Algorithm, legacyParamsToNew(c.Algorithm, c.Params))
		if err != nil {
			continue
		}
		c.Name = name
		c.Params = cleaned
		if c.FolderID != "" && !seenFolders[c.FolderID] {
			c.FolderID = ""
		}
		configIDs[c.ID] = true
		out.Configs = append(out.Configs, c)
	}
	return out
}

// loadStore 读取配置树; 旧版扁平数组会自动迁移为树结构并写回。
func (s storeAPI) loadStore() (ConfigStore, error) {
	res, err := s.host.Call("storage", "get", map[string]any{"key": configStorageKey})
	if err != nil {
		return ConfigStore{}, fmt.Errorf("读取配置存储失败: %w", err)
	}
	container, _ := res.(map[string]any)
	val := container["value"]
	empty := ConfigStore{Folders: []Folder{}, Configs: []ConfigRecord{}}
	if val == nil {
		return empty, nil
	}
	raw, err := json.Marshal(val)
	if err != nil {
		return empty, fmt.Errorf("配置存储内容无法解析: %v", err)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return empty, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		// 旧版扁平数组配置: 迁移为树结构并回写。
		var legacy []ConfigRecord
		if err := json.Unmarshal(raw, &legacy); err != nil {
			return empty, errors.New("旧版配置存储已损坏，无法迁移")
		}
		for i := range legacy {
			legacy[i].FolderID = ""
			legacy[i].SortOrder = i
			legacy[i].Params = legacyParamsToNew(legacy[i].Algorithm, legacy[i].Params)
		}
		st := normalizeStore(ConfigStore{Folders: []Folder{}, Configs: legacy})
		if err := s.saveStore(st); err != nil {
			return st, err
		}
		return st, nil
	}
	var st ConfigStore
	if err := json.Unmarshal(raw, &st); err != nil {
		return empty, errors.New("配置存储格式已损坏，无法读取")
	}
	return normalizeStore(st), nil
}

// saveStore 写回配置树。
func (s storeAPI) saveStore(st ConfigStore) error {
	payload := map[string]any{
		"folders": st.Folders,
		"configs": st.Configs,
	}
	if _, err := s.host.Call("storage", "set", map[string]any{"key": configStorageKey, "value": payload}); err != nil {
		return fmt.Errorf("保存配置失败: %w", err)
	}
	return nil
}

// validateName 校验配置/文件夹名称。
func validateName(raw, label string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fmt.Errorf("请输入%s", label)
	}
	if len([]rune(name)) > maxConfigNameRunes {
		return "", fmt.Errorf("%s不能超过 %d 个字符", label, maxConfigNameRunes)
	}
	return name, nil
}

// dedupeName 在配置列表中生成不重名的名称(重名追加 " (2)" 等序号)。
func dedupeName(configs []ConfigRecord, base string) string {
	existing := make(map[string]bool, len(configs))
	for _, c := range configs {
		existing[c.Name] = true
	}
	if !existing[base] {
		return base
	}
	stem := base
	runes := []rune(base)
	if len(runes) > 50 {
		stem = string(runes[:50])
	}
	for i := 2; i < 10000; i++ {
		cand := fmt.Sprintf("%s (%d)", stem, i)
		if !existing[cand] {
			return cand
		}
	}
	return base
}

// folderExists 判断文件夹是否存在。
func folderExists(st ConfigStore, id string) bool {
	if id == "" {
		return true
	}
	for _, f := range st.Folders {
		if f.ID == id {
			return true
		}
	}
	return false
}

// findConfigIndex 查找配置下标。
func findConfigIndex(st ConfigStore, id string) int {
	for i := range st.Configs {
		if st.Configs[i].ID == id {
			return i
		}
	}
	return -1
}

// findFolderIndex 查找文件夹下标。
func findFolderIndex(st ConfigStore, id string) int {
	for i := range st.Folders {
		if st.Folders[i].ID == id {
			return i
		}
	}
	return -1
}

// nextConfigSort 计算指定文件夹内配置的下一个排序号。
func nextConfigSort(st ConfigStore, folderID string) int {
	max := -1
	for _, c := range st.Configs {
		if c.FolderID == folderID && c.SortOrder > max {
			max = c.SortOrder
		}
	}
	return max + 1
}

// nextFolderSort 计算指定父文件夹下文件夹的下一个排序号。
func nextFolderSort(st ConfigStore, parentID string) int {
	max := -1
	for _, f := range st.Folders {
		if f.ParentID == parentID && f.SortOrder > max {
			max = f.SortOrder
		}
	}
	return max + 1
}

// importRecord 导入配置的中间记录。
type importRecord struct {
	Name      string
	Algorithm string
	Params    map[string]any
}

// normalizeImported 校验并规范化单条导入配置。
func normalizeImported(obj map[string]any) (importRecord, error) {
	if cfg, ok := obj["config"].(map[string]any); ok {
		obj = cfg
	}
	name, err := validateName(getString(obj, "name"), "配置名称")
	if err != nil {
		return importRecord{}, errors.New("配置缺少名称 name")
	}
	alg := strings.ToLower(getString(obj, "algorithm"))
	if _, ok := algorithmMap()[alg]; !ok {
		return importRecord{}, fmt.Errorf("配置算法不受支持: %q", alg)
	}
	rawParams, _ := obj["params"].(map[string]any)
	cleaned, err := cleanParams(alg, legacyParamsToNew(alg, rawParams))
	if err != nil {
		return importRecord{}, err
	}
	return importRecord{Name: name, Algorithm: alg, Params: cleaned}, nil
}

// extractImportRecords 解析导出的配置文件内容(支持单配置与批量、旧版与新键名)。
func extractImportRecords(data any) ([]importRecord, error) {
	var rawList []map[string]any
	switch v := data.(type) {
	case map[string]any:
		if arr, ok := v["configs"].([]any); ok {
			for _, item := range arr {
				if m, ok := item.(map[string]any); ok {
					rawList = append(rawList, m)
				}
			}
		} else if cfg, ok := v["config"].(map[string]any); ok {
			rawList = append(rawList, cfg)
		} else if _, ok := v["algorithm"]; ok {
			rawList = append(rawList, v)
		}
	case []any:
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				rawList = append(rawList, m)
			}
		}
	}
	if len(rawList) == 0 {
		return nil, errors.New("无法识别的配置文件格式（需为导出的 JSON 配置）")
	}
	if len(rawList) > 200 {
		return nil, errors.New("导入配置数量过多（上限 200）")
	}
	out := make([]importRecord, 0, len(rawList))
	for _, item := range rawList {
		rec, err := normalizeImported(item)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// mergeImports 将导入记录追加到根目录, 重名自动改名; 返回首个新配置 ID 与改名提示列表。
func mergeImports(st *ConfigStore, records []importRecord) (string, []string) {
	now := nowISO()
	firstID := ""
	var renamed []string
	for _, rec := range records {
		name := dedupeName(st.Configs, rec.Name)
		if name != rec.Name {
			renamed = append(renamed, fmt.Sprintf("%s → %s", rec.Name, name))
		}
		id := newRandomID("cfg_")
		st.Configs = append(st.Configs, ConfigRecord{
			ID:        id,
			Name:      name,
			FolderID:  "",
			Algorithm: rec.Algorithm,
			Params:    rec.Params,
			SortOrder: nextConfigSort(*st, ""),
			CreatedAt: now,
			UpdatedAt: now,
		})
		if firstID == "" {
			firstID = id
		}
	}
	return firstID, renamed
}
