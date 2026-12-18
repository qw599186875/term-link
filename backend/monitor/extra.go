package monitor

import (
	"bufio"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"termlink/backend/model"
)

// 本文件为扩展指标解析函数与防火墙探测; 采集调度见 sections.go。

// parseSystemInfo 解析 /etc/os-release + uname + hostname + cpuinfo 组合输出。
func parseSystemInfo(raw string) model.SystemInfo {
	info := model.SystemInfo{}
	sections := map[string][]string{}
	cur := "os"
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		switch t {
		case "__KERNEL__":
			cur = "kernel"
			continue
		case "__HOST__":
			cur = "host"
			continue
		case "__CPU__":
			cur = "cpu"
			continue
		case "__FREQ__":
			cur = "freq"
			continue
		case "__NCORE__":
			cur = "ncore"
			continue
		}
		if t != "" {
			sections[cur] = append(sections[cur], t)
		}
	}
	var osParts []string
	for _, l := range sections["os"] {
		if strings.HasPrefix(l, "PRETTY_NAME=") {
			info.OS = strings.Trim(strings.TrimPrefix(l, "PRETTY_NAME="), `"`)
		}
	}
	if info.OS == "" {
		for _, l := range sections["os"] {
			if strings.HasPrefix(l, "NAME=") {
				osParts = append(osParts, strings.Trim(strings.TrimPrefix(l, "NAME="), `"`))
			} else if strings.HasPrefix(l, "VERSION=") {
				osParts = append(osParts, strings.Trim(strings.TrimPrefix(l, "VERSION="), `"`))
			}
		}
		info.OS = strings.Join(osParts, " ")
	}
	if len(sections["kernel"]) > 0 {
		info.Kernel = sections["kernel"][0]
		if f := strings.Fields(info.Kernel); len(f) >= 3 {
			info.Arch = f[len(f)-1]
		}
	}
	if len(sections["host"]) > 0 {
		info.Hostname = sections["host"][0]
	}
	if len(sections["cpu"]) > 0 {
		l := sections["cpu"][0]
		if i := strings.Index(l, ":"); i >= 0 {
			info.CPUModel = strings.TrimSpace(l[i+1:])
		}
	}
	if len(sections["freq"]) > 0 {
		if i := strings.Index(sections["freq"][0], ":"); i >= 0 {
			info.CPUFreqMHz, _ = strconv.ParseFloat(strings.TrimSpace(sections["freq"][0][i+1:]), 64)
		}
	}
	if len(sections["ncore"]) > 0 {
		info.CPUCores, _ = strconv.Atoi(strings.TrimSpace(sections["ncore"][0]))
	}
	return info
}

// ipLinkName 从 `ip -o link show` 字段中提取网卡名(支持 "2: eth0:" 与 "3: eth0@if4:")。
func ipLinkName(f []string) string {
	if len(f) < 2 || !strings.HasSuffix(f[0], ":") {
		return ""
	}
	name := strings.TrimSuffix(f[1], ":")
	if !strings.Contains(name, ":") && !strings.HasSuffix(f[1], ":") {
		// 兼容旧格式 eth0: <...>
		name = strings.TrimSuffix(f[0], ":")
	}
	if i := strings.Index(name, "@"); i > 0 {
		name = name[:i]
	}
	return name
}

func parseIPLinkMAC(raw string) map[string]string {
	res := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 3 {
			continue
		}
		name := ipLinkName(f)
		if name == "" {
			continue
		}
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "link/ether" || f[i] == "link/ieee802.11" {
				res[name] = f[i+1]
				break
			}
		}
		if _, ok := res[name]; !ok {
			res[name] = ""
		}
	}
	return res
}

// parseIPLinkMTU 解析 `ip -o link show` 中各网卡 MTU。
func parseIPLinkMTU(raw string) map[string]int {
	out := map[string]int{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		name := ipLinkName(f)
		if name == "" {
			continue
		}
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "mtu" {
				if v, err := strconv.Atoi(f[i+1]); err == nil && v > 0 {
					out[name] = v
				}
				break
			}
		}
	}
	return out
}

