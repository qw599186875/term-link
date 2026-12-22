package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"termlink/backend/model"
)

// 采集分层(REQ-15):
//   - base 组: 性能页常驻轮询(CPU/内存/负载/磁盘汇总/inode/网络汇总), 每段 300ms 两次采样算速率;
//   - 按需组: 进入对应页签才采集(进程/端口/磁盘明细/网卡/防火墙/服务/系统信息);
//   - 每段独立缓存(TTL)与超时(5s), 同段并发请求串行合并, 单段失败只影响该段。
// 调用方不传 sections 时等价于 base(向后兼容)。

const (
	// partTimeout 单个采集段超时时间(慢主机/提权 sudo 下适当放宽, 避免误判采集失败)。
	partTimeout = 8 * time.Second
	// baseTTL 基础段缓存时长(性能页轮询间隔通常 >=3s, 1s TTL 可防止短时间重复执行)。
	baseTTL = time.Second
	// onDemandTTL 按需段缓存时长(页签切换/刷新复用)。
	onDemandTTL = 5 * time.Second
	// maxProcesses 进程列表采集上限(超出时置 ProcessesTruncated)。
	maxProcesses = 2000
	// maxConcurrentPartsPerConn 单个连接同时执行的采集段上限, 避免一次采样同时打开过多 SSH 通道。
	maxConcurrentPartsPerConn = 3
	// maxProcessFilterLen 进程过滤词最大长度(字符)。
	maxProcessFilterLen = 64
	// forceReuseGap 强制刷新最小间隔: 多个窗口同时立即采样时复用刚采集的结果, 避免重复远程命令。
	forceReuseGap = 500 * time.Millisecond
)

// partSpec 单个采集段定义。
type partSpec struct {
	// keys mark 时使用的指标段 key(与前端 unavailable 判定保持一致)。
	keys []string
	ttl  time.Duration
	fn   func(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc)
}

// partSpecs 采集段注册表。
var partSpecs = map[string]partSpec{
	"cpu":       {keys: []string{"cpu"}, ttl: baseTTL, fn: collectCPU},
	"memory":    {keys: []string{"memory"}, ttl: baseTTL, fn: collectMemory},
	"uptime":    {keys: []string{"uptime"}, ttl: baseTTL, fn: collectUptime},
	"disk":      {keys: []string{"disk"}, ttl: baseTTL, fn: collectDiskSummary},
	"inode":     {keys: []string{"inode"}, ttl: baseTTL, fn: collectInode},
	"network":   {keys: []string{"network"}, ttl: baseTTL, fn: collectNetwork},
	"processes": {keys: []string{"processes"}, ttl: onDemandTTL, fn: collectProcesses},
	"services":  {keys: []string{"services"}, ttl: onDemandTTL, fn: collectServices},
	"ports":     {keys: []string{"ports"}, ttl: onDemandTTL, fn: collectPorts},
	"disks":     {keys: []string{"disk"}, ttl: onDemandTTL, fn: collectDisks},
	"nics":      {keys: []string{"nics"}, ttl: onDemandTTL, fn: collectNics},
	"firewall":  {keys: []string{"firewall"}, ttl: onDemandTTL, fn: collectFirewallPart},
	"system":    {keys: []string{"system"}, ttl: onDemandTTL, fn: collectSystem},
	"hardware":  {keys: []string{"hardware"}, ttl: onDemandTTL, fn: collectHardware},
	"ipmi":      {keys: []string{"ipmi"}, ttl: onDemandTTL, fn: collectIPMI},
}

// sectionGroups 逻辑分组(前端按 tab 请求的 section 名 → 采集段列表)。
var sectionGroups = map[string][]string{
	"base":      {"cpu", "memory", "uptime", "disk", "inode", "network"},
	"processes": {"processes"},
	"services":  {"services"},
	"ports":     {"ports"},
	"disks":     {"disks"},
	"nics":      {"nics"},
	"firewall":  {"firewall"},
	"system":    {"system", "hardware", "ipmi"},
}

// partCacheEntry 采集段缓存项(含采集时间, 用于 TTL 判定)。
type partCacheEntry struct {
	snap *model.MonitorSnapshot
	at   time.Time
}

