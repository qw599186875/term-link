package pluginx

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"termlink/backend/model"
)

const (
	// maxHostStorageValueBytes 单个 storage 键值 JSON 序列化后的上限。
	maxHostStorageValueBytes = 2 << 20
	// storageKeyRe 插件私有存储键名(映射到 <dataDir>/<key>.json)。
	storageKeyRe = `^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`
	// maxSessionsList 单次 sessions.list 最多返回条数。
	maxSessionsList = 200
)

var storageKeyPattern = regexp.MustCompile(storageKeyRe)

// hostCallParams 插件调用 host.call 的参数: {"cap":"storage","method":"get","params":{...}}。
type hostCallParams struct {
	Cap    string         `json:"cap"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

// handleHostRequest 处理插件发来的请求(当前仅支持 host.call)。
func (p *pluginProcess) handleHostRequest(env rpcEnvelope) {
	reply := func(result any, rerr *rpcError) {
		resp := outboundResponse{JSONRPC: "2.0", ID: env.ID, Result: result, Error: rerr}
		if err := p.writeLine(resp); err != nil {
			p.logf("[protocol] 回复 host.call 失败: %v", err)
		}
	}
	if env.Method != "host.call" {
		p.audit("拒绝未知宿主方法调用: %s", env.Method)
		reply(nil, &rpcError{Code: -32601, Message: fmt.Sprintf("未知宿主方法: %s（仅支持 host.call）", env.Method)})
		return
	}
	var req hostCallParams
	if err := json.Unmarshal(env.Params, &req); err != nil {
		reply(nil, &rpcError{Code: -32602, Message: "host.call 参数格式错误，需为 {cap, method, params}"})
		return
	}
	req.Cap = strings.TrimSpace(req.Cap)
	req.Method = strings.TrimSpace(req.Method)
	if req.Cap == "" || req.Method == "" {
		reply(nil, &rpcError{Code: -32602, Message: "host.call 缺少 cap 或 method"})
		return
	}
	// 权限校验: 能力必须在清单支持范围内且用户已授权; 未授权一律拒绝并审计。
	if _, known := permissionMap[req.Cap]; !known {
		p.audit("拒绝未知能力调用: cap=%s method=%s", req.Cap, req.Method)
		reply(nil, &rpcError{Code: -32601, Message: fmt.Sprintf("未知宿主能力: %s", req.Cap)})
		return
	}
	if !p.granted[req.Cap] {
		p.audit("拒绝插件 %s 调用 host.call cap=%s method=%s：未授权", p.id, req.Cap, req.Method)
		reply(nil, &rpcError{Code: -32003, Message: fmt.Sprintf("未获授权使用能力: %s（请在插件管理中授权启用）", req.Cap)})
		return
	}
	var (
		result any
		rerr   *rpcError
	)
	switch req.Cap {
	case model.PluginPermStorage:
		p.logf("host.call storage.%s", req.Method)
		result, rerr = p.hostStorage(req.Method, req.Params)
	case model.PluginPermClipboard:
		p.audit("允许插件 %s 调用 clipboard.%s", p.id, req.Method)
		result, rerr = p.hostClipboard(req.Method, req.Params)
	case model.PluginPermSessions:
		p.audit("允许插件 %s 调用 sessions.%s", p.id, req.Method)
		result, rerr = p.hostSessions(req.Method, req.Params)
	default:
		result, rerr = nil, &rpcError{Code: -32601, Message: "未知宿主能力"}
	}
	reply(result, rerr)
}

// hostStorage 处理插件私有存储读写(键映射为数据目录下 <key>.json, 限制键名与大小)。
func (p *pluginProcess) hostStorage(method string, params map[string]any) (any, *rpcError) {
	dir := p.rec.dataDir
	if dir == "" {
		return nil, &rpcError{Code: -32000, Message: "插件数据目录未初始化"}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, &rpcError{Code: -32000, Message: "插件数据目录不可用: " + err.Error()}
	}
	switch method {
	case "list":
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, &rpcError{Code: -32000, Message: "读取存储列表失败: " + err.Error()}
		}
		keys := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasSuffix(name, ".json") {
				key := strings.TrimSuffix(name, ".json")
				if storageKeyPattern.MatchString(key) {
					keys = append(keys, key)
				}
			}
		}
		sort.Strings(keys)
		return map[string]any{"keys": keys}, nil
	case "get", "set", "delete":
		key, _ := params["key"].(string)
		if !storageKeyPattern.MatchString(key) {
			return nil, &rpcError{Code: -32602, Message: "存储 key 非法（仅允许字母/数字/._-，最长 64 位）"}
		}
		path := filepath.Join(dir, key+".json")
		switch method {
		case "get":
			raw, err := os.ReadFile(path)
			if err != nil {
				if os.IsNotExist(err) {
					return map[string]any{"value": nil}, nil
				}
				return nil, &rpcError{Code: -32000, Message: "读取存储失败: " + err.Error()}
			}
			var value any
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, &rpcError{Code: -32000, Message: "存储内容已损坏: " + err.Error()}
			}
			return map[string]any{"value": value}, nil
		case "set":
			value, ok := params["value"]
			if !ok {
				return nil, &rpcError{Code: -32602, Message: "storage.set 缺少 value"}
			}
			raw, err := json.Marshal(value)
			if err != nil {
				return nil, &rpcError{Code: -32602, Message: "value 无法序列化为 JSON: " + err.Error()}
			}
			if len(raw) > maxHostStorageValueBytes {
				return nil, &rpcError{Code: -32602, Message: "存储内容过大（上限 2MB）"}
			}
			tmp := path + ".tmp"
			if err := os.WriteFile(tmp, raw, 0o600); err != nil {
				return nil, &rpcError{Code: -32000, Message: "写入存储失败: " + err.Error()}
			}
			if err := os.Rename(tmp, path); err != nil {
				_ = os.Remove(tmp)
				return nil, &rpcError{Code: -32000, Message: "写入存储失败: " + err.Error()}
			}
			return map[string]any{"ok": true}, nil
		default: // delete
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return nil, &rpcError{Code: -32000, Message: "删除存储失败: " + err.Error()}
			}
			return map[string]any{"ok": true}, nil
		}
	default:
		return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("storage 不支持方法: %s", method)}
	}
}

// hostClipboard 处理剪贴板能力调用(由 App 注入具体实现)。
func (p *pluginProcess) hostClipboard(method string, params map[string]any) (any, *rpcError) {
	switch method {
	case "write":
		text, ok := params["text"].(string)
		if !ok {
			return nil, &rpcError{Code: -32602, Message: "clipboard.write 需要字符串参数 text"}
		}
		if len(text) > 4<<20 {
			return nil, &rpcError{Code: -32602, Message: "剪贴板文本过大（上限 4MB）"}
		}
		if p.m.opts.ClipboardSet == nil {
			return nil, &rpcError{Code: -32000, Message: "剪贴板能力当前不可用"}
		}
		if err := p.m.opts.ClipboardSet(text); err != nil {
			return nil, &rpcError{Code: -32000, Message: "写入剪贴板失败: " + err.Error()}
		}
		return map[string]any{"ok": true}, nil
	case "read":
		if p.m.opts.ClipboardGet == nil {
			return nil, &rpcError{Code: -32000, Message: "剪贴板能力当前不可用"}
		}
		text, err := p.m.opts.ClipboardGet()
		if err != nil {
			return nil, &rpcError{Code: -32000, Message: "读取剪贴板失败: " + err.Error()}
		}
		return map[string]any{"text": text}, nil
	default:
		return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("clipboard 不支持方法: %s", method)}
	}
}

// hostSessions 处理会话只读列表能力(仅返回脱敏摘要字段)。
func (p *pluginProcess) hostSessions(method string, _ map[string]any) (any, *rpcError) {
	if method != "list" {
		return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("sessions 不支持方法: %s", method)}
	}
	out := make([]model.PluginSessionInfo, 0)
	if p.m.opts.Sessions != nil {
		list := p.m.opts.Sessions()
		if len(list) > maxSessionsList {
			list = list[:maxSessionsList]
		}
		for _, s := range list {
			out = append(out, model.PluginSessionInfo{
				ID: s.ID, Name: s.Name, Protocol: s.Protocol,
				Host: s.Host, Port: s.Port, Username: s.Username,
			})
		}
	}
	return map[string]any{"sessions": out}, nil
}