// parseIPAddr 解析 `ip -o addr show`: 各网卡 IP 列表(去前缀长度)与 MTU 占位表。
func parseIPAddr(raw string) (map[string][]string, map[string]int) {
	ips := map[string][]string{}
	mtus := map[string]int{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 5 {
			continue
		}
		// 2: eth0    inet 192.168.1.10/24 brd ... scope global eth0
		if !strings.HasSuffix(f[0], ":") {
			continue
		}
		name := strings.TrimSuffix(f[1], ":")
		if i := strings.Index(name, "@"); i > 0 {
			name = name[:i]
		}
		if f[2] != "inet" && f[2] != "inet6" {
			continue
		}
		// 取 inet 地址字段作为 IP(去前缀长度)
		for _, tok := range f[3:] {
			if strings.Contains(tok, "/") {
				ip := strings.SplitN(tok, "/", 2)[0]
				if ip != "" {
					ips[name] = append(ips[name], ip)
				}
				break
			}
		}
	}
	return ips, mtus
}

// parseIPRoute 解析 `ip route show`: 每个网卡默认网关与默认路由网卡。
func parseIPRoute(raw string) (map[string]string, string) {
	gw := map[string]string{}
	defIf := ""
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) == 0 || f[0] != "default" {
			continue
		}
		via, dev := "", ""
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "via" {
				via = f[i+1]
			}
			if f[i] == "dev" {
				dev = f[i+1]
			}
		}
		if dev != "" {
			gw[dev] = via
			if defIf == "" {
				defIf = dev
			}
		}
	}
	return gw, defIf
}

// parseProcNetDev 解析 /proc/net/dev 各网卡累计收发字节。
func parseProcNetDev(raw string) (map[string]uint64, map[string]uint64) {
	rx := map[string]uint64{}
	tx := map[string]uint64{}
	for _, line := range strings.Split(raw, "\n") {
		if !strings.Contains(line, ":") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		name := strings.TrimSpace(parts[0])
		f := strings.Fields(parts[1])
		if name == "" || len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx[name] = r
		tx[name] = t
	}
	return rx, tx
}

func parseKVInt(raw string) map[string]int {
	res := map[string]int{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.SplitN(strings.TrimSpace(line), "=", 2)
		if len(f) != 2 || f[0] == "" {
			continue
		}
		v, err := strconv.Atoi(strings.TrimSpace(f[1]))
		if err != nil || v < 0 {
			continue
		}
		res[f[0]] = v
	}
	return res
}

// parsePorts 解析 ss -tulpnH 或 netstat -tulpn 输出。
func parsePorts(raw string) []model.PortInfo {
	list := []model.PortInfo{}
	usesSS := strings.Contains(raw, "users:((")
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Active Internet") || strings.HasPrefix(line, "Proto") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		proto := strings.ToLower(f[0])
		if !strings.HasPrefix(proto, "tcp") && !strings.HasPrefix(proto, "udp") {
			continue
		}
		var local, state, pidProc string
		if usesSS {
			// ss: Netid State Recv-Q Send-Q Local:Port Peer:Port Process
			if len(f) < 5 {
				continue
			}
			state = f[1]
			local = f[4]
			if len(f) > 6 {
				pidProc = strings.Join(f[6:], " ")
			}
		} else {
			// netstat: Proto Recv-Q Send-Q Local Peer State PID/Program
			if len(f) < 7 {
				continue
			}
			local = f[3]
			state = f[5]
			pidProc = strings.Join(f[6:], " ")
		}
		host, portStr := splitHostPortLoose(local)
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 {
			continue
		}
		p := model.PortInfo{
			Protocol: proto, Address: host, Port: port, State: state,
			Listen: strings.EqualFold(state, "LISTEN") || strings.EqualFold(state, "UNCONN") || strings.HasPrefix(proto, "udp"),
		}
		if idx := strings.Index(pidProc, "pid="); idx >= 0 {
			rest := pidProc[idx+4:]
			end := strings.IndexAny(rest, ",)")
			if end > 0 {
				rest = rest[:end]
			}
			v, _ := strconv.ParseUint(rest, 10, 32)
			p.PID = uint32(v)
		} else if i := strings.Index(pidProc, "/"); i > 0 {
			// netstat PID/Program
			v, _ := strconv.ParseUint(pidProc[:i], 10, 32)
			p.PID = uint32(v)
		}
		if idx := strings.Index(pidProc, "((\""); idx >= 0 {
			rest := pidProc[idx+3:]
			if end := strings.Index(rest, "\""); end > 0 {
				p.Process = rest[:end]
			}
		} else if i := strings.Index(pidProc, "/"); i >= 0 {
			p.Process = pidProc[i+1:]
		}
		list = append(list, p)
	}
	return list
}

// splitHostPortLoose 解析 ss 的本地地址(支持 0.0.0.0:22 / [::]:22 / *:22 / 127.0.0.1%lo:53)。
func splitHostPortLoose(s string) (string, string) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+1:]
}

