// Package monitor 远程(经 SSH)资源监控采集: CPU/内存/磁盘/网络/负载 + 进程与服务。
package monitor

import (
	"bufio"
	"fmt"
	"math"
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

// markFunc 标记某个指标段不可用: 第一个参数为指标段 key, 可选后续参数为原因枚举与说明摘要。
type markFunc func(section string, reasonDetail ...string)

// 不可用原因枚举(与前端展示映射保持一致)。
const (
	ReasonPermission  = "permission"      // 无权限(permission denied)
	ReasonMissingCmd  = "missing-command" // 远端缺少对应命令
	ReasonUnsupported = "unsupported"     // 系统/文件系统不支持
	ReasonParseFailed = "parse-failed"    // 命令有输出但解析失败
	ReasonNoData      = "no-data"         // 未采集到数据/其他错误
)

// errReason 按远端错误文本粗略归类原因, 仅在 mark 中作为提示用。
func errReason(err error) string {
	if err == nil {
		return ReasonNoData
	}
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "not found"):
		return ReasonMissingCmd
	case strings.Contains(text, "permission denied"), strings.Contains(text, "operation not permitted"),
		strings.Contains(text, "access denied"), strings.Contains(text, "must be root"):
		return ReasonPermission
	}
	return ReasonNoData
}

