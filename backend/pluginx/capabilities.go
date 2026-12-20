// 插件能力包(capabilities)汇聚: 将已授权并启用插件声明的能力包转换为宿主可用的绑定,
// 供能力注册表与 AI 助手(capabilities_list / describe / run)使用。
// 未授权/待授权/已禁用/已卸载插件的能力不会出现在列表中, 因此对 AI 不可见。
package pluginx

import (
	"log/slog"
	"sort"

	"termlink/backend/model"
)

// CapabilityBinding 一个当前可用的插件能力包(能力声明 + 来源插件 + 已授权权限)。
type CapabilityBinding struct {
	// ID 能力包全局唯一标识(清单中声明, 如 notes.dedupe)。
	ID          string
	PluginID    string
	PluginName  string
	Capability  model.PluginCapability
	Permissions []string // 插件当前已授权的权限(能力执行时实际可用的宿主能力范围)
}

// Capabilities 返回当前已授权并启用插件声明的能力包列表(按插件 id、声明顺序排序)。
// 能力 id 全局唯一: 多个插件声明同一 id 时, 按插件 id 排序先出现的生效, 后者跳过并告警。
func (m *Manager) Capabilities() []CapabilityBinding {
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
	out := make([]CapabilityBinding, 0, 8)
	seen := make(map[string]string, 8) // 能力 id -> 首次声明它的插件 id
	for _, id := range ids {
		rec := m.records[id]
		if rec == nil || len(rec.manifest.Contributes.Capabilities) == 0 {
			continue
		}
		st := m.state.Plugins[id]
		approved, granted := effectiveApproved(st, rec.manifest.Permissions)
		if !approved || !st.Enabled {
			continue
		}
		for _, c := range rec.manifest.Contributes.Capabilities {
			if owner, dup := seen[c.ID]; dup {
				slog.Warn("pluginx: 能力包 id 冲突, 已跳过", "capability", c.ID, "plugin", id, "owner", owner)
				continue
			}
			seen[c.ID] = id
			out = append(out, CapabilityBinding{
				ID:          c.ID,
				PluginID:    id,
				PluginName:  rec.manifest.Name,
				Capability:  c,
				Permissions: append([]string(nil), granted...),
			})
		}
	}
	return out
}
