// Package monitor 远程(经 SSH)资源监控采集: CPU/内存/磁盘/网络/负载 + 进程与服务。
package monitor

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"
	"time"

	"termlink/backend/model"
)

// Executor 远程执行命令接口(由 sshx.ConnManager 适配)。
type Executor interface {
	ExecOutput(connID, command string) (string, error)
}

// Monitor 采集器。
type Monitor struct {
	exec Executor
}

func New(exec Executor) *Monitor { return &Monitor{exec: exec} }

func (m *Monitor) run(connID, cmd string) (string, error) {
	if m.exec == nil {
		return "", fmt.Errorf("监控执行器未初始化")
	}
	return m.exec.ExecOutput(connID, cmd)
}

// Sample 采集一次完整快照(约需执行多次命令, 采样间隔 300ms 计算速率)。
func (m *Monitor) Sample(sessionID, connID string) (*model.MonitorSnapshot, error) {
	snap := &model.MonitorSnapshot{SessionID: sessionID, Timestamp: time.Now().UTC().Format(time.RFC3339)}

	// ---- CPU ----
	cpu1, err := m.readCPULines(connID)
	if err != nil {
		return nil, err
	}
	time.Sleep(300 * time.Millisecond)
	cpu2, err := m.readCPULines(connID)
	if err != nil {
		return nil, err
	}
	snap.CPUPercent, snap.CPUCores = cpuDelta(cpu1, cpu2)

	// ---- 内存 ----
	mem, err := m.run(connID, "cat /proc/meminfo")
	if err != nil {
		return nil, err
	}
	snap.MemTotalMB, snap.MemUsedMB, snap.MemAvailableMB, snap.MemBuffersMB, snap.MemCachedMB,
		snap.MemSwapTotalMB, snap.MemSwapUsedMB, snap.MemPercent, snap.MemSwapPercent = parseMeminfo(mem)

	// ---- 负载与运行时长 ----
	up, err := m.run(connID, "cat /proc/uptime /proc/loadavg")
	if err == nil {
		snap.UptimeSecs, snap.Load1, snap.Load5, snap.Load15 = parseUptimeLoad(up)
	}

	// ---- 磁盘(根分区) ----
	df, err := m.run(connID, "df -kP / && df -iP /")
	if err == nil {
		tot, usedGb, diskPct, iUsed, iTot, iPct := parseDf(df)
		snap.DiskTotalGB, snap.DiskUsedGB, snap.DiskPercent = tot, usedGb, diskPct
		snap.DiskInodeUsed, snap.DiskInodeTotal = uint64(iUsed), uint64(iTot)
		snap.DiskInodePercent = iPct
	}

	// ---- 网络(两次采样算速率) ----
	n1, err := m.run(connID, "awk '{srx+=$2; stx+=$10} END {print srx, stx}' /proc/net/dev")
	if err == nil {
		time.Sleep(300 * time.Millisecond)
		n2, err2 := m.run(connID, "awk '{srx+=$2; stx+=$10} END {print srx, stx}' /proc/net/dev")
		if err2 == nil {
			snap.NetRxTotal, snap.NetTxTotal, snap.NetRxRate, snap.NetTxRate = netDelta(n1, n2, 300)
		}
	}

	// ---- 进程(CPU 降序前 60) ----
	ps, err := m.run(connID, "ps -eo pid,ppid,user,stat,pcpu,pmem,rss,etime,cmd --no-headers 2>/dev/null | head -n 60")
	if err == nil {
		snap.Processes = parseProcesses(ps)
	}

	// ---- systemd 服务 ----
	svc, err := m.run(connID, "systemctl list-units --type=service --no-pager --no-legend 2>/dev/null | head -n 120")
	if err == nil {
		snap.Services = parseServices(svc)
	}
	return snap, nil
}

func (m *Monitor) readCPULines(connID string) (map[int]cpuTimes, error) {
	out, err := m.run(connID, "cat /proc/stat")
	if err != nil {
		return nil, err
	}
	return parseStat(out)
}

// ---- 解析实现 ----

type cpuTimes struct{ user, nice, system, idle, iowait, irq, softirq, steal uint64 }