// 采集段缓存与锁: key = connID + "|" + part(进程段额外带规范化过滤词)。
var (
	partCacheMu sync.Mutex
	partCache   = map[string]*partCacheEntry{}
	partLocks   sync.Map
)

// connSemMu/connSems 单连接采集并发信号量: connID -> 容量为 maxConcurrentPartsPerConn 的通道。
var (
	connSemMu sync.Mutex
	connSems  = map[string]chan struct{}{}
)

func partLock(key string) *sync.Mutex {
	v, _ := partLocks.LoadOrStore(key, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// connSem 返回指定连接的采集并发信号量(懒创建)。
func connSem(connID string) chan struct{} {
	connSemMu.Lock()
	defer connSemMu.Unlock()
	ch := connSems[connID]
	if ch == nil {
		ch = make(chan struct{}, maxConcurrentPartsPerConn)
		connSems[connID] = ch
	}
	return ch
}

// normalizeProcessFilter 规范化进程过滤词: 去首尾空白、剔除控制字符并限制长度。
// 远端命令拼接时仍会做 shell 单引号转义, 双重保证不会造成命令注入。
func normalizeProcessFilter(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if count >= maxProcessFilterLen {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

// prunePartCacheLocked 清理过期采集缓存(调用方需持有 partCacheMu), 避免过滤词变化导致缓存无限增长。
func prunePartCacheLocked(now time.Time) {
	for k, e := range partCache {
		if e == nil || now.Sub(e.at) > 30*time.Second {
			delete(partCache, k)
		}
	}
}

// partCacheKey 生成采集段缓存/锁 key; 进程段按过滤词区分, 避免不同过滤词复用错误数据。
func partCacheKey(connID, part, filter string) string {
	key := connID + "|" + part
	if part == "processes" && filter != "" {
		key += "|f=" + filter
	}
	return key
}

// ctxScopedExecutor 将采集段的超时上下文传给支持 ExecContext 的执行器,
// 超时后取消远端命令并释放会话通道, 避免挂起的命令持续占用 SSH 连接。
type ctxScopedExecutor struct {
	ctx  context.Context
	exec Executor
}

// ExecOutput 实现 Executor: 底层支持 ExecContext 时按 ctx 执行并支持取消。
func (c *ctxScopedExecutor) ExecOutput(connID, command string) (string, error) {
	if c.exec == nil {
		return "", fmt.Errorf("监控执行器未初始化")
	}
	if ce, ok := c.exec.(interface {
		ExecContext(ctx context.Context, connID, command string) (string, error)
	}); ok {
		return ce.ExecContext(c.ctx, connID, command)
	}
	return c.exec.ExecOutput(connID, command)
}

// Sample 按段采集一次监控快照(不带进程过滤词)。
func (m *Monitor) Sample(sessionID, connID string, sections []string, force bool) (*model.MonitorSnapshot, error) {
	return m.SampleWithFilter(sessionID, connID, sections, force, "")
}

// SampleWithFilter 按段采集一次监控快照; filter 仅作用于 processes 段(远端先过滤再截断)。
// sections 为空时只采集 base(基础性能段); 可传 "all" 采集全部段; 其余按 sectionGroups 分组展开。
// force=true 时忽略缓存强制重新采集(手动刷新)。
func (m *Monitor) SampleWithFilter(sessionID, connID string, sections []string, force bool, filter string) (*model.MonitorSnapshot, error) {
	filter = normalizeProcessFilter(filter)
	if len(sections) == 0 {
		sections = []string{"base"}
	}
	wanted := map[string]bool{}
	for _, s := range sections {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "all" {
			for g := range sectionGroups {
				wanted[g] = true
			}
			continue
		}
		if _, ok := sectionGroups[s]; ok {
			wanted[s] = true
		}
	}
	if len(wanted) == 0 {
		wanted["base"] = true
	}
	// 展开为采集段集合并按固定顺序执行(顺序执行结果合并稳定, 段之间并发)
	partSet := map[string]bool{}
	for g := range wanted {
		for _, p := range sectionGroups[g] {
			partSet[p] = true
		}
	}
	parts := make([]string, 0, len(partSet))
	for p := range partSet {
		parts = append(parts, p)
	}
	sort.Strings(parts)

	results := make([]*model.MonitorSnapshot, len(parts))
	var wg sync.WaitGroup
	for i, pn := range parts {
		wg.Add(1)
		go func(i int, pn string) {
			defer wg.Done()
			results[i] = m.collectPart(connID, pn, force, filter)
		}(i, pn)
	}
	wg.Wait()

	snap := &model.MonitorSnapshot{SessionID: sessionID, Timestamp: time.Now().UTC().Format(time.RFC3339)}
	for _, p := range results {
		if p != nil {
			mergePartial(snap, p)
		}
	}
	// 所有请求段都无有效数据且全部标记了不可用: 视为连接不可用(交由上层显示连接错误)
	if !snapshotHasData(snap) && len(snap.UnavailableDetail) > 0 {
		d := snap.UnavailableDetail[0]
		msg := d.Detail
		if msg == "" {
			msg = d.Reason
		}
		err := fmt.Errorf("监控采集失败: %s", msg)
		slog.Warn("monitor: 监控采样失败", "session", sessionID, "conn", connID,
			"sections", strings.Join(parts, ","), "filter", filter, "err", err)
		return nil, err
	}
	return snap, nil
}

// timeoutSnapshot 构造仅含不可用标记的超时占位快照(不复用可能仍被写入的 snap, 避免数据竞争)。
func timeoutSnapshot(spec partSpec) *model.MonitorSnapshot {
	out := &model.MonitorSnapshot{}
	tm := newMark(out, map[string]bool{})
	detail := fmt.Sprintf("采集超时(%s)", partTimeout)
	for _, k := range spec.keys {
		tm(k, ReasonNoData, detail)
	}
	return out
}

// collectPart 采集单个段: 串行锁 + 缓存命中 + 单连接并发限制 + 超时取消兜底。
func (m *Monitor) collectPart(connID, part string, force bool, filter string) *model.MonitorSnapshot {
	spec, ok := partSpecs[part]
	if !ok {
		return nil
	}
	key := partCacheKey(connID, part, filter)
	// 锁按「连接|段」复用(不随过滤词增长); 过滤词只影响缓存 key
	mu := partLock(connID + "|" + part)
	mu.Lock()
	defer mu.Unlock()

	if !force {
		partCacheMu.Lock()
		cached := partCache[key]
		partCacheMu.Unlock()
		if cached != nil && time.Since(cached.at) < spec.ttl {
			return cached.snap
		}
	} else {
		// 强制刷新也避免多个窗口(主窗口简版条/独立监控窗口)同一时刻重复执行远端命令
		partCacheMu.Lock()
		cached := partCache[key]
		partCacheMu.Unlock()
		if cached != nil && time.Since(cached.at) < forceReuseGap {
			return cached.snap
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), partTimeout)
	defer cancel()
	// 限制单连接同时执行的采集段数量, 降低远端 MaxSessions/慢主机场景下的超时概率。
	sem := connSem(connID)
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		slog.Warn("monitor: 等待采集并发槽位超时", "conn", connID, "part", part, "timeout", partTimeout.String())
		return timeoutSnapshot(spec)
	}

	snap := &model.MonitorSnapshot{}
	seen := map[string]bool{}
	mark := newMark(snap, seen)
	scoped := &Monitor{exec: &ctxScopedExecutor{ctx: ctx, exec: m.exec}}

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			// 单段内部 panic 不应拖垮整个采样
			_ = recover()
		}()
		if part == "processes" {
			collectProcessesWithFilter(scoped, connID, snap, mark, filter)
			return
		}
		spec.fn(scoped, connID, snap, mark)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		// 超时: 取消远端命令并返回仅含不可用标记的占位快照
		slog.Warn("monitor: 采集段超时", "conn", connID, "part", part, "filter", filter, "timeout", partTimeout.String())
		return timeoutSnapshot(spec)
	}
	partCacheMu.Lock()
	now := time.Now()
	partCache[key] = &partCacheEntry{snap: snap, at: now}
	prunePartCacheLocked(now)
	partCacheMu.Unlock()
	return snap
}

// newMark 构造 mark 函数: 同一段只记录一次不可用, 同时写入 Unavailable 与 UnavailableDetail。
func newMark(snap *model.MonitorSnapshot, seen map[string]bool) markFunc {
	return func(section string, reasonDetail ...string) {
		if seen[section] {
			return
		}
		seen[section] = true
		reason, detail := ReasonNoData, ""
		if len(reasonDetail) > 0 && reasonDetail[0] != "" {
			reason = reasonDetail[0]
		}
		if len(reasonDetail) > 1 {
			detail = reasonDetail[1]
		}
		snap.Unavailable = append(snap.Unavailable, section)
		snap.UnavailableDetail = append(snap.UnavailableDetail, model.UnavailableItem{
			Section: section, Reason: reason, Detail: detail,
		})
	}
}

// mergePartial 将段快照合并到总快照: 仅覆盖非零值字段; 不可用明细按 section 去重追加。
func mergePartial(dst, src *model.MonitorSnapshot) {
	if dst == nil || src == nil {
		return
	}
	dv, sv := reflect.ValueOf(dst).Elem(), reflect.ValueOf(src).Elem()
	for i := 0; i < dv.NumField(); i++ {
		name := dv.Type().Field(i).Name
		switch name {
		case "SessionID", "Timestamp", "Unavailable", "UnavailableDetail":
			continue
		}
		sf := sv.Field(i)
		if sf.IsZero() {
			continue
		}
		dv.Field(i).Set(sf)
	}
	seen := map[string]bool{}
	for _, it := range dst.UnavailableDetail {
		seen[it.Section] = true
	}
	for _, it := range src.UnavailableDetail {
		if seen[it.Section] {
			continue
		}
		seen[it.Section] = true
		dst.UnavailableDetail = append(dst.UnavailableDetail, it)
		dst.Unavailable = append(dst.Unavailable, it.Section)
	}
}

// snapshotHasData 判断快照是否包含任何有效数据(不可用字段与时间戳除外)。
func snapshotHasData(snap *model.MonitorSnapshot) bool {
	v := reflect.ValueOf(snap).Elem()
	for i := 0; i < v.NumField(); i++ {
		name := v.Type().Field(i).Name
		switch name {
		case "SessionID", "Timestamp", "Unavailable", "UnavailableDetail":
			continue
		}
		if !v.Field(i).IsZero() {
			return true
		}
	}
	return false
}

/* ======================== 采集段实现 ======================== */

// collectCPU 两次读取 /proc/stat 求差值得到 CPU 使用率与各核心使用率。
func collectCPU(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	cpu1, err := m.readCPULines(connID)
	if err != nil {
		mark("cpu", errReason(err), briefErr(err))
		return
	}
	time.Sleep(300 * time.Millisecond)
	cpu2, err := m.readCPULines(connID)
	if err != nil {
		mark("cpu", errReason(err), briefErr(err))
		return
	}
	snap.CPUPercent, snap.CPUCores = cpuDelta(cpu1, cpu2)
}

// collectMemory 读取 /proc/meminfo 计算内存与 Swap 使用率。
func collectMemory(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	mem, err := m.run(connID, "cat /proc/meminfo")
	if err != nil {
		mark("memory", errReason(err), briefErr(err))
		return
	}
	snap.MemTotalMB, snap.MemUsedMB, snap.MemAvailableMB, snap.MemBuffersMB, snap.MemCachedMB,
		snap.MemSwapTotalMB, snap.MemSwapUsedMB, snap.MemPercent, snap.MemSwapPercent = parseMeminfo(mem)
	if snap.MemTotalMB <= 0 {
		mark("memory", ReasonParseFailed, "未能从 /proc/meminfo 解析 MemTotal")
	}
}

// collectUptime 读取 /proc/uptime 与 /proc/loadavg。
func collectUptime(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	up, err := m.run(connID, "cat /proc/uptime /proc/loadavg")
	if err != nil {
		mark("uptime", errReason(err), briefErr(err))
		return
	}
	snap.UptimeSecs, snap.Load1, snap.Load5, snap.Load15 = parseUptimeLoad(up)
}

// collectDiskSummary 仅计算磁盘汇总(物理盘口径), 不填充明细列表。
func collectDiskSummary(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	df, err := m.run(connID, "LC_ALL=C df -kPT 2>/dev/null")
	if err != nil {
		mark("disk", errReason(err), briefErr(err))
		return
	}
	tot, usedGb, diskPct, _ := parseDfAll(df)
	snap.DiskTotalGB, snap.DiskUsedGB, snap.DiskPercent = tot, usedGb, diskPct
	if snap.DiskTotalGB <= 0 {
		mark("disk", ReasonUnsupported, "未从 df 输出中解析到可用的磁盘挂载信息")
	}
}

// collectInode 采集根分区 inode 使用情况。
func collectInode(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	dfi, err := m.run(connID, "LC_ALL=C df -iP / 2>/dev/null")
	if err != nil {
		mark("inode", errReason(err), briefErr(err))
		return
	}
	iUsed, iTot, iPct := parseRootInode(dfi)
	snap.DiskInodeUsed, snap.DiskInodeTotal = uint64(iUsed), uint64(iTot)
	snap.DiskInodePercent = iPct
	if iTot <= 0 {
		mark("inode", ReasonUnsupported, "df -iP / 未返回有效 Inode 数据(容器 overlay 根分区等文件系统可能不支持 inode 统计)")
	}
}

// collectNetwork 两次读取 /proc/net/dev 汇总速率。
func collectNetwork(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	netCmd := "awk '{srx+=$2; stx+=$10} END {print srx, stx}' /proc/net/dev 2>/dev/null"
	n1, err := m.run(connID, netCmd)
	if err != nil {
		mark("network", errReason(err), briefErr(err))
		return
	}
	time.Sleep(300 * time.Millisecond)
	n2, err := m.run(connID, netCmd)
	if err != nil {
		mark("network", errReason(err), briefErr(err))
		return
	}
	snap.NetRxTotal, snap.NetTxTotal, snap.NetRxRate, snap.NetTxRate = netDelta(n1, n2, 300)
}

// collectProcesses 全量采集进程(按 CPU 降序, 上限 2000 条)。
func collectProcesses(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	collectProcessesWithFilter(m, connID, snap, mark, "")
}

// shellQuoteArg 单参数 shell 单引号转义(过滤词安全传入远端命令)。
func shellQuoteArg(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// collectProcessesWithFilter 采集进程; filter 非空时在远端 awk 行级不区分大小写子串过滤后再截断,
// 覆盖 PID、父 PID、用户、进程名与完整命令行(整行匹配), 避免本地过滤因条数上限漏数据。
func collectProcessesWithFilter(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc, filter string) {
	cmd := "ps -eo pid,ppid,user,comm,stat,pcpu,pmem,rss,vsz,etime,args --sort=-pcpu --no-headers 2>/dev/null"
	if filter != "" {
		cmd += " | awk -v pat=" + shellQuoteArg(filter) + " 'BEGIN { pat = tolower(pat) } index(tolower($0), pat)'"
	}
	cmd += fmt.Sprintf(" | head -n %d", maxProcesses+1)
	out, err := m.run(connID, cmd)
	if err != nil {
		mark("processes", errReason(err), briefErr(err))
		return
	}
	list := parseProcesses(out)
	if len(list) > maxProcesses {
		list = list[:maxProcesses]
		snap.ProcessesTruncated = true
	}
	snap.Processes = list
	// 带过滤词时无匹配属于正常结果, 不应误报为进程指标不可用
	if len(list) == 0 && filter == "" {
		mark("processes", ReasonUnsupported, "ps 无有效输出(可能缺少 ps 命令或权限受限)")
	}
}

// collectServices 采集 systemd 服务(运行态 + 开机自启)。
func collectServices(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	svc, err := m.run(connID, "systemctl list-units --type=service --no-pager --no-legend 2>/dev/null")
	if err != nil {
		mark("services", errReason(err), briefErr(err))
		return
	}
	enabled, eerr := m.run(connID, "systemctl list-unit-files --type=service --no-pager --no-legend 2>/dev/null")
	if eerr != nil {
		enabled = ""
	}
	snap.Services = parseServices(svc, enabled)
	if len(snap.Services) == 0 {
		mark("services", ReasonUnsupported, "未检测到 systemd 服务(非 systemd 系统或权限受限)")
	}
}

// collectPorts 采集监听端口(ss 优先, 回退 netstat)。
func collectPorts(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	raw, err := m.run(connID, "ss -tulpnH 2>/dev/null")
	if err != nil || strings.TrimSpace(raw) == "" {
		raw, err = m.run(connID, "netstat -tulpn 2>/dev/null")
	}
	if err == nil && strings.TrimSpace(raw) != "" {
		snap.Ports = parsePorts(raw)
		if snap.Ports == nil {
			snap.Ports = []model.PortInfo{}
		}
		return
	}
	mark("ports", ReasonMissingCmd, "ss/netstat 均无输出(可能未安装 iproute2/net-tools 或无权限)")
}

// collectDisks 采集磁盘明细(df + lsblk 合并), 同时补齐汇总字段。
func collectDisks(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	out, err := m.run(connID, "LC_ALL=C df -kPT 2>/dev/null")
	if err != nil {
		mark("disk", errReason(err), briefErr(err))
		return
	}
	tot, usedGb, pct, disks := parseDfAll(out)
	snap.DiskTotalGB, snap.DiskUsedGB, snap.DiskPercent = tot, usedGb, pct
	if len(disks) == 0 {
		mark("disk", ReasonUnsupported, "未从 df 输出中解析到可用的磁盘挂载信息")
	}
	if lsblk, lerr := m.run(connID, "lsblk -J -b -o NAME,KNAME,TYPE,SIZE,FSTYPE,MOUNTPOINT,UUID,MODEL,ROTA,STATE,SERIAL 2>/dev/null"); lerr == nil && strings.TrimSpace(lsblk) != "" {
		disks = mergeLsblk(disks, lsblk)
	}
	snap.Disks = disks
}

// nicMeta 网卡 sysfs 元数据。
type nicMeta struct {
	Driver    string
	DevType   string
	HasBridge bool
	HasDevice bool
}

// collectNics 采集网卡信息(含类型分类与驱动名)。
func collectNics(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	run := func(cmd string) string {
		out, err := m.run(connID, cmd)
		if err != nil {
			return ""
		}
		return out
	}
	linkRaw := run("ip -o link show 2>/dev/null")
	addrRaw := run("ip -o addr show 2>/dev/null")
	routeRaw := run("ip route show 2>/dev/null")
	devRaw := run("cat /proc/net/dev 2>/dev/null")
	speedRaw := run(`for d in /sys/class/net/*; do n=${d##*/}; echo "$n=$(cat $d/speed 2>/dev/null)"; done`)
	// 一次性收集驱动/DEVTYPE/网桥/物理设备标记, 每个网卡一行 "name|driver|devtype|hasBridge|hasDevice"
	metaRaw := run(`for d in /sys/class/net/*; do n=${d##*/}; dv=$(readlink -f "$d/device/driver" 2>/dev/null); drv=${dv##*/}; dt=$(sed -n 's/^DEVTYPE=//p' "$d/device/uevent" 2>/dev/null | head -n1); br=0; [ -d "$d/bridge" ] && br=1; hd=0; [ -e "$d/device" ] && hd=1; echo "$n|$drv|$dt|$br|$hd"; done`)
	if addrRaw == "" && linkRaw == "" && devRaw == "" {
		mark("nics", ReasonMissingCmd, "ip 命令不可用或 /proc/net/dev 无读取权限")
		return
	}
	macs := parseIPLinkMAC(linkRaw)
	ips, mtu := parseIPAddr(addrRaw)
	for n, v := range parseIPLinkMTU(linkRaw) {
		if mtu[n] == 0 {
			mtu[n] = v
		}
	}
	gw, defIf := parseIPRoute(routeRaw)
	rx, tx := parseProcNetDev(devRaw)
	speeds := parseKVInt(speedRaw)
	metas := parseNICMeta(metaRaw)

	names := map[string]bool{}
	for n := range macs {
		names[n] = true
	}
	for n := range ips {
		names[n] = true
	}
	for n := range rx {
		names[n] = true
	}
	for n := range speeds {
		names[n] = true
	}
	for n := range metas {
		names[n] = true
	}
	nics := make([]model.NicInfo, 0, len(names))
	for n := range names {
		st := "DOWN"
		if ipList, ok := ips[n]; ok && len(ipList) > 0 {
			st = "UP"
		}
		if strings.Contains(linkRaw, n+":") && strings.Contains(linkRaw, "state UP") {
			st = "UP"
		}
		meta := metas[n]
		typ, virt := classifyNIC(n, meta.Driver, meta.DevType, meta.HasBridge, meta.HasDevice)
		nic := model.NicInfo{
			Name: n, State: st, MAC: macs[n], IPs: ips[n], MTU: mtu[n],
			SpeedMbps: int64(speeds[n]), Gateway: gw[n], IsDefault: defIf == n,
			RxBytes: rx[n], TxBytes: tx[n],
			Type: typ, Virtual: virt, Driver: meta.Driver,
		}
		if nic.IPs == nil {
			nic.IPs = []string{}
		}
		nics = append(nics, nic)
	}
	snap.Nics = nics
	if len(nics) == 0 {
		mark("nics", ReasonNoData, "未发现任何网卡")
	}
}

// parseNICMeta 解析网卡 sysfs 元数据行: name|driver|devtype|hasBridge|hasDevice。
func parseNICMeta(raw string) map[string]nicMeta {
	out := map[string]nicMeta{}
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		f := strings.Split(t, "|")
		if len(f) < 5 || f[0] == "" {
			continue
		}
		out[f[0]] = nicMeta{
			Driver: f[1], DevType: f[2], HasBridge: f[3] == "1", HasDevice: f[4] == "1",
		}
	}
	return out
}

// classifyNIC 判定网卡类型: 物理 / 网桥 / 虚拟 / 容器 / 回环 / 其他。
// 判定优先级: 回环 > 容器(veth) > 网桥名(docker0/br-/virbr/cni/flannel) > 虚拟前缀/DEVTYPE >
// 存在 bridge 目录或 DEVTYPE=bridge > 存在 device(物理设备) > 其他。
func classifyNIC(name, driver, devType string, hasBridge, hasDevice bool) (string, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	dt := strings.ToLower(strings.TrimSpace(devType))
	switch {
	case n == "lo":
		return model.NICTypeLoopback, false
	case strings.HasPrefix(n, "veth") || dt == "veth":
		return model.NICTypeContainer, true
	case n == "docker0" || n == "podman0" || strings.HasPrefix(n, "br-") || strings.HasPrefix(n, "virbr") ||
		strings.HasPrefix(n, "cni") || strings.HasPrefix(n, "flannel"):
		return model.NICTypeBridge, true
	case strings.HasPrefix(n, "tun") || strings.HasPrefix(n, "tap") || strings.HasPrefix(n, "wg") ||
		strings.HasPrefix(n, "vlan") || strings.HasPrefix(n, "bond") || strings.HasPrefix(n, "team") ||
		strings.HasPrefix(n, "dummy") || strings.HasPrefix(n, "vxlan") || strings.HasPrefix(n, "ip6tnl") ||
		strings.HasPrefix(n, "sit") || strings.HasPrefix(n, "gre") || strings.HasPrefix(n, "erspan") ||
		dt == "vlan" || dt == "bond" || dt == "tun" || dt == "tap" || dt == "vxlan" || dt == "wireguard" || dt == "team":
		return model.NICTypeVirtual, true
	case hasBridge || dt == "bridge":
		return model.NICTypeBridge, true
	case hasDevice || driver != "":
		return model.NICTypePhysical, false
	}
	return model.NICTypeOther, false
}

// collectFirewallPart 采集防火墙(firewalld zone / ufw / nftables / iptables)。
func collectFirewallPart(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	soft := func(cmd string) string {
		out, err := m.run(connID, cmd)
		if err != nil {
			return ""
		}
		return out
	}
	collectFirewall(soft, snap, mark, "")
}

// SampleFirewall 按指定类型采集防火墙段(kind 为空时自动探测, 优先 firewalld)。
// 供前端「防火墙类型切换」使用: 不复用通用段缓存, 由前端按轮询节奏/手动刷新驱动。
func (m *Monitor) SampleFirewall(connID, kind string) (*model.MonitorSnapshot, error) {
	snap := &model.MonitorSnapshot{Timestamp: time.Now().UTC().Format(time.RFC3339)}
	mark := newMark(snap, map[string]bool{})
	soft := func(cmd string) string {
		out, err := m.run(connID, cmd)
		if err != nil {
			return ""
		}
		return out
	}
	collectFirewall(soft, snap, mark, kind)
	return snap, nil
}

// collectSystem 采集系统基本信息。
func collectSystem(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	raw, err := m.run(connID, `cat /etc/os-release 2>/dev/null; echo __KERNEL__; uname -srm 2>/dev/null; echo __HOST__; hostname 2>/dev/null; echo __CPU__; grep -m1 -E 'model name|Hardware|Processor' /proc/cpuinfo 2>/dev/null; echo __FREQ__; grep -m1 'cpu MHz' /proc/cpuinfo 2>/dev/null; echo __NCORE__; grep -c '^processor' /proc/cpuinfo 2>/dev/null`)
	if err != nil || strings.TrimSpace(raw) == "" {
		mark("system", errReason(err), "无法读取 /etc/os-release、内核版本或主机名")
		return
	}
	snap.System = parseSystemInfo(raw)
	// 内存/Swap 总量取自基础段采集结果(若同次请求包含 base, 合并后前端可见)
	snap.System.MemoryMB = snap.MemTotalMB
	snap.System.SwapMB = snap.MemSwapTotalMB
	if snap.System.Hostname == "" && snap.System.Kernel == "" {
		mark("system", ReasonNoData, "系统信息解析为空")
	}
}

// collectHardware 采集硬件(DMI + 内存条)信息。
func collectHardware(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	run := func(cmd string) string {
		out, err := m.run(connID, cmd)
		if err != nil {
			return ""
		}
		return out
	}
	dmi := run(`for f in sys_vendor product_name product_serial bios_version bios_date board_vendor board_name; do echo "$f=$(cat /sys/class/dmi/id/$f 2>/dev/null)"; done`)
	if strings.TrimSpace(dmi) != "" {
		snap.Hardware = parseDMI(dmi)
	}
	if dmidecode := run("dmidecode -t memory 2>/dev/null"); strings.TrimSpace(dmidecode) != "" {
		snap.Hardware.Memory = parseDMIMemory(dmidecode)
	}
	if snap.Hardware.Manufacturer == "" && snap.Hardware.Product == "" && len(snap.Hardware.Memory) == 0 {
		mark("hardware", ReasonPermission, "无法读取 /sys/class/dmi/id 或 dmidecode(非物理机或权限受限)")
	}
}

// collectIPMI 采集 IPMI/BMC 信息。
func collectIPMI(m *Monitor, connID string, snap *model.MonitorSnapshot, mark markFunc) {
	run := func(cmd string) string {
		out, err := m.run(connID, cmd)
		if err != nil {
			return ""
		}
		return out
	}
	mc := run("command -v ipmitool >/dev/null 2>&1 && ipmitool mc info 2>/dev/null")
	if strings.TrimSpace(mc) != "" {
		snap.IPMI.Available = true
		snap.IPMI.Version = parseIPMIVersion(mc)
		snap.IPMI.Sensors = parseIPMISensors(run("ipmitool sensor 2>/dev/null | head -n 80"))
		return
	}
	snap.IPMI.Message = "未安装 ipmitool 或当前账号无权限访问 IPMI/BMC"
	mark("ipmi", ReasonMissingCmd, snap.IPMI.Message)
}