type lsblkNode struct {
	Name       string      `json:"name"`
	KName      string      `json:"kname"`
	Type       string      `json:"type"`
	Size       json.Number `json:"size"`
	FSType     *string     `json:"fstype"`
	Mountpoint *string     `json:"mountpoint"`
	UUID       *string     `json:"uuid"`
	Model      *string     `json:"model"`
	State      *string     `json:"state"`
	Serial     *string     `json:"serial"`
	Children   []lsblkNode `json:"children"`
}
type lsblkOut struct {
	Blockdevices []lsblkNode `json:"blockdevices"`
}

// mergeLsblk 把 lsblk 的块设备/分区信息合并到 df 挂载列表中。
func mergeLsblk(dfDisks []model.DiskInfo, raw string) []model.DiskInfo {
	var out lsblkOut
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return dfDisks
	}
	byMount := map[string]int{}
	for i := range dfDisks {
		byMount[dfDisks[i].Mount] = i
	}
	var walk func(nodes []lsblkNode)
	seenMount := map[string]bool{}
	walk = func(nodes []lsblkNode) {
		for _, n := range nodes {
			if n.Type == "disk" || n.Type == "part" || n.Type == "lvm" || n.Type == "crypt" {
				mp := ""
				if n.Mountpoint != nil {
					mp = *n.Mountpoint
				}
				if mp != "" && mp != "[SWAP]" {
					if idx, ok := byMount[mp]; ok {
						if n.KName != "" {
							dfDisks[idx].Device = "/dev/" + n.KName
						}
						dfDisks[idx].Name = n.Name
						dfDisks[idx].Type = n.Type
						dfDisks[idx].Status = "mounted"
						if n.UUID != nil {
							dfDisks[idx].UUID = *n.UUID
						}
						if n.Model != nil {
							dfDisks[idx].Model = *n.Model
						}
						seenMount[mp] = true
					} else {
						size, _ := n.Size.Float64()
						fs := ""
						if n.FSType != nil {
							fs = *n.FSType
						}
						d := model.DiskInfo{
							Name: n.Name, Device: "/dev/" + n.KName, Type: n.Type,
							Mount: mp, FSType: fs, TotalGB: size / (1024 * 1024 * 1024),
							AvailGB: size / (1024 * 1024 * 1024), Status: "mounted", Mounted: true,
							Category: model.DiskCategoryPhysical, MountCount: 1,
						}
						if n.UUID != nil {
							d.UUID = *n.UUID
						}
						if n.Model != nil {
							d.Model = *n.Model
						}
						dfDisks = append(dfDisks, d)
						seenMount[mp] = true
					}
				} else if mp == "" && n.Type == "disk" && len(n.Children) == 0 {
					size, _ := n.Size.Float64()
					state := "unmounted"
					if n.State != nil && *n.State != "" {
						state = *n.State
					}
					fs := ""
					if n.FSType != nil {
						fs = *n.FSType
					}
					d := model.DiskInfo{
						Name: n.Name, Device: "/dev/" + n.KName, Type: n.Type,
						FSType: fs, TotalGB: size / (1024 * 1024 * 1024),
						AvailGB: size / (1024 * 1024 * 1024), Status: state,
						Category: model.DiskCategoryPhysical, MountCount: 1,
					}
					if n.UUID != nil {
						d.UUID = *n.UUID
					}
					if n.Model != nil {
						d.Model = *n.Model
					}
					dfDisks = append(dfDisks, d)
				}
			}
			walk(n.Children)
		}
	}
	walk(out.Blockdevices)
	// 过滤 df 中伪挂载: 只保留已挂载且有 real fs 的条目(df 已过滤)
	return dfDisks
}

func parseDMI(raw string) model.HardwareInfo {
	kv := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		if i := strings.Index(line, "="); i > 0 {
			kv[strings.TrimSpace(line[:i])] = strings.TrimSpace(line[i+1:])
		}
	}
	return model.HardwareInfo{
		Manufacturer: kv["sys_vendor"], Product: kv["product_name"], Serial: kv["product_serial"],
		BIOSVersion: kv["bios_version"], BIOSDate: kv["bios_date"],
		BoardVendor: kv["board_vendor"], BoardName: kv["board_name"],
	}
}