func parseStat(out string) (map[int]cpuTimes, error) {
	// 聚合行 "cpu" 使用特殊键 cpuAggKey, 各核心 "cpuN" 使用 N-1(0 起)
	res := map[int]cpuTimes{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 {
			continue
		}
		idx := -1
		if f[0] == "cpu" {
			idx = cpuAggKey
		} else if strings.HasPrefix(f[0], "cpu") {
			if v, err := strconv.Atoi(f[0][3:]); err == nil {
				idx = v // cpu0 -> 0, cpu1 -> 1 …
			}
		}
		if idx < 0 {
			continue
		}
		num := func(s string) uint64 {
			v, _ := strconv.ParseUint(s, 10, 64)
			return v
		}
		// 字段: user nice system idle iowait irq softirq steal
		ct := cpuTimes{user: num(f[1]), nice: num(f[2]), system: num(f[3]), idle: num(f[4])}
		if len(f) > 5 {
			ct.iowait = num(f[5])
		}
		if len(f) > 6 {
			ct.irq = num(f[6])
		}
		if len(f) > 7 {
			ct.softirq = num(f[7])
		}
		if len(f) > 8 {
			ct.steal = num(f[8])
		}
		res[idx] = ct
	}
	if len(res) == 0 {
		return nil, fmt.Errorf("无法解析 /proc/stat")
	}
	return res, nil
}

// cpuAggKey 聚合行在 map 中的特殊键。
const cpuAggKey = 1 << 29

func cpuDelta(a, b map[int]cpuTimes) (float64, []float64) {
	total := func(c cpuTimes) uint64 {
		return c.user + c.nice + c.system + c.idle + c.iowait + c.irq + c.softirq + c.steal
	}
	busy := func(c cpuTimes) uint64 { return c.user + c.nice + c.system + c.iowait + c.irq + c.softirq + c.steal }
	cores := []float64{}
	var overall float64
	if a0, ok := a[cpuAggKey]; ok {
		if b0, ok2 := b[cpuAggKey]; ok2 {
			dt := total(b0) - total(a0)
			if dt > 0 {
				overall = float64(busy(b0)-busy(a0)) / float64(dt) * 100
			}
		}
	}
	for k := 0; k < 512; k++ {
		pa, oka := a[k]
		pb, okb := b[k]
		if !oka || !okb {
			break
		}
		dt := total(pb) - total(pa)
		if dt > 0 {
			cores = append(cores, float64(busy(pb)-busy(pa))/float64(dt)*100)
		} else {
			cores = append(cores, 0)
		}
	}
	return overall, cores
}

func parseMeminfo(out string) (total, used, avail, buffers, cached, swapTotal, swapUsed, memPct, swapPct float64) {
	kb := map[string]float64{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		f := strings.SplitN(line, ":", 2)
		if len(f) != 2 {
			continue
		}
		key := strings.TrimSpace(f[0])
		fields := strings.Fields(f[1])
		if len(fields) > 0 {
			kb[key], _ = strconv.ParseFloat(fields[0], 64)
		}
	}
	get := func(k string) float64 { return kb[k] }
	total = get("MemTotal") / 1024
	avail = get("MemAvailable") / 1024
	buffers = get("Buffers") / 1024
	cached = get("Cached") / 1024
	used = total - avail
	if used < 0 {
		used = 0
	}
	memPct = percentOf(used, total)
	swapTotal = get("SwapTotal") / 1024
	swapFree := get("SwapFree") / 1024
	swapUsed = swapTotal - swapFree
	if swapUsed < 0 {
		swapUsed = 0
	}
	swapPct = percentOf(swapUsed, swapTotal)
	return
}

