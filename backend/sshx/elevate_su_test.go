package sshx

import (
	"strings"
	"testing"
)

// TestElevateSuValidation 手动 su 提权的入参校验: 连接不存在、非法用户名、空密码都应在写终端前拒绝。
func TestElevateSuValidation(t *testing.T) {
	m := &ConnManager{conns: make(map[string]*ConnHandle)}
	if _, _, err := m.ElevateSu("missing", "root", "pwd"); err == nil {
		t.Fatal("连接不存在应返回错误")
	}
	h := &ConnHandle{id: "c1", done: make(chan struct{})}
	m.conns["c1"] = h

	if ok, msg, err := m.ElevateSu("c1", "root;rm -rf /", "pwd"); ok || err != nil || !strings.Contains(msg, "非法字符") {
		t.Fatalf("非法用户名应被拒绝: ok=%v msg=%q err=%v", ok, msg, err)
	}
	if ok, msg, err := m.ElevateSu("c1", "root", ""); ok || err != nil || !strings.Contains(msg, "密码") {
		t.Fatalf("空密码应被拒绝: ok=%v msg=%q err=%v", ok, msg, err)
	}
}

// TestElevateSuBusy 终端正在执行提权(已有 su 输出观察)时拒绝重复触发。
func TestElevateSuBusy(t *testing.T) {
	m := &ConnManager{conns: make(map[string]*ConnHandle)}
	h := &ConnHandle{id: "c1", done: make(chan struct{})}
	m.conns["c1"] = h
	watch := h.expectSuPrompt()
	defer h.stopSuPrompt()
	_ = watch

	if ok, msg, err := m.ElevateSu("c1", "root", "pwd"); ok || err != nil || !strings.Contains(msg, "正在执行提权") {
		t.Fatalf("正在提权时应拒绝重复触发: ok=%v msg=%q err=%v", ok, msg, err)
	}
}

// TestElevateBySuWithoutTerminal 交互终端未就绪(无 stdin)时直接返回提示, 不写数据不 panic。
func TestElevateBySuWithoutTerminal(t *testing.T) {
	m := &ConnManager{conns: make(map[string]*ConnHandle)}
	h := &ConnHandle{id: "c1", done: make(chan struct{})}
	m.conns["c1"] = h
	ok, msg, err := m.ElevateSu("c1", "root", "pwd")
	if ok || err != nil || !strings.Contains(msg, "终端尚未就绪") {
		t.Fatalf("终端未就绪应返回提示: ok=%v msg=%q err=%v", ok, msg, err)
	}
}
