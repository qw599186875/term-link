package monitor

import (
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
	out := "Filesystem     1024-blocks      Used Available Capacity Mounted on\n/dev/sda1        20000000   8000000  12000000      40% /\nFilesystem     Inodes  IUsed IFree IUse% Mounted on\n/dev/sda1      2000000  200000 1800000   10% /\n"
	tot, used, dp, iUsed, iTot, iPct := parseDf(out)
	if tot != float64(20000000)/(1024*1024) || used != float64(8000000)/(1024*1024) || dp != 40 {
		t.Fatalf("tot=%v used=%v pct=%v", tot, used, dp)
	}
	if iTot != 2000000 || iUsed != 200000 || iPct != 10 {
		t.Fatalf("inode tot=%v used=%v pct=%v", iTot, iUsed, iPct)
	}
}

func TestParseProcesses(t *testing.T) {
	out := "   1     0 root     S       0.0  0.1  10000 2-03:22:00 /sbin/init\n 123    12 admin    R       2.5  1.2 200000 00:12:00 /usr/bin/top -b\n"
	list := parseProcesses(out)
	if len(list) != 2 {
		t.Fatalf("count=%d", len(list))
	}
	if list[1].PID != 123 || list[1].CPU != 2.5 || list[1].RssKB != 200000 {
		t.Fatalf("bad proc: %+v", list[1])
	}
	if list[1].Command != "/usr/bin/top -b" {
		t.Fatalf("cmd=%q", list[1].Command)
	}
}

func TestParseServices(t *testing.T) {
	out := "sshd.service loaded active running OpenSSH server daemon\nnginx.service loaded failed failed nginx\n"
	list := parseServices(out)
	if len(list) != 2 {
		t.Fatalf("count=%d", len(list))
	}
	if list[0].Name != "sshd" || list[0].ActiveState != "active" || list[0].SubState != "running" {
		t.Fatalf("bad svc: %+v", list[0])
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
