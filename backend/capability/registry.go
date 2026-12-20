// Package capability 提供 AI 能力包注册表。
//
// 能力包(Capability)是面向任务的成套能力: 声明 id/名称/描述/输入 schema/风险等级/标签,
// 可选提供预览方法(只读检查或 dry-run)与执行方法。当前来源为插件清单 contributes.capabilities,
// 注册表预留多来源(内置能力包等), 每次查询现取来源, 确保插件禁用/卸载后能力立即不可用。
package capability

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"

	"termlink/backend/model"
)

// Entry 一个当前可用的能力包(注册表运行时视图)。
type Entry struct {
	ID            string
	Name          string
	Description   string
	Provider      string // 来源标识: plugin:<插件id> | builtin
	PluginID      string
	PluginName    string
	InputSchema   json.RawMessage
	Permissions   []string
	Preview       bool // 是否提供只读预览方法
	Risk          string
	Tags          []string
	// Run 执行能力方法: preview=true 时调用预览方法(只读, 不产生实际变更)。
	// 能力方法内部对宿主能力的调用仍受来源插件已授权权限约束。
	Run func(ctx context.Context, args map[string]any, preview bool) (model.PluginCallResult, error)
}

// Source 能力来源: 每次调用返回当前可用能力(由来源自行判断授权/启用状态)。
type Source func() []Entry

// Registry 能力包注册表: 汇总多个来源的能力, 按能力 id 去重并按 id 排序输出。
type Registry struct {
	mu      sync.RWMutex
	sources []Source
}

// New 创建空注册表(通过 AddSource 注册来源)。
func New() *Registry {
	return &Registry{}
}

// AddSource 注册能力来源(重复调用按注册顺序追加, 先注册的来源优先)。
func (r *Registry) AddSource(src Source) {
	if r == nil || src == nil {
		return
	}
	r.mu.Lock()
	r.sources = append(r.sources, src)
	r.mu.Unlock()
}

// List 返回当前全部可用能力(按 id 排序; 同一 id 只在首次出现的来源生效)。
func (r *Registry) List() []Entry {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	sources := append([]Source(nil), r.sources...)
	r.mu.RUnlock()
	entries := make([]Entry, 0, 8)
	seen := make(map[string]bool, 8)
	for _, src := range sources {
		for _, e := range src() {
			if e.ID == "" || e.Run == nil || seen[e.ID] {
				continue
			}
			seen[e.ID] = true
			entries = append(entries, e)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	return entries
}

// Find 按能力 id 查找当前可用能力(不存在返回 false)。
func (r *Registry) Find(id string) (Entry, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Entry{}, false
	}
	for _, e := range r.List() {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// FilterTag 返回包含指定标签的能力(标签比较忽略大小写; 空标签返回全部)。
func (r *Registry) FilterTag(tag string) []Entry {
	all := r.List()
	tag = strings.ToLower(strings.TrimSpace(tag))
	if tag == "" {
		return all
	}
	out := make([]Entry, 0, 4)
	for _, e := range all {
		for _, t := range e.Tags {
			if strings.ToLower(t) == tag {
				out = append(out, e)
				break
			}
		}
	}
	return out
}
