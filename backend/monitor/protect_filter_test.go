package monitor

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizeProcessFilter(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"   ", ""},
		{"  nginx  ", "nginx"},
		{"a\x00b\nc\t", "abc"},
		{"\x01\x02", ""},
		{strings.Repeat("x", 100), strings.Repeat("x", maxProcessFilterLen)},
		{"  " + strings.Repeat("y", 70) + "  ", strings.Repeat("y", maxProcessFilterLen)},
	}
	for _, c := range cases {
		if got := normalizeProcessFilter(c.in); got != c.want {
			t.Errorf("normalizeProcessFilter(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestProcessFilterRemoteCommandAndQuoting(t *testing.T) {
	fe := &fakeExec{}
	m := New(fe)
	// 含单引号与 shell 元字符的过滤词: 仅作为 awk 的 -v 参数以单引号安全传入, 不改变命令结构。
	filter := "  MyApp 'x; rm -rf /'  "
	if _, err := m.SampleWithFilter("s1", "c-filter-cmd", []string{"processes"}, true, filter); err != nil {
		t.Fatalf("按过滤词采集失败: %v", err)
	}
	var psCmd string
	for _, c := range fe.cmds {
		if strings.Contains(c, "ps -eo") {
			psCmd = c
		}
	}
	if psCmd == "" {
		t.Fatal("未执行 ps 命令")
	}
	wantPat := "awk -v pat=" + shellQuoteArg("MyApp 'x; rm -rf /'")
	if !strings.Contains(psCmd, wantPat) {
		t.Fatalf("过滤命令未安全携带过滤词: %s", psCmd)
	}
	if strings.Index(psCmd, "awk -v pat=") > strings.Index(psCmd, "| head -n") {
		t.Fatalf("过滤必须在 head 截断之前执行: %s", psCmd)
	}
	if !strings.HasSuffix(psCmd, fmt.Sprintf("head -n %d", maxProcesses+1)) {
		t.Fatalf("过滤后截断上限异常: %s", psCmd)
	}
	// 空过滤词时不追加 awk
	fe2 := &fakeExec{}
	if _, err := New(fe2).SampleWithFilter("s1", "c-filter-none", []string{"processes"}, true, ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range fe2.cmds {
		if strings.Contains(c, "ps -eo") && strings.Contains(c, "awk") {
			t.Fatalf("空过滤词不应追加 awk: %s", c)
		}
	}
}

// emptyProcessExec 对进程采集返回空输出, 模拟过滤后无匹配。
type emptyProcessExec struct {
	mu   sync.Mutex
	cmds []string
}

func (e *emptyProcessExec) ExecOutput(_ string, cmd string) (string, error) {
	e.mu.Lock()
	e.cmds = append(e.cmds, cmd)
	e.mu.Unlock()
	if strings.Contains(cmd, "ps -eo") {
		return "", nil
	}
	return "", errors.New("not found")
}

func TestProcessFilterEmptyResultIsNotUnavailable(t *testing.T) {
	ee := &emptyProcessExec{}
	m := New(ee)
	snap, err := m.SampleWithFilter("s1", "c-filter-empty", []string{"processes"}, true, "zzz-no-such-proc")
	if err != nil {
		t.Fatalf("过滤无匹配不应返回错误: %v", err)
	}
	if len(snap.Processes) != 0 {
		t.Fatalf("应返回空进程列表: %+v", snap.Processes)
	}
	for _, s := range snap.Unavailable {
		if s == "processes" {
			t.Fatalf("带过滤词无匹配不应标记进程段不可用: %+v", snap.UnavailableDetail)
		}
	}
	// 无过滤词且无输出时仍应标记进程段不可用(保持原有语义)
	snap2, err := m.SampleWithFilter("s1", "c-filter-empty", []string{"processes"}, true, "")
	if err != nil {
		t.Fatalf("无过滤空输出返回错误: %v", err)
	}
	marked := false
	for _, s := range snap2.Unavailable {
		if s == "processes" {
			marked = true
		}
	}
	if !marked {
		t.Fatalf("无过滤且无输出时应标记进程段不可用: %+v", snap2.UnavailableDetail)
	}
}

func TestPartCacheKeyDistinguishesFilter(t *testing.T) {
	if partCacheKey("c", "processes", "") != "c|processes" {
		t.Fatalf("无过滤 key 异常: %s", partCacheKey("c", "processes", ""))
	}
	a := partCacheKey("c", "processes", "nginx")
	b := partCacheKey("c", "processes", "php")
	if a == b || a == partCacheKey("c", "processes", "") {
		t.Fatalf("不同过滤词应使用不同缓存 key: %s %s", a, b)
	}
	if partCacheKey("c", "cpu", "nginx") != "c|cpu" {
		t.Fatalf("非进程段不应带过滤词: %s", partCacheKey("c", "cpu", "nginx"))
	}
}

// concurrencyExec 记录远端命令的最大并发数(模拟慢主机/受限通道)。
type concurrencyExec struct {
	mu      sync.Mutex
	active  int
	maxSeen int
	calls   int
}

func (c *concurrencyExec) ExecOutput(_ string, cmd string) (string, error) {
	c.mu.Lock()
	c.active++
	c.calls++
	if c.active > c.maxSeen {
		c.maxSeen = c.active
	}
	c.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	c.mu.Lock()
	c.active--
	c.mu.Unlock()
	switch {
	case strings.Contains(cmd, "/proc/stat"):
		return "cpu  100 0 100 800 0 0 0 0\ncpu0 100 0 100 800 0 0 0 0\n", nil
	case strings.Contains(cmd, "meminfo"):
		return "MemTotal: 1000000 kB\nMemAvailable: 500000 kB\n", nil
	case strings.Contains(cmd, "/proc/uptime"):
		return "100.0 50.0\n0.10 0.20 0.30 1/100 1\n", nil
	case strings.Contains(cmd, "df -kPT"):
		return "Filesystem Type 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 ext4 100000 50000 50000 50% /\n", nil
	case strings.Contains(cmd, "df -iP"):
		return "Filesystem Inodes IUsed IFree IUse% Mounted on\n/dev/sda1 1000 100 900 10% /\n", nil
	case strings.Contains(cmd, "/proc/net/dev"):
		return "1000 2000\n", nil
	}
	return "", nil
}

func TestSampleLimitsConcurrentPartsPerConn(t *testing.T) {
	ce := &concurrencyExec{}
	snap, err := New(ce).SampleWithFilter("s1", "c-concurrency-limit", nil, true, "")
	if err != nil {
		t.Fatalf("基础采样失败: %v", err)
	}
	if snap.MemTotalMB <= 0 {
		t.Fatalf("应采集到内存数据: %+v", snap)
	}
	if ce.maxSeen > maxConcurrentPartsPerConn {
		t.Fatalf("单连接采集并发超过上限: max=%d limit=%d", ce.maxSeen, maxConcurrentPartsPerConn)
	}
	if ce.maxSeen < 2 {
		t.Fatalf("采集应存在并发, 实测 max=%d", ce.maxSeen)
	}
}

// inspectExec 返回指定单进程查询输出。
type inspectExec struct {
	out string
	err error
	cmd string
}

func (i *inspectExec) ExecOutput(_ string, cmd string) (string, error) {
	i.cmd = cmd
	return i.out, i.err
}

func TestInspectProcessAndProtection(t *testing.T) {
	// 受保护: sshd
	ie := &inspectExec{out: "  321     1 root     sshd\n"}
	info, found, err := InspectProcess(ie, "c1", 321)
	if err != nil || !found {
		t.Fatalf("查询进程失败: found=%v err=%v", found, err)
	}
	if !info.Protected || info.ProtectReason == "" || info.PID != 321 || info.PPID != 1 || info.Name != "sshd" {
		t.Fatalf("sshd 应标记受保护: %+v", info)
	}
	if !strings.Contains(ie.cmd, "-p 321") {
		t.Fatalf("应按 PID 查询: %s", ie.cmd)
	}
	// 普通进程
	ie2 := &inspectExec{out: " 4321  1000 app      java\n"}
	info2, found, err := InspectProcess(ie2, "c1", 4321)
	if err != nil || !found {
		t.Fatalf("查询普通进程失败: found=%v err=%v", found, err)
	}
	if info2.Protected || info2.ProtectReason != "" {
		t.Fatalf("普通进程不应受保护: %+v", info2)
	}
	// 不存在
	ie3 := &inspectExec{out: ""}
	_, found, err = InspectProcess(ie3, "c1", 999)
	if err != nil || found {
		t.Fatalf("不存在的进程应返回 found=false: found=%v err=%v", found, err)
	}
	// 执行错误向上传递
	ie4 := &inspectExec{err: errors.New("sshx: 连接不存在")}
	if _, _, err := InspectProcess(ie4, "c1", 1); err == nil {
		t.Fatal("执行器错误应向上返回")
	}
}

func TestProtectedProcessReasonAndParsing(t *testing.T) {
	cases := []struct {
		pid, ppid uint32
		name      string
		want      bool
	}{
		{1, 0, "systemd", true},
		{2, 0, "kthreadd", true},
		{50, 2, "kworker/0:1", true},
		{60, 0, "swapper", true},
		{100, 1, "sshd", true},
		{101, 1, "dbus-daemon", true},
		{102, 1, "NetworkManager", true},
		{103, 1, "systemd-journal", true},
		{104, 1, "myapp", false},
		{105, 1, "nginx", false},
		{300, 2, "[kthreadd]", true},
	}
	for _, c := range cases {
		reason := ProtectedProcessReason(c.pid, c.ppid, c.name)
		if (reason != "") != c.want {
			t.Errorf("ProtectedProcessReason(%d,%d,%q)=%q want protected=%v", c.pid, c.ppid, c.name, reason, c.want)
		}
	}

	// parseProcesses 应写入保护标记
	out := "" +
		"    1     0 root     systemd          Ss   0.0  0.1   1000   2000 10:00:00 /sbin/init\n" +
		"   88     1 root     sshd             Ss   0.0  0.2   2000   3000 09:00:00 sshd: /usr/sbin/sshd -D\n" +
		"  500     1 app      nginx            S    0.1  0.3   3000   4000 01:00:00 nginx: worker process\n"
	list := parseProcesses(out)
	if len(list) != 3 {
		t.Fatalf("解析进程数错误: %d", len(list))
	}
	if !list[0].Protected || !list[1].Protected {
		t.Fatalf("systemd/sshd 应受保护: %+v", list)
	}
	if list[2].Protected || list[2].ProtectReason != "" {
		t.Fatalf("nginx 不应受保护: %+v", list[2])
	}
}

func TestProtectedServiceReasonAndParsing(t *testing.T) {
	cases := []struct {
		unit string
		want bool
	}{
		{"ssh", true},
		{"ssh.service", true},
		{"sshd", true},
		{"ssh@1.service", true},
		{"systemd-journald", true},
		{"systemd-logind.service", true},
		{"NetworkManager", true},
		{"dbus", true},
		{"myapp", false},
		{"nginx", false},
	}
	for _, c := range cases {
		got := ProtectedServiceReason(c.unit)
		if (got != "") != c.want {
			t.Errorf("ProtectedServiceReason(%q)=%q want protected=%v", c.unit, got, c.want)
		}
	}

	svcOut := "" +
		"ssh.service loaded active running OpenBSD Secure Shell server\n" +
		"myapp.service loaded active running My Application\n" +
		"systemd-journald.service loaded active running Journal Service\n"
	list := parseServices(svcOut, "")
	if len(list) != 3 {
		t.Fatalf("解析服务数错误: %d", len(list))
	}
	got := map[string]bool{}
	for _, s := range list {
		got[s.Name] = s.Protected && s.ProtectReason != ""
	}
	if !got["ssh"] || !got["systemd-journald"] || got["myapp"] {
		t.Fatalf("服务保护标记错误: %+v", list)
	}
}