// briefErr 截断错误文本为单行摘要, 避免事件负载过大。
func briefErr(err error) string {
	if err == nil {
		return ""
	}
	s := strings.TrimSpace(err.Error())
	if i := strings.IndexByte(s, '\n'); i > 0 {
		s = s[:i]
	}
	if len(s) > 160 {
		s = s[:160]
	}
	return s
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

// pseudoFS 伪文件系统类型黑名单: 无容量语义, 不参与磁盘展示与统计。
var pseudoFS = map[string]bool{
	"proc": true, "sysfs": true, "devtmpfs": true, "devpts": true,
	"tmpfs": true, "cgroup": true, "cgroup2": true, "pstore": true,
	"securityfs": true, "debugfs": true, "tracefs": true, "mqueue": true,
	"hugetlbfs": true, "binfmt_misc": true, "configfs": true, "fusectl": true,
	"autofs": true, "squashfs": true, "ramfs": true, "selinuxfs": true,
	"rpc_pipefs": true, "nsfs": true, "bpf": true, "efivarfs": true, "fuse.lxcfs": true,
}

func isRealFS(fsType string) bool {
	return !pseudoFS[strings.TrimSpace(fsType)]
}

// isPhysicalDev 判断 df 的 Filesystem 列是否为真实块设备(/dev/... 且非 loop 设备)。
func isPhysicalDev(dev string) bool {
	if !strings.HasPrefix(dev, "/dev/") {
		return false
	}
	base := strings.TrimPrefix(dev, "/dev/")
	if base == "" || strings.HasPrefix(base, "loop") {
		return false
	}
	return true
}

// isContainerMount 判断挂载是否属于容器运行时数据目录(overlay/containerd/kubelet 等)。
func isContainerMount(fsType, mount string) bool {
	if fsType == "overlay" || fsType == "fuse.containerd" {
		return true
	}
	for _, p := range []string{"/var/lib/docker", "/var/lib/containerd", "/run/containerd", "/var/lib/kubelet"} {
		if mount == p || strings.HasPrefix(mount, p+"/") {
			return true
		}
	}
	return false
}

// betterMount 同一设备被多次挂载时选代表挂载点: "/" 优先, 其次路径更短者。
func betterMount(candidate, current string) bool {
	if candidate == "/" {
		return true
	}
	if current == "/" {
		return false
	}
	return len(candidate) < len(current)
}

// parseDfAll 解析 `LC_ALL=C df -kPT` 输出: 过滤伪文件系统, 按挂载分类拆分为物理盘/虚拟/容器。
//   - 物理盘以设备为 key 去重(同一设备多次挂载只计一次, 优先保留 "/" 或最短挂载路径);
//   - 虚拟/容器挂载按 设备+文件系统 聚合为一条(带 MountCount), 不参与顶层容量汇总;
//   - 顶层 totalGB/usedGB/diskPct 只统计物理盘; 没有物理盘时(如容器内运行)回退到根挂载。
func parseDfAll(out string) (totalGB, usedGB, diskPct float64, disks []model.DiskInfo) {
	kb := 1024 * 1024.0
	type acc struct {
		row   model.DiskInfo
		count int
	}
	physOrder := []string{}
	physMap := map[string]*acc{}
	virtOrder := []string{}
	virtMap := map[string]*acc{}
	// 记录 "/" 挂载的原始数值, 供无物理盘时的回退使用(避免被聚合代表覆盖)
	var rootTotal, rootUsed, rootPct float64
	rootFound := false

	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "Filesystem") {
			continue
		}
		f := strings.Fields(l)
		// 列: Filesystem Type 1024-blocks Used Available Capacity Mounted on
		if len(f) < 6 {
			continue
		}
		dev, fsType := f[0], f[1]
		if !isRealFS(fsType) {
			continue
		}
		size, e1 := strconv.ParseFloat(f[2], 64)
		used, e2 := strconv.ParseFloat(f[3], 64)
		if e1 != nil || e2 != nil {
			continue
		}
		pct, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSuffix(f[5], "%"), "％"), 64)
		mount := strings.Join(f[6:], " ")
		if mount == "" {
			mount = dev
		}
		row := model.DiskInfo{
			Name: mount, Device: dev, Mount: mount, FSType: fsType,
			TotalGB: size / kb, UsedGB: used / kb, AvailGB: (size - used) / kb,
			Percent: pct, Mounted: true, Status: "mounted", MountCount: 1,
		}
		if mount == "/" {
			rootTotal, rootUsed, rootPct, rootFound = size/kb, used/kb, pct, true
		}
		if isPhysicalDev(dev) {
			row.Category = model.DiskCategoryPhysical
			if a, ok := physMap[dev]; ok {
				a.count++
				if betterMount(mount, a.row.Mount) {
					a.row.Mount = mount
					a.row.Name = mount
					a.row.UsedGB = used / kb
					a.row.AvailGB = (size - used) / kb
					a.row.Percent = pct
				}
				continue
			}
			physMap[dev] = &acc{row: row, count: 1}
			physOrder = append(physOrder, dev)
			continue
		}
		// 非物理块设备: 虚拟或容器挂载
		row.Virtual = true
		if isContainerMount(fsType, mount) {
			row.Category = model.DiskCategoryContainer
		} else {
			row.Category = model.DiskCategoryVirtual
		}
		key := dev + "|" + fsType
		if a, ok := virtMap[key]; ok {
			a.count++
			// 聚合条目取使用率最高的一处作为代表, 避免展示无容量意义的小挂载
			if pct > a.row.Percent {
				a.row = row
			}
			continue
		}
		virtMap[key] = &acc{row: row, count: 1}
		virtOrder = append(virtOrder, key)
	}

	disks = []model.DiskInfo{}
	var pTot, pUsed float64
	for _, key := range physOrder {
		a := physMap[key]
		a.row.MountCount = a.count
		disks = append(disks, a.row)
		pTot += a.row.TotalGB
		pUsed += a.row.UsedGB
	}
	for _, key := range virtOrder {
		a := virtMap[key]
		a.row.MountCount = a.count
		disks = append(disks, a.row)
	}
	if pTot > 0 {
		totalGB, usedGB = pTot, pUsed
		diskPct = math.Round(percentOf(pUsed, pTot)*10) / 10
		return
	}
	// 没有物理盘(如容器内运行): 回退到根挂载的原始数值, 保证仍有磁盘占用指标
	if rootFound {
		totalGB, usedGB, diskPct = rootTotal, rootUsed, rootPct
	}
	return
}

