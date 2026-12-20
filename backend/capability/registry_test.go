package capability

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"termlink/backend/model"
)

// fakeEntry 构造测试用能力条目(Run 记录调用次数与 preview 标记)。
func fakeEntry(id, tag string, calls *int, previews *[]bool) Entry {
	return Entry{
		ID:          id,
		Name:        "能力 " + id,
		Description: "测试能力",
		Provider:    "builtin",
		InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		Risk:        model.PluginToolRiskRead,
		Tags:        []string{tag},
		Run: func(_ context.Context, _ map[string]any, preview bool) (model.PluginCallResult, error) {
			*calls++
			if previews != nil {
				*previews = append(*previews, preview)
			}
			return model.PluginCallResult{OK: true, Message: "ok"}, nil
		},
	}
}

func TestRegistryListDedupeAndSort(t *testing.T) {
	var callsA, callsB int
	var previews []bool
	reg := New()
	// 先注册的来源优先: 两个来源都声明 cap.a 时, 以第一个来源为准。
	reg.AddSource(func() []Entry {
		return []Entry{
			fakeEntry("cap.b", "beta", &callsA, &previews),
			fakeEntry("cap.a", "alpha", &callsA, &previews),
			{ID: "", Run: fakeEntry("x", "", &callsA, nil).Run}, // 空 id 应跳过
			{ID: "cap.norun", Tags: []string{"x"}},              // 缺少 Run 应跳过
		}
	})
	reg.AddSource(func() []Entry {
		return []Entry{
			fakeEntry("cap.a", "override", &callsB, nil),
			fakeEntry("cap.c", "gamma", &callsB, nil),
		}
	})
	// nil 来源与 nil 注册表不应 panic。
	reg.AddSource(nil)
	var nilReg *Registry
	if got := nilReg.List(); len(got) != 0 {
		t.Fatalf("nil 注册表 List 应为空: %+v", got)
	}

	list := reg.List()
	if len(list) != 3 {
		t.Fatalf("去重后应有 3 个能力, got %d: %+v", len(list), list)
	}
	wantIDs := []string{"cap.a", "cap.b", "cap.c"}
	for i, e := range list {
		if e.ID != wantIDs[i] {
			t.Errorf("排序异常: 第 %d 项应为 %s, got %s", i, wantIDs[i], e.ID)
		}
	}
	if list[0].Provider != "builtin" || list[0].Tags[0] != "alpha" {
		t.Errorf("重复 id 应保留首次出现的来源: %+v", list[0])
	}
	if list[1].Tags[0] != "beta" || list[2].Tags[0] != "gamma" {
		t.Errorf("标签异常: %+v", list)
	}

	// Find 命中与未命中。
	e, ok := reg.Find("cap.c")
	if !ok || e.Name != "能力 cap.c" {
		t.Fatalf("Find 未命中 cap.c: %+v ok=%v", e, ok)
	}
	if _, ok := reg.Find("cap.missing"); ok {
		t.Fatal("Find 不应命中不存在的能力")
	}
	if _, ok := reg.Find("  "); ok {
		t.Fatal("空 id 不应命中")
	}

	// FilterTag: 忽略大小写; 空标签返回全部; 未命中返回空。
	if got := reg.FilterTag("ALPHA"); len(got) != 1 || got[0].ID != "cap.a" {
		t.Fatalf("FilterTag 忽略大小写失败: %+v", got)
	}
	if got := reg.FilterTag(""); len(got) != 3 {
		t.Fatalf("空标签应返回全部: %+v", got)
	}
	if got := reg.FilterTag("none"); len(got) != 0 {
		t.Fatalf("未命中标签应为空: %+v", got)
	}

	// Run 闭包按 preview 透传: cap.a 来自第一个来源(带 previews 记录), cap.c 来自第二个来源。
	if _, err := reg.List()[0].Run(context.Background(), nil, true); err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if callsA != 1 || len(previews) != 1 || !previews[0] {
		t.Fatalf("Run 未透传 preview: callsA=%d previews=%v", callsA, previews)
	}
	if _, err := reg.List()[2].Run(context.Background(), nil, false); err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if callsB != 1 {
		t.Fatalf("未调用第二个来源的条目: callsB=%d", callsB)
	}
}

func TestRegistryReflectsDynamicSource(t *testing.T) {
	var calls int
	available := true
	reg := New()
	reg.AddSource(func() []Entry {
		if !available {
			return nil
		}
		return []Entry{fakeEntry("cap.dynamic", "dyn", &calls, nil)}
	})
	if len(reg.List()) != 1 {
		t.Fatal("初始应暴露 1 个能力")
	}
	// 来源动态变化(对应插件被禁用/卸载)后列表立即反映。
	available = false
	if got := reg.List(); len(got) != 0 {
		t.Fatalf("来源变化后列表应立即为空: %+v", got)
	}
	if _, ok := reg.Find("cap.dynamic"); ok {
		t.Fatal("来源变化后 Find 不应命中")
	}
	available = true
	if _, ok := reg.Find("cap.dynamic"); !ok {
		t.Fatal("来源恢复后 Find 应命中")
	}
}

// 确认 Run 返回的错误可被上层感知(不吞错)。
func TestRegistryRunError(t *testing.T) {
	reg := New()
	reg.AddSource(func() []Entry {
		return []Entry{{
			ID:   "cap.err",
			Name: "失败能力",
			Run: func(context.Context, map[string]any, bool) (model.PluginCallResult, error) {
				return model.PluginCallResult{}, errors.New("boom")
			},
		}}
	})
	e, ok := reg.Find("cap.err")
	if !ok {
		t.Fatal("Find 未命中")
	}
	if _, err := e.Run(context.Background(), nil, false); err == nil || err.Error() != "boom" {
		t.Fatalf("错误未透传: %v", err)
	}
}
