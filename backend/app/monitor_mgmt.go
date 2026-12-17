package app

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"termlink/backend/model"
)

// 监控中心磁盘/防火墙管理 API: 仅使用当前 SSH 登录账号权限, 不做 sudo 提权。
// 所有参数经过白名单校验与 shell 单引号转义, 避免命令注入。

var (
	reDevPath   = regexp.MustCompile(`^/dev/[A-Za-z0-9._/@:-]+$`)
	reAbsPath   = regexp.MustCompile(`^/[A-Za-z0-9._/@:+ -]*$`)
	rePortRange = regexp.MustCompile(`^[0-9]{1,5}(:[0-9]{1,5})?$`)
	reSource    = regexp.MustCompile(`^[A-Za-z0-9._:/% -]*$`)
	reRuleName  = regexp.MustCompile(`^[A-Za-z0-9@._:-]*$`)
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var diskFSTypes = map[string]bool{
	"ext4": true, "ext3": true, "ext2": true, "xfs": true, "btrfs": true,
	"vfat": true, "exfat": true, "ntfs": true, "iso9660": true,
}

// MonitorDiskAction 远端磁盘管理动作入口。
// 需求决议(Q11): 监控中心磁盘页改为完全只读, 挂载/卸载/格式化/新增/删除/扩容等写操作全部下线。
// 保留函数签名防止旧前端/桥接层调用时报方法不存在, 统一返回明确提示。
func (a *App) MonitorDiskAction(connectionID, action, device, mountPoint, fsType, confirm string) (string, error) {
	return "", errors.New("磁盘写操作已下线: 监控中心磁盘页当前为只读展示, 不支持挂载/卸载/格式化/扩容")
}

// diskActionLegacy 原磁盘写操作实现(已下线, 仅留档参考, 不再被调用)。
// action: mount/unmount/format/add/remove/expand; device 为 /dev/... 或镜像文件路径;
// mountPoint 为绝对路径; fsType 为文件系统; confirm 在 format/remove 时必须为 "CONFIRM"。
func (a *App) diskActionLegacy(connectionID, action, device, mountPoint, fsType, confirm string) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	action = strings.ToLower(strings.TrimSpace(action))
	device = strings.TrimSpace(device)
	mountPoint = strings.TrimSpace(mountPoint)
	fsType = strings.ToLower(strings.TrimSpace(fsType))
	checkMount := func() error {
		if mountPoint == "" || mountPoint == "/" || !reAbsPath.MatchString(mountPoint) || strings.Contains(mountPoint, "..") {
			return errors.New("非法的挂载点路径")
		}
		return nil
	}
	checkDev := func() error {
		if device == "" || !reDevPath.MatchString(device) {
			return errors.New("非法的设备路径(需以 /dev/ 开头)")
		}
		return nil
	}
	checkFS := func() error {
		if !diskFSTypes[fsType] {
			return errors.New("不支持的文件系统类型: " + fsType)
		}
		return nil
	}
	var cmd string
	switch action {
	case "mount":
		if err := checkDev(); err != nil {
			return "", err
		}
		if err := checkMount(); err != nil {
			return "", err
		}
		if err := checkFS(); err != nil {
			return "", err
		}
		cmd = "mkdir -p " + shellQuote(mountPoint) + " && mount -t " + fsType + " " + shellQuote(device) + " " + shellQuote(mountPoint) + " 2>&1"
	case "unmount":
		if err := checkMount(); err != nil {
			return "", err
		}
		cmd = "umount " + shellQuote(mountPoint) + " 2>&1"
	case "format":
		if confirm != "CONFIRM" {
			return "", errors.New("格式化操作需要二次确认")
		}
		if err := checkDev(); err != nil {
			return "", err
		}
		if err := checkFS(); err != nil {
			return "", err
		}
		var mk string
		switch fsType {
		case "ext4", "ext3", "ext2":
			mk = "mkfs." + fsType + " -F " + shellQuote(device)
		case "xfs":
			mk = "mkfs.xfs -f " + shellQuote(device)
		case "btrfs":
			mk = "mkfs.btrfs -f " + shellQuote(device)
		case "vfat":
			mk = "mkfs.vfat -F 32 " + shellQuote(device)
		case "exfat":
			mk = "mkfs.exfat -f " + shellQuote(device)
		case "ntfs":
			mk = "mkfs.ntfs -f " + shellQuote(device)
		default:
			return "", errors.New("该文件系统不支持格式化: " + fsType)
		}
		cmd = mk + " 2>&1"
	case "add":
		// 设备为普通文件时先挂载为 loop 设备, 再挂载到目标目录; 块设备则直接挂载。
		if device == "" || (strings.HasPrefix(device, "/dev/") && !reDevPath.MatchString(device)) || strings.Contains(device, "..") {
			return "", errors.New("非法的设备或镜像文件路径")
		}
		if err := checkMount(); err != nil {
			return "", err
		}
		if err := checkFS(); err != nil {
			return "", err
		}
		cmd = "mkdir -p " + shellQuote(mountPoint) + " && " +
			"if [ -b " + shellQuote(device) + " ]; then mount -t " + fsType + " " + shellQuote(device) + " " + shellQuote(mountPoint) +
			"; else L=$(losetup --find --show " + shellQuote(device) + ") && mount -t " + fsType + " \"$L\" " + shellQuote(mountPoint) + "; fi 2>&1"
	case "remove":
		if confirm != "CONFIRM" {
			return "", errors.New("删除/卸载磁盘挂载需要二次确认")
		}
		if err := checkMount(); err != nil {
			return "", err
		}
		cmd = "umount " + shellQuote(mountPoint) + " 2>&1"
		if device != "" && strings.HasPrefix(device, "/dev/loop") {
			cmd += " && losetup -d " + shellQuote(device) + " 2>&1"
		}
	case "expand":
		if err := checkDev(); err != nil {
			return "", err
		}
		if fsType == "" {
			fsType = "ext4"
		}
		if err := checkFS(); err != nil {
			return "", err
		}
		switch fsType {
		case "xfs":
			if err := checkMount(); err != nil {
				return "", err
			}
			cmd = "xfs_growfs " + shellQuote(mountPoint) + " 2>&1"
		case "btrfs":
			if err := checkMount(); err != nil {
				return "", err
			}
			cmd = "btrfs filesystem resize max " + shellQuote(mountPoint) + " 2>&1"
		default:
			cmd = "resize2fs " + shellQuote(device) + " 2>&1"
		}
	default:
		return "", errors.New("不支持的磁盘操作: " + action)
	}
	out, err := a.ssh.ExecOutput(connectionID, cmd)
	if err != nil {
		return out, wrapPermissionErr(err, out)
	}
	return strings.TrimSpace(out), nil
}

