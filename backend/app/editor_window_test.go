package app

import (
	"errors"
	"testing"

	"termlink/backend/model"
)

// fakeEditorWindow 在管理表里登记一个无真实原生窗口的编辑窗口, 用于测试上下文路由与状态。
func fakeEditorWindow(m *editorWindowManager, name, connID, sessionID, remotePath string) *editorWindow {
	ew := &editorWindow{
		key:        connID + "|" + remotePath,
		name:       name,
		connID:     connID,
		sessionID:  sessionID,
		remotePath: remotePath,
		title:      "TermLink 编辑器 - " + remotePath,
	}
	m.byKey[ew.key] = ew
	m.byName[name] = ew
	return ew
}

func TestSftpOpenEditorWindowValidation(t *testing.T) {
	a := &App{}
	if _, err := a.SftpOpenEditorWindow("conn-1", "sess-1", "/a.txt"); err == nil {
		t.Fatal("未初始化编辑器管理器时应返回错误")
	}

	a.editorWin = newEditorWindowManager()
	if _, err := a.SftpOpenEditorWindow("", "sess-1", "/a.txt"); err == nil {
		t.Fatal("连接 id 为空时应返回错误")
	}
	if _, err := a.SftpOpenEditorWindow("conn-1", "sess-1", ""); err == nil {
		t.Fatal("远端路径为空时应返回错误")
	}
	// 单元测试环境没有 Wails 应用实例: 打开新窗口应返回明确错误而不是崩溃。
	if _, err := a.SftpOpenEditorWindow("conn-1", "sess-1", "/a.txt"); !errors.Is(err, errNoService) {
		t.Fatalf("无应用实例时应返回 errNoService, got %v", err)
	}
}

func TestEditorWindowInfoAndDirty(t *testing.T) {
	m := newEditorWindowManager()
	ew := fakeEditorWindow(m, "editor-1", "conn-1", "sess-1", "/etc/hosts")

	a := &App{editorWin: m}
	info, err := a.EditorInfo("editor-1")
	if err != nil {
		t.Fatalf("读取编辑窗口上下文失败: %v", err)
	}
	if info.ConnID != "conn-1" || info.SessionID != "sess-1" || info.RemotePath != "/etc/hosts" {
		t.Fatalf("上下文不符: %+v", info)
	}
	if _, err := a.EditorInfo("missing"); !errors.Is(err, errEditorWindowMissing) {
		t.Fatalf("未知窗口应返回 errEditorWindowMissing, got %v", err)
	}

	a.EditorSetDirty("editor-1", true)
	if !ew.dirty {
		t.Fatal("SetDirty(true) 未生效")
	}
	a.EditorSetDirty("editor-1", false)
	if ew.dirty {
		t.Fatal("SetDirty(false) 未生效")
	}
	// 未知窗口的 SetDirty 应静默忽略。
	a.EditorSetDirty("missing", true)
}

func TestEditorReadSaveUsesWindowContext(t *testing.T) {
	m := newEditorWindowManager()
	fakeEditorWindow(m, "editor-1", "conn-real", "sess-1", "/real/path.txt")
	a := &App{editorWin: m}

	if _, err := a.EditorReadFile("missing", 1024); !errors.Is(err, errEditorWindowMissing) {
		t.Fatalf("未知窗口读取应返回 errEditorWindowMissing, got %v", err)
	}
	if _, err := a.EditorSaveFile("missing", model.SftpSaveRequest{}); !errors.Is(err, errEditorWindowMissing) {
		t.Fatalf("未知窗口保存应返回 errEditorWindowMissing, got %v", err)
	}

	// 读写走既有实现: 未初始化 SSH 服务时返回 errNoService, 证明上下文校验通过后进入业务逻辑。
	if _, err := a.EditorReadFile("editor-1", 1024); !errors.Is(err, errNoService) {
		t.Fatalf("读取应进入 readSftpText 并返回 errNoService, got %v", err)
	}
	if _, err := a.EditorSaveFile("editor-1", model.SftpSaveRequest{ConnID: "evil", RemotePath: "/evil"}); !errors.Is(err, errNoService) {
		t.Fatalf("保存应进入 saveSftpText 并返回 errNoService, got %v", err)
	}
}

func TestEditorConfirmCloseMissingWindow(t *testing.T) {
	a := &App{editorWin: newEditorWindowManager()}
	if err := a.EditorConfirmClose("missing"); !errors.Is(err, errEditorWindowMissing) {
		t.Fatalf("未知窗口确认关闭应返回 errEditorWindowMissing, got %v", err)
	}
	// 窗口记录存在但没有原生窗口句柄时同样返回错误。
	fakeEditorWindow(a.editorWin, "editor-1", "conn-1", "", "/a.txt")
	if err := a.EditorConfirmClose("editor-1"); !errors.Is(err, errEditorWindowMissing) {
		t.Fatalf("缺少原生窗口句柄时应返回 errEditorWindowMissing, got %v", err)
	}
}

func TestEditorWindowManagerRemove(t *testing.T) {
	m := newEditorWindowManager()
	ew := fakeEditorWindow(m, "editor-1", "conn-1", "", "/a.txt")
	m.remove(ew)
	if len(m.byKey) != 0 || len(m.byName) != 0 {
		t.Fatalf("移除后管理表应为空: byKey=%d byName=%d", len(m.byKey), len(m.byName))
	}
	if _, err := m.Info("editor-1"); !errors.Is(err, errEditorWindowMissing) {
		t.Fatalf("移除后应查不到窗口, got %v", err)
	}
}