// parseRootInode 解析 `LC_ALL=C df -iP /` 的根分区 inode 行。
// 兼容表头差异(中文 locale/busybox/告警行): 只接受各列都能解析为数字的数据行,
// 避免把表头当数据解析出 0 值导致 inode 被误判为不可用。
func parseRootInode(out string) (inodeUsed, inodeTotal, inodePct float64) {
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		// 列: Filesystem Inodes IUsed IFree IUse% Mounted on
		if len(f) < 5 {
			continue
		}
		tot, err1 := strconv.ParseFloat(f[1], 64)
		used, err2 := strconv.ParseFloat(f[2], 64)
		if err1 != nil || err2 != nil {
			continue
		}
		pct, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSuffix(f[4], "%"), "％"), 64)
		return used, tot, pct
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

// parseProcesses 解析 `ps -eo pid,ppid,user,comm,stat,pcpu,pmem,rss,vsz,etime,args` 输出。
// comm 为进程名(不含参数), user 为所属用户; 非数据行(命令不存在的报错等)直接跳过。
// StartTime 由当前时间减去 etime 推算, 仅用于展示。
func parseProcesses(out string) []model.ProcessInfo {
	var list []model.ProcessInfo
	now := time.Now()
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		// 至少: pid ppid user comm stat pcpu pmem rss vsz etime args
		if len(f) < 10 {
			continue
		}
		pid, err := strconv.ParseUint(f[0], 10, 32)
		if err != nil {
			continue
		}
		ppid, _ := strconv.ParseUint(f[1], 10, 32)
		user := f[2]
		comm := f[3]
		state := f[4]
		cpu, _ := strconv.ParseFloat(f[5], 64)
		mem, _ := strconv.ParseFloat(f[6], 64)
		rss, _ := strconv.ParseUint(f[7], 10, 64)
		vsz, _ := strconv.ParseUint(f[8], 10, 64)
		elapsed := f[9]
		cmd := ""
		if len(f) > 10 {
			cmd = strings.Join(f[10:], " ")
		}
		// 命令过长时按 1000 字符截断, 避免单条事件负载过大
		if len(cmd) > 1000 {
			cmd = cmd[:1000]
		}
		p := model.ProcessInfo{
			PID: uint32(pid), PPID: uint32(ppid), Name: comm, User: user, CPU: cpu, Mem: mem,
			RssKB: rss, VszKB: vsz, State: state, Elapsed: elapsed, Command: cmd,
		}
		if reason := ProtectedProcessReason(p.PID, p.PPID, p.Name); reason != "" {
			p.Protected = true
			p.ProtectReason = reason
		}
		if d, ok := parseElapsed(elapsed); ok {
			p.StartTime = now.Add(-d).Format("01-02 15:04")
		}
		list = append(list, p)
	}
	if list == nil {
		list = []model.ProcessInfo{}
	}
	return list
}

// parseElapsed 解析 ps etime 格式: [[dd-]hh:]mm:ss 或 mm:ss。
func parseElapsed(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	var days int
	if i := strings.Index(s, "-"); i > 0 {
		days, _ = strconv.Atoi(s[:i])
		s = s[i+1:]
	}
	f := strings.Split(s, ":")
	nums := make([]int, 0, 3)
	for _, x := range f {
		n, err := strconv.Atoi(x)
		if err != nil {
			return 0, false
		}
		nums = append(nums, n)
	}
	var h, m, sec int
	switch len(nums) {
	case 3:
		h, m, sec = nums[0], nums[1], nums[2]
	case 2:
		m, sec = nums[0], nums[1]
	default:
		return 0, false
	}
	d := time.Duration(days)*24*time.Hour + time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(sec)*time.Second
	return d, true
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
		svc := model.ServiceInfo{
			Name:        name,
			LoadState:   f[1],
			ActiveState: f[2],
			SubState:    f[3],
			Description: desc,
			Enabled:     enabledMap[name],
		}
		if reason := ProtectedServiceReason(name); reason != "" {
			svc.Protected = true
			svc.ProtectReason = reason
		}
		list = append(list, svc)
	}
	if list == nil {
		list = []model.ServiceInfo{}
	}
	return list
}