func percentOf(part, total float64) float64 {
	if total <= 0 {
		return 0
	}
	v := part / total * 100
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func parseUptimeLoad(out string) (secs uint64, l1, l5, l15 float64) {
	lines := strings.SplitN(strings.TrimSpace(out), "\n", 2)
	if len(lines) > 0 {
		f := strings.Fields(lines[0])
		if len(f) > 0 {
			if v, err := strconv.ParseFloat(f[0], 64); err == nil {
				secs = uint64(v)
			}
		}
	}
	if len(lines) > 1 {
		f := strings.Fields(lines[1])
		if len(f) >= 3 {
			l1, _ = strconv.ParseFloat(f[0], 64)
			l5, _ = strconv.ParseFloat(f[1], 64)
			l15, _ = strconv.ParseFloat(f[2], 64)
		}
	}
	return
}

func parseDf(out string) (totalGB, usedGB, diskPct, inodeUsed, inodeTotal, inodePct float64) {
	lines := strings.Split(out, "\n")
	var size, used float64
	found := false
	// df -kP / && df -iP /: 第一个 Filesystem 表头后为容量行, 第二个表头后为 inode 行
	headerCount := 0
	for _, l := range lines {
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "Filesystem") {
			headerCount++
			continue
		}
		f := strings.Fields(l)
		if len(f) < 6 {
			continue
		}
		if headerCount >= 2 {
			// inode 行: Filesystem Inodes IUsed IFree IUse% Mounted
			if f[5] == "/" {
				inodeTotal, _ = strconv.ParseFloat(f[1], 64)
				inodeUsed, _ = strconv.ParseFloat(f[2], 64)
				s := strings.TrimSuffix(f[4], "%")
				inodePct, _ = strconv.ParseFloat(s, 64)
			}
			continue
		}
		if headerCount == 1 && f[5] == "/" {
			size, _ = strconv.ParseFloat(f[1], 64)
			used, _ = strconv.ParseFloat(f[2], 64)
			found = true
		}
	}
	if found {
		totalGB = size / (1024 * 1024)
		usedGB = used / (1024 * 1024)
		diskPct = percentOf(used, size)
	}
	return
}

func netDelta(a, b string, ms uint64) (rxTotal, txTotal, rxRate, txRate uint64) {
	pa := strings.Fields(a)
	pb := strings.Fields(b)
	if len(pa) < 2 || len(pb) < 2 {
		return 0, 0, 0, 0
	}
	ra, _ := strconv.ParseUint(pa[0], 10, 64)
	ta, _ := strconv.ParseUint(pa[1], 10, 64)
	rb, _ := strconv.ParseUint(pb[0], 10, 64)
	tb, _ := strconv.ParseUint(pb[1], 10, 64)
	if rb < ra {
		rb = ra
	}
	if tb < ta {
		tb = ta
	}
	rxTotal = rb
	txTotal = tb
	rxRate = (rb - ra) * 1000 / ms
	txRate = (tb - ta) * 1000 / ms
	return
}

func parseProcesses(out string) []model.ProcessInfo {
	var list []model.ProcessInfo
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 8 {
			continue
		}
		pid, _ := strconv.ParseUint(f[0], 10, 32)
		ppid, _ := strconv.ParseUint(f[1], 10, 32)
		user := f[2]
		state := f[3]
		cpu, _ := strconv.ParseFloat(f[4], 64)
		mem, _ := strconv.ParseFloat(f[5], 64)
		rss, _ := strconv.ParseUint(f[6], 10, 64)
		elapsed := f[7]
		cmd := strings.Join(f[8:], " ")
		if len(cmd) > 200 {
			cmd = cmd[:200]
		}
		_ = ppid
		list = append(list, model.ProcessInfo{
			PID: uint32(pid), Name: user, CPU: cpu, Mem: mem, RssKB: rss,
			State: state, Elapsed: elapsed, Command: cmd,
		})
	}
	if list == nil {
		list = []model.ProcessInfo{}
	}
	return list
}

func parseServices(out string) []model.ServiceInfo {
	var list []model.ServiceInfo
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		unit := f[0]
		// 仅保留 name, 去掉 @ 实例后缀便于去重展示? 保留原名
		name := unit
		if i := strings.Index(name, ".service"); i >= 0 {
			name = name[:i]
		}
		desc := strings.Join(f[4:], " ")
		list = append(list, model.ServiceInfo{
			Name:        name,
			LoadState:   f[1],
			ActiveState: f[2],
			SubState:    f[3],
			Description: desc,
		})
	}
	if list == nil {
		list = []model.ServiceInfo{}
	}
	return list
}
