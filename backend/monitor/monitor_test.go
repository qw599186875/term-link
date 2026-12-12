package monitor

import (
	"errors"
	"strings"
	"testing"
)

func TestParseMeminfo(t *testing.T) {
	out := "MemTotal:       16000000 kB\nMemFree:         2000000 kB\nMemAvailable:    4000000 kB\nBuffers:          500000 kB\nCached:          3000000 kB\nSwapTotal:        2000000 kB\nSwapFree:        1800000 kB\n"
	total, used, avail, _, _, swapTotal, swapUsed, memPct, swapPct := parseMeminfo(out)
	if total != float64(16000000)/1024 {
		t.Fatalf("total=%v want %v", total, float64(16000000)/1024)
	}
	if used != float64(16000000-4000000)/1024 {
		t.Fatalf("used=%v", used)
	}
	if avail != float64(4000000)/1024 {
		t.Fatalf("avail=%v", avail)
	}
	if memPct <= 0 || memPct > 100 {
		t.Fatalf("memPct=%v", memPct)
	}
	if swapTotal != float64(2000000)/1024 || swapUsed != float64(200000)/1024 || swapPct != 10 {
		t.Fatalf("swap total=%v used=%v pct=%v", swapTotal, swapUsed, swapPct)
	}
}

func TestParseDf(t *testing.T) {
	// df -kPT: 多挂载点 + 伪文件系统过滤
	out := "Filesystem     Type 1024-blocks    Used Available Capacity Mounted on\n" +
		"/dev/sda1      ext4  20000000 8000000  12000000      40% /\n" +
		"/dev/sda2      ext4   5000000 2500000   2500000      50% /boot\n" +
		"/dev/sda3      ext4  10000000 1000000   9000000      10% /home\n" +
		"proc           proc          0       0         0       - /proc\n" +
		"tmpfs          tmpfs   100000 10000     90000      10% /run\n"
	tot, used, dp, disks := parseDfAll(out)
	if tot != float64(20000000)/(1024*1024) || used != float64(8000000)/(1024*1024) || dp != 40 {
		t.Fatalf("tot=%v used=%v pct=%v", tot, used, dp)
	}
	if len(disks) != 3 {
		t.Fatalf("disks=%d want 3(过滤伪文件系统)", len(disks))
	}
	if disks[0].Mount != "/" || disks[1].Mount != "/boot" || disks[2].Mount != "/home" {
		t.Fatalf("bad mounts: %+v", disks)
	}
	// 根分区 inode
	inodeOut := "Filesystem Inodes IUsed IFree IUse% Mounted on\n/dev/sda1 2000000 200000 1800000 10% /\n"
	iUsed, iTot, iPct := parseRootInode(inodeOut)
	if iTot != 2000000 || iUsed != 200000 || iPct != 10 {
		t.Fatalf("inode tot=%v used=%v pct=%v", iTot, iUsed, iPct)
	}
}

func TestParseDfSingleFs(t *testing.T) {
	// 只有根分区的常见场景(容器/最小系统)
	out := "Filesystem     Type 1024-blocks    Used Available Capacity Mounted on\n" +
		"/dev/root      ext4  50000000 20000000  30000000      40% /\n" +
		"tmpfs          tmpfs  1024000  512000    512000      50% /dev/shm\n"
	tot, used, dp, disks := parseDfAll(out)
	if tot != float64(50000000)/(1024*1024) || used != float64(20000000)/(1024*1024) || dp != 40 {
		t.Fatalf("root tot=%v used=%v pct=%v", tot, used, dp)
	}
	if len(disks) != 1 {
		t.Fatalf("disks=%d want 1", len(disks))
	}
}

func TestParseProcesses(t *testing.T) {
	// 列: pid user comm stat pcpu pmem rss etime cmd
	out := "   1 root     systemd  S       0.0  0.1  10000 2-03:22:00 /sbin/init splash\n" +
		" 123 admin    top      R       2.5  1.2 200000 00:12:00 /usr/bin/top -b\n" +
		"sh: ps: command not found\n"
	list := parseProcesses(out)
	if len(list) != 2 {
		t.Fatalf("count=%d want 2(非数据行应跳过)", len(list))
	}
	if list[1].PID != 123 || list[1].CPU != 2.5 || list[1].RssKB != 200000 {
		t.Fatalf("bad proc: %+v", list[1])
	}
	if list[1].Name != "top" || list[1].User != "admin" {
		t.Fatalf("进程名/用户解析错误: %+v", list[1])
	}
	if list[1].Command != "/usr/bin/top -b" {
		t.Fatalf("cmd=%q", list[1].Command)
	}
}

