//go:build windows

package browserx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
)

// TestBrowserArgsProfileModes 验证 session 模式传 --user-data-dir, global 模式不传。
func TestBrowserArgsProfileModes(t *testing.T) {
	sessionArgs := browserArgs(`C:\data\profile`, 1080, false)
	joined := strings.Join(sessionArgs, " ")
	if !strings.Contains(joined, `--user-data-dir=C:\data\profile`) {
		t.Fatalf("session 模式应传 --user-data-dir, args=%v", sessionArgs)
	}
	if !strings.Contains(joined, "--proxy-server=socks5://127.0.0.1:1080") {
		t.Fatalf("应传 --proxy-server, args=%v", sessionArgs)
	}
	globalArgs := browserArgs("", 1080, true)
	for _, a := range globalArgs {
		if strings.HasPrefix(a, "--user-data-dir=") {
			t.Fatalf("global 模式不应传 --user-data-dir, args=%v", globalArgs)
		}
	}
	if !strings.Contains(strings.Join(globalArgs, " "), "--proxy-server=socks5://127.0.0.1:1080") {
		t.Fatalf("global 模式仍应指定代理, args=%v", globalArgs)
	}
}

// TestFindBrowserCustomChoice 验证自定义浏览器路径校验与显示名。
func TestFindBrowserCustomChoice(t *testing.T) {
	if _, _, err := findBrowser(Choice{Agent: model.BrowserAgentCustom}); err == nil || !strings.Contains(err.Error(), "自定义浏览器") {
		t.Fatalf("自定义路径为空应报错, got %v", err)
	}
	if _, _, err := findBrowser(Choice{Agent: model.BrowserAgentCustom, CustomPath: filepath.Join(t.TempDir(), "none.exe")}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("自定义路径不存在应报错, got %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("无法获取当前测试程序路径: %v", err)
	}
	bin, name, err := findBrowser(Choice{Agent: model.BrowserAgentCustom, CustomPath: "  " + exe + "  "})
	if err != nil {
		t.Fatalf("自定义路径为当前测试程序时应可用: %v", err)
	}
	if bin != exe || !strings.HasPrefix(name, "自定义(") {
		t.Fatalf("自定义浏览器结果异常: bin=%q name=%q", bin, name)
	}
	res := DetectBrowser(model.BrowserAgentCustom, exe)
	if !res.Found || res.Path != exe || res.Browser != name {
		t.Fatalf("DetectBrowser 结果异常: %+v", res)
	}
	bad := DetectBrowser(model.BrowserAgentCustom, "")
	if bad.Found || bad.Message == "" {
		t.Fatalf("无效选择应返回未找到与提示, got %+v", bad)
	}
}

// TestIsProcessRunning 验证进程检测: 当前测试进程应为运行中, 不存在的进程名应为未运行。
func TestIsProcessRunning(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("无法获取当前测试程序路径: %v", err)
	}
	if !isProcessRunning(filepath.Base(exe)) {
		t.Fatalf("当前测试进程 %s 应被检测为运行中", filepath.Base(exe))
	}
	if isProcessRunning("tl-no-such-process-xyz.exe") {
		t.Fatal("不存在的进程名不应判定为运行中")
	}
	if isProcessRunning("") {
		t.Fatal("空进程名不应判定为运行中")
	}
}

// TestOpenGlobalProfileBlockedWhenBrowserRunning 验证日常 profile 模式在目标浏览器已运行时直接拦截。
func TestOpenGlobalProfileBlockedWhenBrowserRunning(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("无法获取当前测试程序路径: %v", err)
	}
	m := NewManager(Options{
		DataDir:   t.TempDir(),
		GetClient: func(string) *ssh.Client { return &ssh.Client{} },
		GetSettings: func() model.AppSettings {
			return model.AppSettings{BrowserAgent: model.BrowserAgentCustom, BrowserCustomPath: exe}
		},
	})
	// 非法 profile 模式应被拒绝。
	if _, err := m.Open("s1", false, "weird"); err == nil || !strings.Contains(err.Error(), "不支持的浏览器 profile 模式") {
		t.Fatalf("非法 profile 模式应报错, got %v", err)
	}
	// 目标浏览器(此处用当前测试进程模拟)运行中, global 模式应提示先完全退出。
	_, err = m.Open("s1", false, model.BrowserProfileGlobal)
	if err == nil || !strings.Contains(err.Error(), "请先完全退出该浏览器再打开") {
		t.Fatalf("global 模式浏览器运行中应拦截并提示, got %v", err)
	}
	if m.Status("s1").Running {
		t.Fatal("被拦截后不应创建运行实例")
	}
}
