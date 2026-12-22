package app

import (
	"strings"
	"testing"

	"termlink/backend/model"
)

// TestValidateSessionProxyChainOnSave 保存会话时后端强制校验代理链: 自身/重复/循环引用均拒绝, 合法多级链通过。
func TestValidateSessionProxyChainOnSave(t *testing.T) {
	a, _, _ := newTestApp(t, false)
	base := func(id, name string) model.SessionConfig {
		return model.SessionConfig{ID: id, Name: name, Protocol: model.ProtoSSH, Host: "10.0.0.1", Port: 22}
	}

	aEntry := base("A", "代理A")
	if err := a.AddSession(aEntry); err != nil {
		t.Fatalf("保存 A 失败: %v", err)
	}
	bEntry := base("B", "代理B")
	bEntry.ProxySessionID = "A"
	if err := a.AddSession(bEntry); err != nil {
		t.Fatalf("保存 B 失败: %v", err)
	}
	cEntry := base("C", "目标C")
	cEntry.ProxyChain = []string{"A", "B"}
	cEntry.ProxySessionID = "B"
	if err := a.AddSession(cEntry); err != nil {
		t.Fatalf("合法多级代理链应允许保存: %v", err)
	}

	// 禁止自身
	self := base("A", "代理A")
	self.ProxyChain = []string{"A"}
	if err := a.UpdateSession(self); err == nil || !strings.Contains(err.Error(), "不能包含当前会话自身") {
		t.Fatalf("自身代理应被拒绝, 实际: %v", err)
	}
	// 禁止重复项
	dup := base("A", "代理A")
	dup.ProxyChain = []string{"B", "B"}
	if err := a.UpdateSession(dup); err == nil || !strings.Contains(err.Error(), "存在重复项") {
		t.Fatalf("重复代理应被拒绝, 实际: %v", err)
	}
	// 禁止循环: A -> C -> B -> A
	cyc := base("A", "代理A")
	cyc.ProxyChain = []string{"C"}
	if err := a.UpdateSession(cyc); err == nil || !strings.Contains(err.Error(), "循环引用") {
		t.Fatalf("循环代理链应被拒绝, 实际: %v", err)
	}
	// 循环链: A -> C -> B -> A (A 指向 C, C 的最内层为 B, B 指向 A)
	aEntry.ProxyChain = []string{"C"}
	aEntry.ProxySessionID = "C"
	if err := a.UpdateSession(aEntry); err == nil || !strings.Contains(err.Error(), "循环引用") {
		t.Fatalf("A→C→B→A 成环应被拒绝, 实际: %v", err)
	}
	// 旧单代理字段同样参与成环校验: 把 B 改为指向 A 后, A 指向 B 应被拒绝
	aEntry.ProxyChain = []string{"B"}
	aEntry.ProxySessionID = "B"
	if err := a.UpdateSession(aEntry); err == nil || !strings.Contains(err.Error(), "循环引用") {
		t.Fatalf("A→B 与 B→A 成环应被拒绝, 实际: %v", err)
	}
}