// parseDMIMemory 解析 dmidecode -t memory 的 Memory Device 块。
func parseDMIMemory(raw string) []model.MemoryModule {
	var out []model.MemoryModule
	var cur model.MemoryModule
	flush := func() {
		if cur.SizeMB > 0 {
			out = append(out, cur)
		}
		cur = model.MemoryModule{}
	}
	for _, line := range strings.Split(raw, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "Memory Device") {
			flush()
			continue
		}
		if i := strings.Index(l, ":"); i > 0 {
			k := strings.TrimSpace(l[:i])
			v := strings.TrimSpace(l[i+1:])
			switch k {
			case "Locator":
				cur.Locator = v
			case "Size":
				if strings.Contains(v, "GB") {
					n, _ := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(v, "GB")), 64)
					cur.SizeMB = uint64(n * 1024)
				} else if strings.Contains(v, "MB") {
					n, _ := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(v, "MB")), 64)
					cur.SizeMB = uint64(n)
				}
			case "Speed":
				cur.Speed = v
			case "Type":
				cur.Type = v
			case "Manufacturer":
				cur.Manufacturer = v
			case "Part Number":
				cur.PartNumber = v
			}
		}
	}
	flush()
	return out
}

func parseIPMIVersion(raw string) string {
	fw, ver := "", ""
	for _, line := range strings.Split(raw, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "Firmware Revision") {
			if i := strings.Index(l, ":"); i > 0 {
				fw = strings.TrimSpace(l[i+1:])
			}
		}
		if strings.HasPrefix(l, "IPMI Version") {
			if i := strings.Index(l, ":"); i > 0 {
				ver = strings.TrimSpace(l[i+1:])
			}
		}
	}
	if ver == "" && fw == "" {
		return ""
	}
	if fw != "" {
		return fmt.Sprintf("IPMI %s / 固件 %s", ver, fw)
	}
	return "IPMI " + ver
}

func parseIPMISensors(raw string) []model.IPMISensor {
	out := []model.IPMISensor{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Split(line, "|")
		if len(f) < 4 {
			continue
		}
		name := strings.TrimSpace(f[0])
		if name == "" {
			continue
		}
		out = append(out, model.IPMISensor{
			Name: name, Reading: strings.TrimSpace(f[1]),
			Unit: strings.TrimSpace(f[2]), Status: strings.TrimSpace(f[3]),
		})
	}
	return out
}

// firewallKinds 防火墙类型列表: 顺序即自动探测优先级(优先 firewalld)。
var firewallKinds = []string{"firewalld", "ufw", "nftables", "iptables"}

// firewallBins 防火墙类型 → 探测/采集命令名。
var firewallBins = map[string]string{"firewalld": "firewall-cmd", "ufw": "ufw", "nftables": "nft", "iptables": "iptables"}

