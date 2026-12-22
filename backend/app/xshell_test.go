package app

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"termlink/backend/events"
	"termlink/backend/model"
)

// writeTestXsh 在临时目录写入 xsh 文件(UTF-8 文本即可被解析器识别)。
func writeTestXsh(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("写入 xsh 文件失败: %v", err)
	}
	return p
}

func newXshellTestApp() (*App, *[]string) {
	calls := make([]string, 0, 2)
	a := &App{emit: func(name string, _ any) {
		calls = append(calls, name)
	}}
	return a, &calls
}

func TestHandleXshellArgsEnqueueAndTake(t *testing.T) {
	dir := t.TempDir()
	content := strings.Join([]string{
		"[CONNECTION]",
		"Description=堡垒机测试",
		"Protocol=SSH",
		"Host=127.0.0.1",
		"Port=64187",
		"SendKeepAlive=1",
		"KeepAliveInterval=50",
		"[CONNECTION:AUTHENTICATION]",
		"UserName=ops",
		"AuthMethodList=01",
		"[CONNECTION:SSH]",
		"InitRemoteDirectory=/opt/app",
		"[SessionInfo]",
		"Version=7.1",
	}, "\n")
	xshPath := writeTestXsh(t, dir, "堡垒机.xsh", content)

	a, calls := newXshellTestApp()
	a.HandleXshellArgs([]string{"TermLink.exe", xshPath}, dir)

	if len(*calls) != 1 || (*calls)[0] != events.XshellOpen {
		t.Fatalf("应推送 %s 事件: %v", events.XshellOpen, *calls)
	}
	launches := a.XshellTakeLaunches()
	if len(launches) != 1 {
		t.Fatalf("应入队 1 条记录: %+v", launches)
	}
	l := launches[0]
	if l.SourcePath != xshPath || l.Error != "" {
		t.Fatalf("启动记录异常: %+v", l)
	}
	s := l.Session
	if !strings.HasPrefix(s.ID, "xsh-") || s.Name != "堡垒机测试" || s.Protocol != "ssh" {
		t.Fatalf("临时会话基础字段异常: %+v", s)
	}
	if s.Host != "127.0.0.1" || s.Port != 64187 || s.Username != "ops" || s.AuthMethod != "password" {
		t.Fatalf("临时会话连接字段异常: %+v", s)
	}
	if s.SftpInitialDir != "/opt/app" {
		t.Fatalf("SFTP 初始目录应取自 InitRemoteDirectory: %q", s.SftpInitialDir)
	}
	if s.KeepAliveMode != model.KeepAliveCustom || s.KeepAliveInterval != 50 {
		t.Fatalf("保活配置异常: mode=%q interval=%d", s.KeepAliveMode, s.KeepAliveInterval)
	}
	if s.FolderPath != "/" || s.CreatedAt == "" || s.UpdatedAt == "" {
		t.Fatalf("会话默认字段异常: %+v", s)
	}

	// 取出后应清空, 再次取返回非 nil 空切片
	again := a.XshellTakeLaunches()
	if again == nil || len(again) != 0 {
		t.Fatalf("取出后队列应清空: %#v", again)
	}
}

func TestHandleXshellArgsRelativeAndMultiple(t *testing.T) {
	dir := t.TempDir()
	writeTestXsh(t, dir, "a.xsh", "[CONNECTION]\nHost=10.0.0.1\nPort=2201\n")
	writeTestXsh(t, dir, "b.xsh", "[CONNECTION]\nHost=10.0.0.2\nPort=2202\n")

	a, calls := newXshellTestApp()
	// 相对路径按 cwd 解析, 多次调用合并入队
	a.HandleXshellArgs([]string{"TermLink.exe", "a.xsh"}, dir)
	a.HandleXshellArgs([]string{"TermLink.exe", filepath.Join(dir, "b.xsh")}, dir)

	if len(*calls) != 2 {
		t.Fatalf("两次带 xsh 参数调用应推送两次事件: %v", *calls)
	}
	launches := a.XshellTakeLaunches()
	if len(launches) != 2 {
		t.Fatalf("应合并为 2 条记录: %+v", launches)
	}
	if launches[0].Session.Host != "10.0.0.1" || launches[0].Session.Port != 2201 {
		t.Fatalf("第一条会话异常: %+v", launches[0].Session)
	}
	if launches[1].Session.Host != "10.0.0.2" || launches[1].Session.Port != 2202 {
		t.Fatalf("第二条会话异常: %+v", launches[1].Session)
	}
	// 无 xsh 参数的调用不应入队也不应推送事件
	before := len(*calls)
	a.HandleXshellArgs([]string{"TermLink.exe", "--help", "abc.txt"}, dir)
	if len(*calls) != before {
		t.Fatalf("无 xsh 参数不应推送事件")
	}
	if got := a.XshellTakeLaunches(); len(got) != 0 {
		t.Fatalf("无 xsh 参数不应入队: %+v", got)
	}
}

func TestHandleXshellArgsErrorsAndWarnings(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "not-found.xsh")
	telnetPath := writeTestXsh(t, dir, "telnet.xsh", "[CONNECTION]\nProtocol=TELNET\nHost=10.0.0.9\nPort=23\n")
	badPath := writeTestXsh(t, dir, "bad.xsh", "this is not an xsh file")
	// 40 字节全 0 的 Base64 作为密码密文: 校验必然不通过, 触发密码告警但不阻断解析
	warnPath := writeTestXsh(t, dir, "warn.xsh",
		"[CONNECTION]\nHost=10.0.0.8\nPort=22\n[CONNECTION:AUTHENTICATION]\nUserName=ops\nPassword="+
			base64.StdEncoding.EncodeToString(make([]byte, 40))+"\n")

	a, calls := newXshellTestApp()
	a.HandleXshellArgs([]string{"TermLink.exe", missing, telnetPath, badPath, warnPath}, dir)
	if len(*calls) != 1 {
		t.Fatalf("应推送 1 次事件: %v", *calls)
	}
	launches := a.XshellTakeLaunches()
	if len(launches) != 4 {
		t.Fatalf("应入队 4 条记录(含错误): %+v", launches)
	}

	if launches[0].Error == "" || !strings.Contains(launches[0].Error, "读取 xsh 文件失败") {
		t.Fatalf("不存在的文件应记录读取失败: %+v", launches[0])
	}
	if launches[1].Error == "" || !strings.Contains(launches[1].Error, "暂不支持 Xshell 协议 TELNET") {
		t.Fatalf("TELNET 协议应记录不支持提示: %+v", launches[1])
	}
	if launches[2].Error == "" || !strings.Contains(launches[2].Error, "不是有效的 xsh") {
		t.Fatalf("非法 xsh 应记录解析失败: %+v", launches[2])
	}
	if launches[3].Error != "" {
		t.Fatalf("密码不可解密的 xsh 仍应可打开并提示警告: %+v", launches[3])
	}
	if launches[3].Session.Password != "" || !strings.Contains(launches[3].Warning, "密码无法自动解密") {
		t.Fatalf("密码不可用时应留空并给出警告: pwd=%q warning=%q", launches[3].Session.Password, launches[3].Warning)
	}
	if launches[3].Session.Host != "10.0.0.8" || launches[3].Session.Username != "ops" {
		t.Fatalf("警告场景会话字段异常: %+v", launches[3].Session)
	}
}
