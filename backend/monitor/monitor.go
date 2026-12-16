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
// 各指标段独立兜底: 无 /proc 读权限、非 Linux、非 systemd 时只标记 Unavailable,
// 不整体失败; 只有所有命令都失败(连接已断)才返回错误。
func (m *Monitor) Sample(sessionID, connID string) (*model.MonitorSnapshot, error) {
	snap := &model.MonitorSnapshot{SessionID: sessionID, Timestamp: time.Now().UTC().Format(time.RFC3339)}
	markUnavailable := func(section string) {
		snap.Unavailable = append(snap.Unavailable, section)
	}
	okRuns := 0
	var firstErr error
	run := func(cmd string) (string, error) {
		out, err := m.run(connID, cmd)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return "", err
		}
		okRuns++
		return out, nil
	}

	// ---- CPU ----
	cpu1, err := m.readCPULines(connID)
	if err != nil {
		markUnavailable("cpu")
	} else {
		okRuns++
		time.Sleep(300 * time.Millisecond)
		cpu2, err := m.readCPULines(connID)
		if err != nil {
			markUnavailable("cpu")
		} else {
			okRuns++
			snap.CPUPercent, snap.CPUCores = cpuDelta(cpu1, cpu2)
		}
	}

	// ---- 内存 ----
	if mem, err := run("cat /proc/meminfo"); err != nil {
		markUnavailable("memory")
	} else {
		snap.MemTotalMB, snap.MemUsedMB, snap.MemAvailableMB, snap.MemBuffersMB, snap.MemCachedMB,
			snap.MemSwapTotalMB, snap.MemSwapUsedMB, snap.MemPercent, snap.MemSwapPercent = parseMeminfo(mem)
		if snap.MemTotalMB <= 0 {
			markUnavailable("memory")
		}
	}

	// ---- 负载与运行时长 ----
	if up, err := run("cat /proc/uptime /proc/loadavg"); err != nil {
		markUnavailable("uptime")
	} else {
		snap.UptimeSecs, snap.Load1, snap.Load5, snap.Load15 = parseUptimeLoad(up)
	}

	// ---- 磁盘(全部本地文件系统 + 根分区 inode) ----
	if df, err := run("df -kPT 2>/dev/null"); err != nil {
		markUnavailable("disk")
	} else {
		tot, usedGb, diskPct, disks := parseDfAll(df)
		snap.DiskTotalGB, snap.DiskUsedGB, snap.DiskPercent = tot, usedGb, diskPct
		snap.Disks = disks
		if snap.DiskTotalGB <= 0 {
			markUnavailable("disk")
		}
	}
	if dfi, err := run("df -iP / 2>/dev/null"); err != nil {
		markUnavailable("inode")
	} else {
		iUsed, iTot, iPct := parseRootInode(dfi)
		snap.DiskInodeUsed, snap.DiskInodeTotal = uint64(iUsed), uint64(iTot)
		snap.DiskInodePercent = iPct
		if iTot <= 0 {
			markUnavailable("inode")
		}
	}

	// ---- 网络(两次采样算速率) ----
	netCmd := "awk '{srx+=$2; stx+=$10} END {print srx, stx}' /proc/net/dev 2>/dev/null"
	if n1, err := run(netCmd); err != nil {
		markUnavailable("network")
	} else {
		time.Sleep(300 * time.Millisecond)
		if n2, err := run(netCmd); err != nil {
			markUnavailable("network")
		} else {
			snap.NetRxTotal, snap.NetTxTotal, snap.NetRxRate, snap.NetTxRate = netDelta(n1, n2, 300)
		}
	}

	// ---- 进程(按 CPU 降序由 ps 排序, 取前 60) ----
	if ps, err := run("ps -eo pid,user,comm,stat,pcpu,pmem,rss,etime,cmd --no-headers 2>/dev/null | head -n 60"); err != nil {
		markUnavailable("processes")
	} else {
		snap.Processes = parseProcesses(ps)
		if len(snap.Processes) == 0 {
			markUnavailable("processes")
		}
	}

	// ---- systemd 服务(运行状态 + 开机自启) ----
	svc, err := run("systemctl list-units --type=service --no-pager --no-legend 2>/dev/null | head -n 120")
	if err != nil {
		markUnavailable("services")
	} else {
		enabled, eerr := run("systemctl list-unit-files --type=service --no-pager --no-legend 2>/dev/null")
		if eerr != nil {
			enabled = ""
		}
		snap.Services = parseServices(svc, enabled)
		if len(snap.Services) == 0 {
			markUnavailable("services")
		}
	}

	// ---- 扩展采集: 网卡/端口/磁盘设备/防火墙/系统/硬件/IPMI ----
	m.collectExtra(connID, snap, markUnavailable)

	// 一条命令都没成功: 视为连接不可用, 交由上层显示连接错误而不是空指标。
	if okRuns == 0 {
		if firstErr == nil {
			firstErr = fmt.Errorf("监控采集失败: 无法读取远端指标")
		}
		return nil, firstErr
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

// pseudoFS 伪文件系统类型黑名单: 不参与多分区磁盘展示。
var pseudoFS = map[string]bool{
	"proc": true, "sysfs": true, "devtmpfs": true, "devpts": true,
	"tmpfs": true, "cgroup": true, "cgroup2": true, "pstore": true,
	"securityfs": true, "debugfs": true, "tracefs": true, "mqueue": true,
	"hugetlbfs": true, "binfmt_misc": true, "configfs": true, "fusectl": true,
	"autofs": true, "squashfs": true, "ramfs": true, "selinuxfs": true,
}

func isRealFS(fsType string) bool {
	return !pseudoFS[strings.TrimSpace(fsType)]
}

// parseDfAll 解析 df -kPT 输出(多挂载点), 过滤伪文件系统, 返回根分区统计与分区列表。
func parseDfAll(out string) (totalGB, usedGB, diskPct float64, disks []model.DiskInfo) {
	lines := strings.Split(out, "\n")
	kb := 1024 * 1024.0
	disks = []model.DiskInfo{}
	for _, l := range lines {
		if l == "" || strings.HasPrefix(l, "Filesystem") {
			continue
		}
		f := strings.Fields(l)
		// 列: Filesystem Type 1024-blocks Used Available Capacity Mounted on
		if len(f) < 6 {
			continue
		}
		if !isRealFS(f[1]) {
			continue
		}
		size, e1 := strconv.ParseFloat(f[2], 64)
		used, e2 := strconv.ParseFloat(f[3], 64)
		if e1 != nil || e2 != nil {
			continue
		}
		pctStr := strings.TrimSuffix(f[5], "%")
		pct, _ := strconv.ParseFloat(pctStr, 64)
		mount := strings.Join(f[6:], " ")
		disks = append(disks, model.DiskInfo{
			Name: mount, Device: f[0], Mount: mount, FSType: f[1],
			TotalGB: size / kb, UsedGB: used / kb, AvailGB: (size - used) / kb,
			Percent: pct, Mounted: true, Status: "mounted",
		})
		if mount == "/" {
			totalGB, usedGB, diskPct = size/kb, used/kb, pct
		}
	}
	return
}

// parseRootInode 解析 df -iP / 的根分区 inode 行(兼容旧字段, 详情页不单独展示)。
func parseRootInode(out string) (inodeUsed, inodeTotal, inodePct float64) {
	for _, l := range strings.Split(out, "\n") {
		if l == "" || strings.HasPrefix(l, "Filesystem") {
			continue
		}
		f := strings.Fields(l)
		if len(f) < 6 {
			continue
		}
		inodeTotal, _ = strconv.ParseFloat(f[1], 64)
		inodeUsed, _ = strconv.ParseFloat(f[2], 64)
		s := strings.TrimSuffix(f[4], "%")
		inodePct, _ = strconv.ParseFloat(s, 64)
		return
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

// parseProcesses 解析 `ps -eo pid,user,comm,stat,pcpu,pmem,rss,etime,cmd` 输出。
// comm 为进程名(不含参数), user 为所属用户; 非数据行(命令不存在的报错等)直接跳过。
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
		pid, err := strconv.ParseUint(f[0], 10, 32)
		if err != nil {
			continue
		}
		user := f[1]
		comm := f[2]
		state := f[3]
		cpu, _ := strconv.ParseFloat(f[4], 64)
		mem, _ := strconv.ParseFloat(f[5], 64)
		rss, _ := strconv.ParseUint(f[6], 10, 64)
		elapsed := f[7]
		cmd := strings.Join(f[8:], " ")
		if len(cmd) > 200 {
			cmd = cmd[:200]
		}
		list = append(list, model.ProcessInfo{
			PID: uint32(pid), Name: comm, User: user, CPU: cpu, Mem: mem, RssKB: rss,
			State: state, Elapsed: elapsed, Command: cmd,
		})
	}
	if list == nil {
		list = []model.ProcessInfo{}
	}
	return list
}

// parseServiceUnitName 去掉 unit 的 .service / @实例 后缀, 便于去重与合并 enabled。
func parseServiceUnitName(unit string) string {
	name := unit
	if i := strings.Index(name, "@"); i >= 0 {
		name = name[:i]
	}
	if i := strings.Index(name, ".service"); i >= 0 {
		name = name[:i]
	}
	return name
}

// parseUnitFileStates 解析 `systemctl list-unit-files` 输出: unit -> enabled 状态。
func parseUnitFileStates(out string) map[string]string {
	states := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimSpace(l))
		if len(f) < 2 {
			continue
		}
		states[parseServiceUnitName(f[0])] = f[1]
	}
	return states
}

// parseServices 合并 `systemctl list-units`(运行态) 与 `list-unit-files`(自启态) 两个来源。
// 只接受以 .service 结尾的 unit 行, 过滤 "systemctl: not found" 等噪声输出。
func parseServices(out, unitFiles string) []model.ServiceInfo {
	enabledMap := parseUnitFileStates(unitFiles)
	var list []model.ServiceInfo
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 4 || !strings.HasSuffix(f[0], ".service") {
			continue
		}
		name := parseServiceUnitName(f[0])
		desc := strings.Join(f[4:], " ")
		list = append(list, model.ServiceInfo{
			Name:        name,
			LoadState:   f[1],
			ActiveState: f[2],
			SubState:    f[3],
			Description: desc,
			Enabled:     enabledMap[name],
		})
	}
	if list == nil {
		list = []model.ServiceInfo{}
	}
	return list
}