func isFirewallKind(kind string) bool {
	for _, k := range firewallKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// fwZoneNamePattern firewalld zone 名称白名单(与 firewall-cmd 命名规则一致: 字母数字 _ -),
// 用于过滤远端 shell 启动噪声行以及校验默认 zone。
var fwZoneNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// lastNonEmptyLine 返回输出最后一个非空行(去除首尾空白)。
// 远端 shell 启动脚本(例如 nvm 自动切换提示)会向 stderr 打印多行文本, 经 CombinedOutput 合并在
// 真实输出之前, 且命令自身的 2>/dev/null 无法屏蔽; 因此状态类命令统一以最后一行为准。
func lastNonEmptyLine(raw string) string {
	lines := strings.Split(raw, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return ""
}

// fwProbeOK 探测命令是否存在/执行成功: 成功时输出固定标记 __TL_OK__, 只认最后一行,
// 避免 shell 启动噪声让「无输出/失败」被误判为成功。
func fwProbeOK(soft func(string) string, cmd string) bool {
	return lastNonEmptyLine(soft(cmd+` >/dev/null 2>&1 && echo __TL_OK__`)) == "__TL_OK__"
}

// isPIDLine 判断字符串是否为纯数字 PID(用于 pgrep 结果校验, 防止噪声被当成有进程)。
func isPIDLine(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// parseDefaultZone 从 `firewall-cmd --get-default-zone` 输出解析默认 zone:
// 取最后一个非空行并校验为合法 zone 名; 若已有 zone 列表, 还要求命中其中之一,
// 否则回退首个活跃 zone(避免把 shell 启动噪声文本当成默认 zone)。
func parseDefaultZone(raw string, zones []model.FirewallZone) string {
	cand := lastNonEmptyLine(raw)
	if !fwZoneNamePattern.MatchString(cand) {
		cand = ""
	}
	if len(zones) == 0 {
		return cand
	}
	if cand != "" {
		for _, z := range zones {
			if z.Name == cand {
				return cand
			}
		}
	}
	for _, z := range zones {
		if z.Active {
			return z.Name
		}
	}
	return ""
}

// detectFirewallAvailable 探测主机上已安装的防火墙命令(供前端切换视图类型)。
func detectFirewallAvailable(soft func(string) string) []string {
	avail := []string{}
	for _, k := range firewallKinds {
		if fwProbeOK(soft, "command -v "+firewallBins[k]) {
			avail = append(avail, k)
		}
	}
	return avail
}

// collectFirewall 探测并解析常见防火墙: 自动模式优先 firewalld, 其次 ufw / nftables / iptables;
// prefer 非空时强制按指定类型采集(前端切换视图), available 始终返回主机上已安装的类型。
func collectFirewall(soft func(string) string, snap *model.MonitorSnapshot, mark markFunc, prefer string) {
	prefer = strings.ToLower(strings.TrimSpace(prefer))
	if prefer != "" && !isFirewallKind(prefer) {
		prefer = ""
	}
	available := detectFirewallAvailable(soft)
	order := firewallKinds
	if prefer != "" {
		order = []string{prefer}
	}
	for _, kind := range order {
		forced := prefer != ""
		var fw model.FirewallInfo
		var ok bool
		switch kind {
		case "firewalld":
			fw, ok = probeFirewalld(soft, forced)
		case "ufw":
			fw, ok = probeUfw(soft, forced)
		case "nftables":
			fw, ok = probeNftables(soft, forced)
		case "iptables":
			fw, ok = probeIptables(soft, forced)
		}
		if !ok {
			continue
		}
		fw.Available = available
		snap.Firewall = fw
		return
	}
	snap.Firewall = model.FirewallInfo{
		Type: "unknown", Running: false, Status: "unavailable",
		Message: "未检测到可用防火墙(firewalld/ufw/nftables/iptables 不可用或权限不足)",
		Rules:   []model.FirewallRule{}, Available: available,
	}
	mark("firewall", ReasonNoData, "未检测到 firewalld/ufw/nftables/iptables(未安装或权限不足)")
}

// probeFirewalld 探测 firewalld: 优先 firewall-cmd --state, 失败时以 systemctl/pgrep 兜底
// (非 root 查询 DBus 常被拒绝, 但 systemd 服务状态可读); force=true 时始终返回 firewalld 视图。
func probeFirewalld(soft func(string) string, force bool) (model.FirewallInfo, bool) {
	if !fwProbeOK(soft, "command -v firewall-cmd") {
		if force {
			return model.FirewallInfo{Type: "firewalld", Status: "unavailable", Message: "未安装 firewall-cmd(firewalld 不可用)", Rules: []model.FirewallRule{}}, true
		}
		return model.FirewallInfo{}, false
	}
	// 只取最后一行: sudo/报错文本或 shell 启动噪声可能前置
	state := strings.ToLower(lastNonEmptyLine(soft("firewall-cmd --state 2>&1")))
	active := state == "running"
	if !active && strings.EqualFold(lastNonEmptyLine(soft("systemctl is-active firewalld 2>/dev/null")), "active") {
		active = true
	}
	if !active && isPIDLine(lastNonEmptyLine(soft("pgrep -x firewalld 2>/dev/null"))) {
		active = true
	}
	if !active {
		if !force {
			return model.FirewallInfo{}, false
		}
		// 未运行: 尝试离线查看永久配置(firewall-offline-cmd 不依赖 daemon)
		fw := model.FirewallInfo{Type: "firewalld", Running: false, Status: "inactive", Message: "firewalld 未运行(可查看离线永久配置)", Rules: []model.FirewallRule{}}
		if fwProbeOK(soft, "command -v firewall-offline-cmd") {
			fw.Zones = parseFirewalldZones(soft("firewall-offline-cmd --list-all-zones 2>/dev/null"))
			fw.DefaultZone = parseDefaultZone(soft("firewall-offline-cmd --get-default-zone 2>/dev/null"), fw.Zones)
			if len(fw.Zones) > 0 {
				fw.Rules = flattenFirewalldRules(fw.Zones, fw.DefaultZone)
				fw.Message = "firewalld 未运行, 当前为离线永久配置(firewall-offline-cmd)"
			}
		}
		return fw, true
	}
	fw := model.FirewallInfo{Type: "firewalld", Running: true, Status: "running", Rules: []model.FirewallRule{}}
	fw.Zones = parseFirewalldZones(soft("firewall-cmd --list-all-zones 2>/dev/null"))
	fw.DefaultZone = parseDefaultZone(soft("firewall-cmd --get-default-zone 2>/dev/null"), fw.Zones)
	panicRaw := strings.ToLower(lastNonEmptyLine(soft("firewall-cmd --query-panic 2>/dev/null")))
	fw.Panic = panicRaw == "yes" || panicRaw == "1" || panicRaw == "true"
	// 兼容字段: 用默认/首个活跃 zone 扁平化为规则列表(只读展示与旧前端兼容)
	fw.Rules = flattenFirewalldRules(fw.Zones, fw.DefaultZone)
	if len(fw.Zones) == 0 {
		fw.Message = "firewalld 运行中, 但未读取到 zone 配置(可能权限不足: 需 root 或在会话中开启监控 sudo 提权)"
	}
	return fw, true
}

// probeUfw 探测 ufw 状态。
func probeUfw(soft func(string) string, force bool) (model.FirewallInfo, bool) {
	out := soft("ufw status verbose 2>/dev/null")
	if strings.Contains(out, "Status: active") || strings.Contains(out, "Status: inactive") {
		running := strings.Contains(out, "Status: active")
		fw := model.FirewallInfo{Type: "ufw", Running: running, Status: map[bool]string{true: "active", false: "inactive"}[running], Rules: []model.FirewallRule{}}
		parseUfw(out, &fw)
		return fw, true
	}
	if force {
		return model.FirewallInfo{Type: "ufw", Status: "unavailable", Message: "ufw 无有效输出(可能未安装、未启用或权限不足)", Rules: []model.FirewallRule{}}, true
	}
	return model.FirewallInfo{}, false
}

// probeNftables 探测 nftables 规则集。
func probeNftables(soft func(string) string, force bool) (model.FirewallInfo, bool) {
	out := soft("nft list ruleset 2>/dev/null")
	if strings.TrimSpace(out) != "" {
		return model.FirewallInfo{Type: "nftables", Running: true, Status: "active", Rules: parseNft(out)}, true
	}
	if force {
		return model.FirewallInfo{Type: "nftables", Running: true, Status: "active", Message: "nft list ruleset 输出为空(未配置规则或权限不足)", Rules: []model.FirewallRule{}}, true
	}
	return model.FirewallInfo{}, false
}

// probeIptables 探测 iptables 规则(需包含策略行 "-P " 才视为有效输出)。
func probeIptables(soft func(string) string, force bool) (model.FirewallInfo, bool) {
	out := soft("iptables -S 2>/dev/null")
	if strings.TrimSpace(out) != "" && strings.Contains(out, "-P ") {
		return model.FirewallInfo{Type: "iptables", Running: true, Status: "active", Rules: parseIptables(out)}, true
	}
	if force {
		return model.FirewallInfo{Type: "iptables", Status: "unavailable", Message: "iptables -S 无有效输出(可能未安装或权限不足)", Rules: []model.FirewallRule{}}, true
	}
	return model.FirewallInfo{}, false
}

// parseFirewalldZones 解析 `firewall-cmd --list-all-zones` 输出为 zone 列表。
// 每个 zone 以顶格行开始(活跃 zone 带 " (active)" 后缀), 其后为缩进的 key: value 行;
// rich rules 可能跨多行(续行无已知 key 前缀), 归入当前 zone 的富规则列表。
func parseFirewalldZones(raw string) []model.FirewallZone {
	var zones []model.FirewallZone
	var cur *model.FirewallZone
	curKey := ""
	knownKeys := map[string]bool{
		"target": true, "icmp-block-inversion": true, "interfaces": true, "sources": true,
		"services": true, "ports": true, "protocols": true, "forward": true, "masquerade": true,
		"source-ports": true, "icmp-blocks": true, "rich rules": true,
	}
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
		if !indented {
			name := strings.TrimSpace(line)
			active := false
			if strings.HasSuffix(name, "(active)") {
				active = true
				name = strings.TrimSpace(strings.TrimSuffix(name, "(active)"))
			}
			// 过滤非 zone 行: 远端 shell 启动脚本噪声(如 nvm 提示)可能被合并在输出前部,
			// zone 名只允许字母数字 _ -, 噪声文本一律跳过且不改变当前 zone 归属。
			if !fwZoneNamePattern.MatchString(name) {
				cur = nil
				curKey = ""
				continue
			}
			zones = append(zones, model.FirewallZone{
				Name: name, Active: active,
				Interfaces: []string{}, Sources: []string{}, Services: []string{},
				Ports: []string{}, RichRules: []string{},
			})
			cur = &zones[len(zones)-1]
			curKey = ""
			continue
		}
		if cur == nil {
			continue
		}
		t := strings.TrimSpace(line)
		key, val, hasColon := t, "", false
		if i := strings.Index(t, ":"); i > 0 {
			key = strings.TrimSpace(t[:i])
			val = strings.TrimSpace(t[i+1:])
			hasColon = true
		}
		if hasColon && knownKeys[key] {
			curKey = key
			switch key {
			case "target":
				cur.Target = val
			case "interfaces":
				cur.Interfaces = strings.Fields(val)
			case "sources":
				cur.Sources = strings.Fields(val)
			case "services":
				cur.Services = strings.Fields(val)
			case "ports":
				cur.Ports = strings.Fields(val)
			case "masquerade":
				cur.Masquerade = val == "yes"
			case "rich rules":
				if val != "" {
					cur.RichRules = append(cur.RichRules, val)
				}
			}
			continue
		}
		// 续行: 当前处于 rich rules 区块时视为富规则文本
		if curKey == "rich rules" {
			cur.RichRules = append(cur.RichRules, t)
		}
	}
	if zones == nil {
		zones = []model.FirewallZone{}
	}
	for i := range zones {
		if zones[i].Interfaces == nil {
			zones[i].Interfaces = []string{}
		}
		if zones[i].Sources == nil {
			zones[i].Sources = []string{}
		}
		if zones[i].Services == nil {
			zones[i].Services = []string{}
		}
		if zones[i].Ports == nil {
			zones[i].Ports = []string{}
		}
		if zones[i].RichRules == nil {
			zones[i].RichRules = []string{}
		}
	}
	return zones
}

// flattenFirewalldRules 将指定 zone(默认 zone 优先, 否则首个活跃 zone)扁平化为规则列表。
func flattenFirewalldRules(zones []model.FirewallZone, defaultZone string) []model.FirewallRule {
	out := []model.FirewallRule{}
	pick := -1
	for i, z := range zones {
		if defaultZone != "" && z.Name == defaultZone {
			pick = i
			break
		}
	}
	if pick < 0 {
		for i, z := range zones {
			if z.Active {
				pick = i
				break
			}
		}
	}
	if pick < 0 && len(zones) > 0 {
		pick = 0
	}
	if pick < 0 {
		return out
	}
	z := zones[pick]
	for _, svc := range z.Services {
		out = append(out, model.FirewallRule{
			ID: "svc:" + svc, Name: svc, Protocol: "service", Action: "allow",
			Direction: "inbound", Enabled: true, Raw: "service=" + svc,
		})
	}
	for _, pp := range z.Ports {
		parts := strings.SplitN(pp, "/", 2)
		proto := ""
		if len(parts) == 2 {
			proto = parts[1]
		}
		out = append(out, model.FirewallRule{
			ID: "port:" + pp, Name: pp, Port: parts[0], Protocol: proto, Action: "allow",
			Direction: "inbound", Enabled: true, Raw: "port=" + pp,
		})
	}
	for _, rr := range z.RichRules {
		out = append(out, model.FirewallRule{
			ID: "rich:" + rr, Name: "rich rule", Protocol: "any", Action: "rich",
			Direction: "inbound", Enabled: true, Raw: rr,
		})
	}
	return out
}

func parseFirewalld(raw string, fw *model.FirewallInfo) {
	// services: ssh https  ports: 8080/tcp  rich rules: rule ...
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		parseCSV := func(prefix string) string {
			if strings.HasPrefix(t, prefix) {
				return strings.TrimSpace(strings.TrimPrefix(t, prefix))
			}
			return ""
		}
		if vals := parseCSV("services:"); vals != "" {
			for _, svc := range strings.Fields(vals) {
				fw.Rules = append(fw.Rules, model.FirewallRule{
					ID: "svc:" + svc, Name: svc, Protocol: "service", Action: "allow",
					Direction: "inbound", Enabled: true, Raw: "service=" + svc,
				})
			}
		}
		if vals := parseCSV("ports:"); vals != "" {
			for _, pp := range strings.Fields(vals) {
				parts := strings.SplitN(pp, "/", 2)
				proto := ""
				if len(parts) == 2 {
					proto = parts[1]
				}
				fw.Rules = append(fw.Rules, model.FirewallRule{
					ID: "port:" + pp, Name: pp, Port: parts[0], Protocol: proto, Action: "allow",
					Direction: "inbound", Enabled: true, Raw: "port=" + pp,
				})
			}
		}
		if vals := parseCSV("rich rules:"); vals != "" {
			fw.Rules = append(fw.Rules, model.FirewallRule{
				ID: "rich:" + vals, Name: "rich rule", Protocol: "any", Action: "rich",
				Direction: "inbound", Enabled: true, Raw: vals,
			})
		}
	}
}

func parseUfw(raw string, fw *model.FirewallInfo) {
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "Status:") || strings.HasPrefix(t, "To ") || strings.HasPrefix(t, "--") || strings.HasPrefix(t, "Default:") || strings.HasPrefix(t, "New profiles") || strings.HasPrefix(t, "Logging:") {
			continue
		}
		f := strings.Fields(t)
		if len(f) < 2 {
			continue
		}
		isAction := func(x string) bool {
			return x == "ALLOW" || x == "DENY" || x == "REJECT" || x == "LIMIT"
		}
		ai := -1
		for i, x := range f {
			if isAction(x) {
				ai = i
				break
			}
		}
		if ai <= 0 {
			continue
		}
		action := strings.ToLower(f[ai])
		target := strings.Join(f[:ai], " ")
		dir := "inbound"
		src := "anywhere"
		after := f[ai+1:]
		if len(after) > 0 && after[0] == "OUT" {
			dir = "outbound"
			after = after[1:]
		} else if len(after) > 0 && after[0] == "IN" {
			after = after[1:]
		}
		if len(after) > 0 {
			// 兼容 "from <cidr>" 与直接 "<cidr>"
			if after[0] == "from" && len(after) > 1 {
				src = after[1]
			} else {
				src = strings.Join(after, " ")
			}
		}
		first := f[0]
		port, proto := first, "any"
		// 格式: 22/tcp ALLOW IN Anywhere / 80 ALLOW Anywhere / 22/tcp (v6) ALLOW IN Anywhere (v6)
		parts := strings.SplitN(first, "/", 2)
		port = parts[0]
		if len(parts) == 2 {
			proto = parts[1]
		}
		fw.Rules = append(fw.Rules, model.FirewallRule{
			ID: fmt.Sprintf("ufw:%d", len(fw.Rules)+1), Name: target, Port: port, Protocol: proto,
			Direction: dir, Action: action, Source: src, Enabled: true, Raw: t,
		})
	}
}

