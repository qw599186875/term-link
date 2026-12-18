package monitor

import (
	"strings"
	"testing"

	"termlink/backend/model"
)

func TestParsePortsSSAndNetstat(t *testing.T) {
	ss := `tcp   LISTEN 0      4096         0.0.0.0:22          0.0.0.0:*    users:(("sshd",pid=123,fd=3))
udp   UNCONN 0      0      127.0.0.53%lo:53          0.0.0.0:*    users:(("systemd-resolve",pid=456,fd=12))
tcp   ESTAB  0      0        10.0.0.5:22         10.0.0.2:51234  users:(("sshd",pid=789,fd=4))
`
	list := parsePorts(ss)
	if len(list) != 3 {
		t.Fatalf("期望 3 条端口, 实际 %d: %+v", len(list), list)
	}
	if list[0].Protocol != "tcp" || list[0].Port != 22 || list[0].PID != 123 || list[0].Process != "sshd" || !list[0].Listen {
		t.Fatalf("ss tcp 解析错误: %+v", list[0])
	}
	if list[1].Protocol != "udp" || list[1].Port != 53 || list[1].PID != 456 || !list[1].Listen || list[1].Address != "127.0.0.53%lo" {
		t.Fatalf("ss udp 解析错误: %+v", list[1])
	}
	if list[2].Listen || list[2].State != "ESTAB" {
		t.Fatalf("ss ESTAB 解析错误: %+v", list[2])
	}

	netstat := `Proto Recv-Q Send-Q Local Address           Foreign Address         State       PID/Program name
tcp        0      0 0.0.0.0:80              0.0.0.0:*               LISTEN      321/nginx
`
	nl := parsePorts(netstat)
	if len(nl) != 1 || nl[0].Port != 80 || nl[0].PID != 321 || nl[0].Process != "nginx" || !nl[0].Listen {
		t.Fatalf("netstat 解析错误: %+v", nl)
	}
}

