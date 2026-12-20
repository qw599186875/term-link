// 插件 AI 工具(agentTools)汇聚: 将已授权并启用插件声明的工具映射为宿主注册名,
// 供 AI 助手(SSH 助手等)作为 function tool 下发给模型并路由回插件后端方法。
package pluginx

import (
	"log/slog"
	"sort"
	"strings"

	"termlink/backend/model"
)

// AgentToolBinding 一个当前可用的插件 AI 工具(宿主注册名 + 来源插件 + 路由信息)。
type AgentToolBinding struct {
	// Name 下发给模型的工具名(plugin_<插件id规整>_<工具短名>), 全局唯一。
	Name       string
	PluginID   string
	PluginName string
	Tool       model.PluginAgentTool
}

// AgentToolHostName 生成提供给 AI 模型的工具名: plugin_<插件id规整>_<工具短名>。
// 多数模型要求 function 名称仅含字母、数字、下划线与短横线(最长 64 字符),
// 因此把插件 id 中的点等字符统一替换为下划线。
func AgentToolHostName(pluginID, toolName string) string {
	var b strings.Builder
	b.WriteString("plugin_")
	for _, r := range pluginID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	b.WriteByte('_')
	b.WriteString(toolName)
	return b.String()
}

// AgentTools 返回当前已授权并启用插件声明的 AI 工具列表(按插件 id、声明顺序排序)。
// 未授权/待授权/已禁用/已卸载插件不会出现在列表中, 因此其工具对 AI 不可见。
func (m *Manager) AgentTools() []AgentToolBinding {
	if m == nil || m.initErr != nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.records) == 0 {
		return nil
	}
	ids := make([]string, 0, len(m.records))
	for id := range m.records {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]AgentToolBinding, 0, 8)
	seen := make(map[string]string, 8) // 宿主注册名 -> 首次占用它的插件 id
	for _, id := range ids {
		rec := m.records[id]
		if rec == nil || len(rec.manifest.Contributes.AgentTools) == 0 {
			continue
		}
		st := m.state.Plugins[id]
		approved, _ := effectiveApproved(st, rec.manifest.Permissions)
		if !approved || !st.Enabled {
			continue
		}
		for _, t := range rec.manifest.Contributes.AgentTools {
			host := AgentToolHostName(id, t.Name)
			if owner, dup := seen[host]; dup {
				// 规整后的插件 id 可能与其他插件冲突(例如点与下划线), 后出现的工具跳过并告警。
				slog.Warn("pluginx: AI 工具注册名冲突, 已跳过", "tool", host, "plugin", id, "owner", owner)
				continue
			}
			seen[host] = id
			out = append(out, AgentToolBinding{
				Name:       host,
				PluginID:   id,
				PluginName: rec.manifest.Name,
				Tool:       t,
			})
		}
	}
	return out
}

// FindAgentTool 按宿主注册名查找当前可用的插件 AI 工具(插件被禁用/卸载后立即查不到)。
func (m *Manager) FindAgentTool(name string) (AgentToolBinding, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return AgentToolBinding{}, false
	}
	for _, b := range m.AgentTools() {
		if b.Name == name {
			return b, true
		}
	}
	return AgentToolBinding{}, false
}