func parseIptables(raw string) []model.FirewallRule {
	out := []model.FirewallRule{}
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "-A ") {
			continue
		}
		f := strings.Fields(t)
		rule := model.FirewallRule{ID: fmt.Sprintf("ipt:%d", len(out)+1), Name: f[1], Protocol: "any", Direction: "inbound", Action: "ACCEPT", Enabled: true, Raw: t}
		proto := "all"
		for i := 0; i < len(f); i++ {
			switch f[i] {
			case "-p":
				if i+1 < len(f) {
					proto = f[i+1]
					rule.Protocol = f[i+1]
				}
			case "--dport":
				if i+1 < len(f) {
					rule.Port = f[i+1]
				}
			case "-s":
				if i+1 < len(f) {
					rule.Source = f[i+1]
				}
			case "-j":
				if i+1 < len(f) {
					rule.Action = strings.ToLower(f[i+1])
				}
			case "--syn":
				rule.Direction = "inbound"
			}
		}
		rule.Name = f[1] + " " + proto
		out = append(out, rule)
	}
	return out
}

func parseNft(raw string) []model.FirewallRule {
	out := []model.FirewallRule{}
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if !strings.Contains(t, "accept") && !strings.Contains(t, "drop") && !strings.Contains(t, "reject") {
			continue
		}
		rule := model.FirewallRule{ID: fmt.Sprintf("nft:%d", len(out)+1), Name: "nft", Protocol: "any", Direction: "inbound", Action: "accept", Enabled: true, Raw: t}
		f := strings.Fields(t)
		for i := 0; i < len(f); i++ {
			tok := f[i]
			switch {
			case tok == "dport" && i+1 < len(f):
				rule.Port = strings.Trim(f[i+1], "{},;")
			case strings.HasPrefix(tok, "dport") && len(tok) > len("dport"):
				rule.Port = strings.Trim(strings.TrimPrefix(tok, "dport"), "{},;")
			case tok == "tcp" || tok == "udp":
				rule.Protocol = tok
			case tok == "accept" || tok == "drop" || tok == "reject":
				rule.Action = tok
			}
		}
		out = append(out, rule)
	}
	return out
}

// ensure bufio referenced for future streaming; keep imports stable if parsers change.
var _ = bufio.NewScanner