func TestParseIPAddrRouteDevAndMTU(t *testing.T) {
	addrRaw := `2: eth0    inet 192.168.1.10/24 brd 192.168.1.255 scope global eth0
2: eth0    inet6 fe80::1/64 scope link
3: docker0    inet 172.17.0.1/16 brd 172.17.255.255 scope global docker0`
	ips, mtus := parseIPAddr(addrRaw)
	if len(ips["eth0"]) != 2 || ips["eth0"][0] != "192.168.1.10" || ips["eth0"][1] != "fe80::1" {
		t.Fatalf("IP 解析错误: %+v", ips)
	}
	if len(mtus) != 0 {
		t.Fatalf("parseIPAddr 不应填充 MTU: %+v", mtus)
	}

	linkRaw := `1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN
2: eth0: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc fq_codel state UP`
	linkMTU := parseIPLinkMTU(linkRaw)
	if linkMTU["eth0"] != 1500 || linkMTU["lo"] != 65536 {
		t.Fatalf("MTU 解析错误: %+v", linkMTU)
	}

	routeRaw := `default via 192.168.1.1 dev eth0 proto dhcp metric 100
172.17.0.0/16 dev docker0 scope link
192.168.1.0/24 dev eth0 proto kernel scope link`
	gw, defIf := parseIPRoute(routeRaw)
	if gw["eth0"] != "192.168.1.1" || defIf != "eth0" {
		t.Fatalf("路由解析错误: gw=%+v def=%q", gw, defIf)
	}

	devRaw := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1000 10 0 0 0 0 0 0 1000 10 0 0 0 0 0 0
  eth0: 2000 20 0 0 0 0 0 0 3000 30 0 0 0 0 0 0`
	rx, tx := parseProcNetDev(devRaw)
	if rx["eth0"] != 2000 || tx["eth0"] != 3000 {
		t.Fatalf("/proc/net/dev 解析错误: rx=%+v tx=%+v", rx, tx)
	}
	macs := parseIPLinkMAC("2: eth0: <BROADCAST,MULTICAST,UP> mtu 1500 link/ether 00:11:22:33:44:55 brd ff:ff:ff:ff:ff:ff")
	if macs["eth0"] != "00:11:22:33:44:55" {
		t.Fatalf("MAC 解析错误: %+v", macs)
	}
}

func TestMergeLsblk(t *testing.T) {
	df := []model.DiskInfo{
		{Device: "/dev/sda1", Mount: "/", FSType: "ext4", TotalGB: 100, UsedGB: 40, AvailGB: 60, Percent: 40},
	}
	raw := `{"blockdevices":[
	  {"name":"sda","kname":"sda","type":"disk","size":"107374182400","fstype":null,"mountpoint":null,"uuid":null,"model":"TEST SSD","state":"running","children":[
	    {"name":"sda1","kname":"sda1","type":"part","size":"107374182400","fstype":"ext4","mountpoint":"/","uuid":"uuid-1","model":null,"state":null}
	  ]},
	  {"name":"sdb","kname":"sdb","type":"disk","size":"21474836480","fstype":null,"mountpoint":null,"uuid":null,"model":"USB","state":"running","children":[]},
	  {"name":"sr0","kname":"sr0","type":"rom","size":"1073741312","fstype":null,"mountpoint":null,"uuid":null,"model":null,"state":null}
	]}`
	out := mergeLsblk(df, raw)
	if len(out) != 2 {
		t.Fatalf("期望 2 个磁盘(排除 rom), 实际 %d: %+v", len(out), out)
	}
	if out[0].Name != "sda1" || out[0].Device != "/dev/sda1" || out[0].Type != "part" || out[0].UUID != "uuid-1" || out[0].Status != "mounted" || out[0].Percent != 40 {
		t.Fatalf("合并已挂载分区出错: %+v", out[0])
	}
	if out[1].Name != "sdb" || out[1].Type != "disk" || out[1].Status != "running" || out[1].TotalGB != 20 {
		t.Fatalf("未挂载磁盘解析出错: %+v", out[1])
	}
	// 非法 JSON 原样返回 df
	if got := mergeLsblk(df, "not-json"); len(got) != 1 {
		t.Fatalf("非法 lsblk 应返回原 df: %+v", got)
	}
}

func TestParseFirewallFormats(t *testing.T) {
	fw := model.FirewallInfo{Type: "firewalld", Running: true}
	parseFirewalld(`public (active)
  services: ssh http
  ports: 8080/tcp 53/udp
  rich rules: rule family="ipv4" source address="1.2.3.4" accept`, &fw)
	if len(fw.Rules) != 5 {
		t.Fatalf("firewalld 规则数量错误: %d %+v", len(fw.Rules), fw.Rules)
	}
	if fw.Rules[2].Port != "8080" || fw.Rules[2].Protocol != "tcp" {
		t.Fatalf("firewalld 端口规则解析错误: %+v", fw.Rules[2])
	}

	ufw := model.FirewallInfo{Type: "ufw", Running: true}
	parseUfw(`Status: active
To                         Action      From
--                         ------      ----
22/tcp                     ALLOW IN    Anywhere
80                         ALLOW       Anywhere
53/udp                     DENY OUT    10.0.0.0/8
`, &ufw)
	if len(ufw.Rules) != 3 {
		t.Fatalf("ufw 规则数量错误: %d %+v", len(ufw.Rules), ufw.Rules)
	}
	if ufw.Rules[0].Port != "22" || ufw.Rules[0].Protocol != "tcp" || ufw.Rules[0].Action != "allow" || ufw.Rules[0].Direction != "inbound" {
		t.Fatalf("ufw 规则解析错误: %+v", ufw.Rules[0])
	}
	if ufw.Rules[2].Direction != "outbound" || ufw.Rules[2].Action != "deny" {
		t.Fatalf("ufw OUT 规则解析错误: %+v", ufw.Rules[2])
	}

	ipt := parseIptables(`-P INPUT ACCEPT
-A INPUT -p tcp --dport 22 -j ACCEPT
-A INPUT -s 10.0.0.0/8 -p udp --dport 161 -j DROP`)
	if len(ipt) != 2 || ipt[0].Protocol != "tcp" || ipt[0].Port != "22" || ipt[0].Action != "accept" {
		t.Fatalf("iptables 解析错误: %+v", ipt)
	}
	if ipt[1].Source != "10.0.0.0/8" || ipt[1].Action != "drop" {
		t.Fatalf("iptables 第二条解析错误: %+v", ipt[1])
	}

	nft := parseNft(`tcp dport 80 accept
ip saddr 1.2.3.4 drop`)
	if len(nft) != 2 || nft[0].Port != "80" || nft[0].Protocol != "tcp" || nft[1].Action != "drop" {
		t.Fatalf("nft 解析错误: %+v", nft)
	}
}

func TestParseSystemAndHardware(t *testing.T) {
	sysRaw := `PRETTY_NAME="Ubuntu 24.04"
NAME="Ubuntu"
__KERNEL__
Linux 6.8.0 x86_64
__HOST__
prod-01
__CPU__
model name	: Intel(R) Xeon(R) CPU E5
__FREQ__
cpu MHz		: 2500.000
__NCORE__
8`
	sys := parseSystemInfo(sysRaw)
	if sys.Hostname != "prod-01" || !strings.Contains(sys.OS, "Ubuntu 24.04") || !strings.Contains(sys.Kernel, "6.8.0") {
		t.Fatalf("系统信息解析错误: %+v", sys)
	}
	if strings.TrimSpace(sys.CPUModel) == "" || sys.CPUCores == 0 {
		t.Fatalf("CPU 信息解析错误: %+v", sys)
	}

	hw := parseDMI(`sys_vendor=Dell Inc.
product_name=PowerEdge R740
product_serial=ABC123
bios_version=2.1.0
bios_date=01/01/2024
board_vendor=Dell Inc.
board_name=0XXXXX`)
	if hw.Manufacturer != "Dell Inc." || hw.Product != "PowerEdge R740" || hw.BIOSVersion != "2.1.0" {
		t.Fatalf("DMI 解析错误: %+v", hw)
	}

	mems := parseDMIMemory(`Memory Device
	Size: 16 GB
	Type: DDR4
	Speed: 2933 MT/s
	Manufacturer: Samsung
	Serial Number: 12345678
	Locator: DIMM_A1
Memory Device
	Size: No Module Installed`)
	if len(mems) != 1 || mems[0].SizeMB != 16*1024 || mems[0].Locator != "DIMM_A1" || mems[0].Type != "DDR4" {
		t.Fatalf("内存条解析错误: %+v", mems)
	}

	sensors := parseIPMISensors(`CPU Temp         | 45.000     | degrees C  | ok
FAN1             | 3000.000   | RPM        | ok`)
	if len(sensors) != 2 || sensors[0].Name != "CPU Temp" {
		t.Fatalf("IPMI 传感器解析错误: %+v", sensors)
	}
}

// fakeFirewallSoft 按完整命令匹配返回预设输出(未配置的命令返回空串)。
func fakeFirewallSoft(m map[string]string) func(string) string {
	return func(cmd string) string { return m[cmd] }
}

func TestCollectFirewallPriorityAndSwitch(t *testing.T) {
	const zoneOut = "public (active)\n  target: default\n  interfaces: eth0\n  services: ssh dhcpv6-client\n"
	const iptOut = "-P INPUT ACCEPT\n-P FORWARD ACCEPT\n-A INPUT -p tcp --dport 22 -j ACCEPT\n"
	base := map[string]string{
		"command -v firewall-cmd >/dev/null 2>&1 && echo __TL_OK__": "/usr/bin/firewall-cmd\n__TL_OK__\n",
		"command -v iptables >/dev/null 2>&1 && echo __TL_OK__":     "/usr/sbin/iptables\n__TL_OK__\n",
		"firewall-cmd --state 2>&1":                                 "Authorization failed\n",
		"systemctl is-active firewalld 2>/dev/null":                 "active\n",
		"firewall-cmd --get-default-zone 2>/dev/null":               "public\n",
		"firewall-cmd --query-panic 2>/dev/null":                    "no\n",
		"firewall-cmd --list-all-zones 2>/dev/null":                 zoneOut,
		"iptables -S 2>/dev/null":                                   iptOut,
	}
	collect := func(prefer string, m map[string]string) model.FirewallInfo {
		snap := &model.MonitorSnapshot{}
		collectFirewall(fakeFirewallSoft(m), snap, newMark(snap, map[string]bool{}), prefer)
		return snap.Firewall
	}

	// 1) 自动模式: firewall-cmd --state 因权限失败但 systemd 显示 active, 仍应优先 firewalld
	fw := collect("", base)
	if fw.Type != "firewalld" || !fw.Running || fw.DefaultZone != "public" || len(fw.Zones) != 1 {
		t.Fatalf("自动探测应优先 firewalld: %+v", fw)
	}
	if len(fw.Available) != 2 || fw.Available[0] != "firewalld" || fw.Available[1] != "iptables" {
		t.Fatalf("available 应含已安装类型(优先 firewalld): %+v", fw.Available)
	}

	// 2) 指定类型: 强制切换为 iptables 查看
	fw = collect("iptables", base)
	if fw.Type != "iptables" || len(fw.Rules) == 0 {
		t.Fatalf("切换 iptables 后应返回 iptables 规则: %+v", fw)
	}
	if len(fw.Available) != 2 {
		t.Fatalf("切换后 available 应保留: %+v", fw.Available)
	}

	// 3) firewalld 未运行: 自动回退 iptables; 强制 firewalld 则读取离线永久配置
	offline := map[string]string{
		"command -v firewall-cmd >/dev/null 2>&1 && echo __TL_OK__":         "/usr/bin/firewall-cmd\n__TL_OK__\n",
		"command -v iptables >/dev/null 2>&1 && echo __TL_OK__":             "/usr/sbin/iptables\n__TL_OK__\n",
		"firewall-cmd --state 2>&1":                                         "not running\n",
		"systemctl is-active firewalld 2>/dev/null":                         "inactive\n",
		"iptables -S 2>/dev/null":                                           iptOut,
		"command -v firewall-offline-cmd >/dev/null 2>&1 && echo __TL_OK__": "/usr/bin/firewall-offline-cmd\n__TL_OK__\n",
		"firewall-offline-cmd --list-all-zones 2>/dev/null":                 zoneOut,
		"firewall-offline-cmd --get-default-zone 2>/dev/null":               "public\n",
	}
	fw = collect("", offline)
	if fw.Type != "iptables" {
		t.Fatalf("firewalld 未运行时自动模式应回退 iptables: %+v", fw)
	}
	fw = collect("firewalld", offline)
	if fw.Type != "firewalld" || fw.Running || len(fw.Zones) != 1 || !strings.Contains(fw.Message, "离线") {
		t.Fatalf("强制 firewalld 未运行时应展示离线配置: %+v", fw)
	}
}

// TestCollectFirewallIgnoresShellNoise 远端 shell 启动脚本的噪声输出(如 nvm 提示)会合并在命令输出前,
// 防火墙探测与解析必须只取真实结果: 默认 zone 不能是噪声文本, zone 列表不能混入噪声伪 zone,
// 未安装的类型不能被误判为可用, pgrep 噪声不能把未运行的 firewalld 判成运行。
func TestCollectFirewallIgnoresShellNoise(t *testing.T) {
	const noise = "N/A: version \"N/A -> N/A\" is not yet installed. You need to run \"nvm install N/A\" to install it before using it.\n"
	const zoneOut = "public (active)\n  target: default\n  interfaces: eth0\n  services: ssh\n" +
		"docker (active)\n  target: ACCEPT\n  ports: 8080/tcp\n"
	m := map[string]string{
		"command -v firewall-cmd >/dev/null 2>&1 && echo __TL_OK__": noise + "__TL_OK__\n",
		"firewall-cmd --state 2>&1":                                 noise + "running\n",
		"firewall-cmd --list-all-zones 2>/dev/null":                 noise + zoneOut,
		"firewall-cmd --get-default-zone 2>/dev/null":               noise + "public\n",
		"firewall-cmd --query-panic 2>/dev/null":                    noise + "no\n",
		// 未安装 ufw/nft/iptables: 探测命令无输出, 噪声不能让它们被当作可用
		"command -v ufw >/dev/null 2>&1 && echo __TL_OK__":      noise,
		"command -v nft >/dev/null 2>&1 && echo __TL_OK__":      noise,
		"command -v iptables >/dev/null 2>&1 && echo __TL_OK__": noise,
		// pgrep 只有噪声(无 PID)不能视为进程存在
		"pgrep -x firewalld 2>/dev/null": noise,
	}
	snap := &model.MonitorSnapshot{}
	collectFirewall(fakeFirewallSoft(m), snap, newMark(snap, map[string]bool{}), "")
	fw := snap.Firewall
	if fw.Type != "firewalld" || !fw.Running {
		t.Fatalf("应识别为运行中的 firewalld: %+v", fw)
	}
	if fw.DefaultZone != "public" {
		t.Fatalf("默认 zone 应为 public(不能含噪声): %q", fw.DefaultZone)
	}
	if fw.Panic {
		t.Fatalf("panic 应为 false: %+v", fw)
	}
	if len(fw.Zones) != 2 || fw.Zones[0].Name != "public" || fw.Zones[1].Name != "docker" {
		t.Fatalf("zone 列表不应混入噪声伪 zone: %+v", fw.Zones)
	}
	if len(fw.Available) != 1 || fw.Available[0] != "firewalld" {
		t.Fatalf("仅 firewalld 可用, 不应被噪声误判: %+v", fw.Available)
	}
}