func TestParseServices(t *testing.T) {
	// list-units: 运行态; list-unit-files: 自启态(合并)
	units := "sshd.service loaded active running OpenSSH server daemon\nnginx.service loaded failed failed nginx\n"
	files := "sshd.service enabled\nnginx.service disabled\n"
	list := parseServices(units, files)
	if len(list) != 2 {
		t.Fatalf("count=%d", len(list))
	}
	if list[0].Name != "sshd" || list[0].ActiveState != "active" || list[0].SubState != "running" {
		t.Fatalf("bad svc: %+v", list[0])
	}
	if list[0].Enabled != "enabled" || list[1].Enabled != "disabled" {
		t.Fatalf("enabled 合并错误: %+v", list)
	}
}

func TestParseServicesInstanceSuffix(t *testing.T) {
	// 实例化服务(dbus@org.freedesktop.systemd1)去 @实例 后缀后再合并
	units := "dbus@org.freedesktop.systemd1.service loaded active running D-Bus System Message Bus\n"
	files := "dbus@.service enabled\n"
	list := parseServices(units, files)
	if len(list) != 1 {
		t.Fatalf("count=%d", len(list))
	}
	if list[0].Name != "dbus" || list[0].Enabled != "enabled" {
		t.Fatalf("instance 后缀处理错误: %+v", list[0])
	}
}

func TestParseServicesNoUnitFiles(t *testing.T) {
	// 无 list-unit-files 输出时(权限/精简系统) enabled 应为空串, 不影响运行态字段
	units := "sshd.service loaded active running OpenSSH server daemon\n"
	list := parseServices(units, "")
	if len(list) != 1 || list[0].Name != "sshd" || list[0].Enabled != "" {
		t.Fatalf("no-unit-files: %+v", list)
	}
}

func TestParseServicesIgnoresNoise(t *testing.T) {
	// 非 systemd 系统上 systemctl 不存在时输出报错文本, 不能解析成服务。
	units := "sh: systemctl: command not found\n"
	if list := parseServices(units, ""); len(list) != 0 {
		t.Fatalf("噪声输出应被过滤: %+v", list)
	}
}

func TestCpuDelta(t *testing.T) {
	line := "cpu  100 0 100 800 0 0 0 0\ncpu0 100 0 100 800 0 0 0 0\n"
	a, err := parseStat(line)
	if err != nil {
		t.Fatal(err)
	}
	line2 := "cpu  200 0 200 800 0 0 0 0\ncpu0 200 0 200 800 0 0 0 0\n"
	b, err := parseStat(line2)
	if err != nil {
		t.Fatal(err)
	}
	overall, cores := cpuDelta(a, b)
	if overall != 100 {
		t.Fatalf("overall=%v want 100", overall)
	}
	if len(cores) != 1 || cores[0] != 100 {
		t.Fatalf("cores=%v", cores)
	}
}

// fakeExec 让 /proc/stat 与 meminfo 成功、其余命令失败, 模拟受限容器/权限不足。
type fakeExec struct{ allFail bool }

func (f *fakeExec) ExecOutput(_ string, cmd string) (string, error) {
	if !f.allFail {
		switch {
		case strings.Contains(cmd, "/proc/stat"):
			return "cpu  100 0 100 800 0 0 0 0\ncpu0 100 0 100 800 0 0 0 0\n", nil
		case strings.Contains(cmd, "meminfo"):
			return "MemTotal: 1000000 kB\nMemAvailable: 500000 kB\n", nil
		}
	}
	return "", errors.New("permission denied")
}

// TestSamplePartialUnavailable 部分指标失败时仍返回快照并标记 unavailable。
func TestSamplePartialUnavailable(t *testing.T) {
	m := New(&fakeExec{})
	snap, err := m.Sample("s1", "c1")
	if err != nil {
		t.Fatalf("部分失败不应返回错误: %v", err)
	}
	if snap.MemTotalMB <= 0 {
		t.Fatalf("内存指标应可用: %+v", snap)
	}
	got := map[string]bool{}
	for _, s := range snap.Unavailable {
		got[s] = true
	}
	for _, want := range []string{"disk", "inode", "network", "processes", "services", "uptime"} {
		if !got[want] {
			t.Fatalf("缺少 unavailable 标记 %q: %v", want, snap.Unavailable)
		}
	}
	if got["cpu"] || got["memory"] {
		t.Fatalf("可用指标不应被标记: %v", snap.Unavailable)
	}
}

// TestSampleAllFail 所有命令失败(连接不可用)时返回错误, 由上层显示断开。
func TestSampleAllFail(t *testing.T) {
	m := New(&fakeExec{allFail: true})
	if _, err := m.Sample("s1", "c1"); err == nil {
		t.Fatal("全部失败应返回错误")
	}
}