// MonitorFirewallAction 执行防火墙管理动作: add/delete/update/save/reload/enable/disable。
// firewallType: firewalld/ufw/iptables/nftables。
func (a *App) MonitorFirewallAction(connectionID, firewallType, action string, rule model.FirewallRule, confirm bool) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	firewallType = strings.ToLower(strings.TrimSpace(firewallType))
	action = strings.ToLower(strings.TrimSpace(action))
	if (action == "delete" || action == "update" || action == "enable" || action == "disable") && !confirm {
		return "", errors.New("该防火墙操作需要二次确认")
	}
	port := strings.TrimSpace(rule.Port)
	proto := strings.ToLower(strings.TrimSpace(rule.Protocol))
	if proto == "" || proto == "service" || proto == "any" {
		proto = "tcp"
	}
	if proto != "tcp" && proto != "udp" && proto != "icmp" && proto != "all" {
		return "", errors.New("不支持的协议: " + proto)
	}
	dir := strings.ToLower(strings.TrimSpace(rule.Direction))
	if dir == "" || dir == "in" || dir == "input" {
		dir = "inbound"
	}
	if dir == "out" || dir == "output" {
		dir = "outbound"
	}
	if dir != "inbound" && dir != "outbound" {
		return "", errors.New("不支持的方向: " + rule.Direction)
	}
	act := strings.ToLower(strings.TrimSpace(rule.Action))
	if act == "" {
		act = "allow"
	}
	switch act {
	case "allow", "deny", "reject", "drop", "accept", "limit":
	default:
		return "", errors.New("不支持的动作: " + rule.Action)
	}
	src := strings.TrimSpace(rule.Source)
	if src == "anywhere" || src == "any" {
		src = ""
	}
	if src != "" && !reSource.MatchString(src) {
		return "", errors.New("非法的来源地址")
	}
	name := strings.TrimSpace(rule.Name)
	if name != "" && !reRuleName.MatchString(name) {
		return "", errors.New("非法的规则/服务名称")
	}
	validPort := func() error {
		if !rePortRange.MatchString(port) {
			return errors.New("端口格式不正确(示例 8080 或 8000:8010)")
		}
		for _, p := range strings.Split(port, ":") {
			n, _ := strconv.Atoi(p)
			if n < 1 || n > 65535 {
				return errors.New("端口需在 1-65535 之间")
			}
		}
		return nil
	}
	var cmd string
	switch firewallType {
	case "firewalld":
		svc := rule.Protocol == "service" || (rule.Name != "" && port == "")
		switch action {
		case "add", "update":
			if svc {
				if name == "" {
					return "", errors.New("请填写服务名称")
				}
				cmd = "firewall-cmd --permanent --add-service=" + shellQuote(name) + " 2>&1"
			} else {
				if err := validPort(); err != nil {
					return "", err
				}
				cmd = "firewall-cmd --permanent --add-port=" + shellQuote(port+"/"+proto) + " 2>&1"
			}
			if action == "update" && rule.Raw != "" {
				cmd = "firewall-cmd --permanent --remove-port=" + shellQuote(strings.TrimPrefix(rule.Raw, "port=")) + " 2>&1; " + cmd
			}
			cmd += " && firewall-cmd --reload 2>&1"
		case "delete":
			if svc {
				if name == "" {
					return "", errors.New("请填写服务名称")
				}
				cmd = "firewall-cmd --permanent --remove-service=" + shellQuote(name) + " 2>&1"
			} else {
				if err := validPort(); err != nil {
					return "", err
				}
				cmd = "firewall-cmd --permanent --remove-port=" + shellQuote(port+"/"+proto) + " 2>&1"
			}
			cmd += " && firewall-cmd --reload 2>&1"
		case "save":
			cmd = "firewall-cmd --runtime-to-permanent 2>&1"
		case "reload":
			cmd = "firewall-cmd --reload 2>&1"
		case "enable":
			cmd = "systemctl enable --now firewalld 2>&1"
		case "disable":
			cmd = "systemctl disable --now firewalld 2>&1"
		default:
			return "", errors.New("firewalld 不支持的操作: " + action)
		}
	case "ufw":
		ruleSpec := func() (string, error) {
			portSpec := port
			if port == "" {
				return "", errors.New("请填写端口或服务名")
			}
			if rePortRange.MatchString(port) {
				if err := validPort(); err != nil {
					return "", err
				}
				portSpec = port + "/" + proto
			} else if !reRuleName.MatchString(port) {
				return "", errors.New("非法的端口/服务名")
			}
			return portSpec, nil
		}
		ufwAct := act
		if ufwAct == "drop" || ufwAct == "accept" {
			ufwAct = "allow"
		}
		switch action {
		case "add", "update":
			ps, err := ruleSpec()
			if err != nil {
				return "", err
			}
			cmd = "ufw " + ufwAct + " " + shellQuote(ps) + " 2>&1"
			if src != "" {
				cmd = "ufw " + ufwAct + " from " + shellQuote(src) + " to any port " + shellQuote(strings.SplitN(port, ":", 2)[0]) + " proto " + proto + " 2>&1"
			}
			if action == "update" && rule.Raw != "" {
				cmd = "ufw --force delete " + shellQuote(rule.Raw) + " 2>&1; " + cmd
			}
		case "delete":
			ps, err := ruleSpec()
			if err != nil {
				return "", err
			}
			cmd = "ufw --force delete " + shellQuote(ufwAct+" "+ps) + " 2>&1"
		case "save":
			return "ufw 规则修改后会自动保存", nil
		case "reload":
			cmd = "ufw reload 2>&1"
		case "enable":
			cmd = "ufw --force enable 2>&1"
		case "disable":
			cmd = "ufw --force disable 2>&1"
		default:
			return "", errors.New("ufw 不支持的操作: " + action)
		}
	case "iptables":
		chain := "INPUT"
		if dir == "outbound" {
			chain = "OUTPUT"
		}
		target := "ACCEPT"
		if act == "deny" || act == "drop" || act == "reject" {
			target = "DROP"
		}
		var spec string
		if proto != "all" && port != "" {
			if err := validPort(); err != nil {
				return "", err
			}
			spec = "-p " + proto + " --dport " + port
		} else if proto != "all" {
			spec = "-p " + proto
		}
		if src != "" {
			spec += " -s " + src
		}
		spec += " -j " + target
		switch action {
		case "add":
			cmd = "iptables -A " + chain + " " + spec + " 2>&1"
		case "delete", "update":
			if action == "update" && rule.Raw != "" {
				cmd = "iptables -D " + shellQuote(rule.Raw) + " 2>&1"
			} else {
				cmd = "iptables -D " + chain + " " + spec + " 2>&1"
			}
		case "save":
			cmd = "iptables-save 2>&1"
		case "reload":
			cmd = "iptables-restore < /etc/iptables/rules.v4 2>&1"
		default:
			return "", errors.New("iptables 不支持该操作: " + action)
		}
	case "nftables":
		expr := ""
		if proto == "tcp" || proto == "udp" {
			if err := validPort(); err != nil {
				return "", err
			}
			expr = proto + " dport " + strings.SplitN(port, ":", 2)[0] + " " + act
			if act == "deny" || act == "drop" {
				expr = proto + " dport " + strings.SplitN(port, ":", 2)[0] + " drop"
			}
			if act == "allow" || act == "accept" {
				expr = proto + " dport " + strings.SplitN(port, ":", 2)[0] + " accept"
			}
		} else {
			expr = act
			if act == "allow" {
				expr = "accept"
			}
		}
		switch action {
		case "add":
			cmd = "nft add rule inet filter input " + expr + " 2>&1"
		case "delete", "update":
			if strings.TrimSpace(rule.Raw) == "" {
				return "", errors.New("nftables 删除规则需要指定原始规则句柄")
			}
			cmd = "nft delete rule " + shellQuote(rule.Raw) + " 2>&1"
		case "save":
			return "", errors.New("nftables 请使用当前系统的 nftables 服务保存规则")
		case "reload":
			cmd = "nft -f /etc/nftables.conf 2>&1"
		default:
			return "", errors.New("nftables 不支持该操作: " + action)
		}
	default:
		return "", errors.New("不支持的防火墙类型: " + firewallType)
	}
	out, err := a.ssh.ExecOutput(connectionID, cmd)
	if err != nil {
		return out, wrapPermissionErr(err, out)
	}
	return strings.TrimSpace(out), nil
}

// wrapPermissionErr 把常见权限错误归类为明确提示(不自动 sudo)。
func wrapPermissionErr(err error, out string) error {
	text := strings.ToLower(out + " " + err.Error())
	if strings.Contains(text, "permission denied") || strings.Contains(text, "operation not permitted") ||
		strings.Contains(text, "must be root") || strings.Contains(text, "you need to be root") ||
		strings.Contains(text, "are you root") || strings.Contains(text, "not authorized") {
		msg := strings.TrimSpace(out)
		if msg != "" {
			return errors.New("权限不足(需要 root 登录执行): " + msg)
		}
		return errors.New("权限不足(需要 root 登录执行)")
	}
	return err
}
