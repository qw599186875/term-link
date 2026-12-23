package aix

import (
	"regexp"
	"strings"

	"termlink/backend/model"
)

// SSH 命令内置安全策略。
// 判定顺序: deny(强制拒绝, 不可覆盖) → destructive(需用户二次确认) → normal(直接执行)。
// AI 只能受策略约束, 无法修改规则或给自己授权。

var (
	// sshSegmentSplitRe 拆分复合命令(&& / || / ; / | / 换行)。
	sshSegmentSplitRe = regexp.MustCompile(`(?:&&|\|\||[;|\n])+`)
	// sshEmbeddedCmdRe 提取 sh -c "..." / bash -c '...' 中嵌套执行的命令。
	sshEmbeddedCmdRe = regexp.MustCompile(`(?:^|[\s;&|])(?:sudo\s+)?(?:ba|z|da)?sh\s+-c\s+(?:"([^"]*)"|'([^']*)')`)
	// sshPipeExecRe 检测通过管道把下载或输出内容交给解释器执行。
	sshPipeExecRe = regexp.MustCompile(`\|\s*(?:sudo\s+)?(?:(?:ba|z|da)?sh|python[0-9.]*|perl|ruby)\b`)
	// sshForkBombRe 检测 fork 炸弹。
	sshForkBombRe = regexp.MustCompile(`:\(\)\s*\{.*\};\s*:`)
	// sshWriteEtcRe 检测重定向覆盖 /etc 下的系统配置。
	sshWriteEtcRe = regexp.MustCompile(`>>?\s*/etc/`)
	// sshDdOfDevRe 检测 dd 直接写块设备。
	sshDdOfDevRe = regexp.MustCompile(`\bof=/dev/`)
)

// sshRiskRank 风险等级排序, 数值越大越危险。
func sshRiskRank(level string) int {
	switch level {
	case model.AISshRiskDeny:
		return 3
	case model.AISshRiskDestructive:
		return 2
	default:
		return 1
	}
}

// ClassifySSHCommand 判定一条 SSH 命令的风险等级与原因。
// 返回的 level 取值: model.AISshRiskDeny / AISshRiskDestructive / AISshRiskNormal。
func ClassifySSHCommand(command string) (level, reason string) {
	return classifySSHCommand(command, 0)
}

// 命令决策动作。
const (
	// SSHDecisionAuto 直接自动执行。
	SSHDecisionAuto = "auto"
	// SSHDecisionConfirm 暂停并等待用户二次确认。
	SSHDecisionConfirm = "confirm"
	// SSHDecisionScript 不执行, 转为脚本卡片由用户自行决定。
	SSHDecisionScript = "script"
	// SSHDecisionDeny 强制拒绝, 不执行。
	SSHDecisionDeny = "deny"
)

// SSHCommandDecision 统一权限决策结果。
type SSHCommandDecision struct {
	Risk     string // normal | write | destructive | deny
	Reason   string
	Action   string // auto | confirm | script | deny
	ReadOnly bool
}

// DecideSSHCommand 按当前模式对一条 shell 命令做唯一决策(fail-safe):
//   - 建议模式: 只读自动执行; 写/危险操作转脚本卡片; 硬性禁止直接拒绝。
//   - 标准模式: 只读自动执行; 其余(含无法识别为只读的命令)与危险操作一律确认; 硬性禁止拒绝。
//   - 全权限模式: 除硬性禁止需逐条确认外全部自动执行。
//
// 三种模式共用此函数, 避免判断逻辑分散。
func DecideSSHCommand(mode, command string) SSHCommandDecision {
	level, reason := ClassifySSHCommand(command)
	readOnly := level == model.AISshRiskNormal && IsSSHReadOnlyCommand(command)
	risk := level
	if level == model.AISshRiskNormal && !readOnly {
		risk = model.AISshRiskWrite
	}
	d := SSHCommandDecision{Risk: risk, Reason: reason, ReadOnly: readOnly}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case model.AISshModeFull:
		if level == model.AISshRiskDeny {
			d.Action = SSHDecisionConfirm
			if d.Reason == "" {
				d.Reason = "命中硬性禁止清单"
			}
			return d
		}
		d.Action = SSHDecisionAuto
		return d
	case model.AISshModeStandard:
		switch {
		case level == model.AISshRiskDeny:
			d.Action = SSHDecisionDeny
		case readOnly:
			d.Action = SSHDecisionAuto
		default:
			d.Action = SSHDecisionConfirm
			if d.Reason == "" {
				d.Reason = "该命令会改变服务器状态，执行前需二次确认"
			}
		}
		return d
	default: // 建议模式(及未知模式按最保守的建议模式处理)
		switch {
		case level == model.AISshRiskDeny:
			d.Action = SSHDecisionDeny
		case readOnly:
			d.Action = SSHDecisionAuto
		default:
			d.Action = SSHDecisionScript
		}
		return d
	}
}

// classifySSHCommand 递归判定(处理 sh -c 嵌套命令, 最多两层)。
func classifySSHCommand(command string, depth int) (string, string) {
	raw := strings.TrimSpace(command)
	if raw == "" {
		return model.AISshRiskNormal, ""
	}
	level, reason := model.AISshRiskNormal, ""
	raise := func(l, r string) {
		if sshRiskRank(l) > sshRiskRank(level) {
			level, reason = l, r
		}
	}
	if sshForkBombRe.MatchString(raw) {
		return model.AISshRiskDeny, "疑似 fork 炸弹，会耗尽系统资源"
	}
	if sshPipeExecRe.MatchString(raw) {
		raise(model.AISshRiskDestructive, "通过管道直接把下载或输出内容交给解释器执行")
	}
	for _, seg := range sshSegmentSplitRe.Split(raw, -1) {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		l, r := classifySSHSegment(seg)
		raise(l, r)
		if level == model.AISshRiskDeny {
			return level, reason
		}
	}
	// 嵌套在 sh -c "..." 里的命令按更严格等级处理。
	if depth < 2 {
		for _, m := range sshEmbeddedCmdRe.FindAllStringSubmatch(raw, -1) {
			inner := m[1]
			if inner == "" {
				inner = m[2]
			}
			l, r := classifySSHCommand(inner, depth+1)
			raise(l, r)
		}
	}
	return level, reason
}

// classifySSHSegment 判定单段命令的风险。
func classifySSHSegment(seg string) (string, string) {
	fields := stripShellPrefixes(strings.Fields(seg))
	if len(fields) == 0 {
		return model.AISshRiskNormal, ""
	}
	head := strings.TrimSpace(fields[0])
	if idx := strings.LastIndex(head, "/"); idx >= 0 {
		head = head[idx+1:]
	}
	args := fields[1:]
	// mkfs / mkfs.ext4 / mkfs.xfs 等格式化命令。
	if strings.HasPrefix(head, "mkfs") {
		return model.AISshRiskDeny, "格式化文件系统(mkfs)"
	}
	switch head {
	case "rm":
		if hasArg(args, "--no-preserve-root") {
			return model.AISshRiskDeny, "强制删除系统根目录(--no-preserve-root)"
		}
		for _, t := range nonOptionArgs(args) {
			if isRootTarget(t) {
				return model.AISshRiskDeny, "删除系统根目录"
			}
		}
		return model.AISshRiskDestructive, "删除文件或目录(rm)"
	case "wipefs":
		return model.AISshRiskDeny, "清空磁盘设备签名"
	case "dd":
		if sshDdOfDevRe.MatchString(seg) {
			return model.AISshRiskDeny, "dd 直接写入块设备，会破坏磁盘数据"
		}
	case "shutdown", "reboot", "poweroff", "halt":
		return model.AISshRiskDeny, "关机或重启系统"
	case "init":
		if len(args) > 0 && (args[0] == "0" || args[0] == "6") {
			return model.AISshRiskDeny, "切换运行级别(关机/重启)"
		}
	case "chmod":
		if hasMode777(nonOptionArgs(args)) {
			return model.AISshRiskDestructive, "将文件权限设置为 777"
		}
	case "chown":
		if hasRecursiveFlag(args) {
			return model.AISshRiskDestructive, "递归修改文件属主"
		}
	case "kill", "pkill", "killall":
		return model.AISshRiskDestructive, "终止进程"
	case "truncate", "shred":
		return model.AISshRiskDestructive, "清空或销毁文件内容"
	case "userdel", "groupdel":
		return model.AISshRiskDestructive, "删除系统用户或用户组"
	case "crontab":
		if hasArg(args, "-r") {
			return model.AISshRiskDestructive, "删除全部定时任务"
		}
	case "apt", "apt-get", "yum", "dnf", "zypper":
		if containsAnyWord(args, "remove", "purge", "autoremove") {
			return model.AISshRiskDestructive, "卸载软件包"
		}
	case "rpm", "dpkg":
		if containsAnyWord(args, "-e", "--erase", "-r", "--remove", "-P", "--purge") {
			return model.AISshRiskDestructive, "卸载软件包"
		}
	case "iptables":
		if containsAnyWord(args, "-F", "--flush", "-X") {
			return model.AISshRiskDestructive, "清空防火墙规则"
		}
	case "nft":
		if len(args) > 0 && args[0] == "flush" {
			return model.AISshRiskDestructive, "清空防火墙规则"
		}
	case "setenforce":
		if len(args) == 0 || args[0] == "0" || strings.EqualFold(args[0], "permissive") {
			return model.AISshRiskDestructive, "关闭 SELinux 强制模式"
		}
	case "systemctl":
		return classifySystemctl(args)
	case "service":
		return classifyService(args)
	case "docker":
		return classifyDocker(args)
	case "xargs":
		// 通过 xargs 批量执行删除类命令。
		if len(args) > 0 {
			sub := commandHead(stripShellPrefixes(args))
			if sub == "rm" || sub == "rmdir" || sub == "shred" || sub == "mkfs" {
				return model.AISshRiskDestructive, "通过 xargs 批量执行删除类命令"
			}
		}
	}
	// 重定向写入 /etc 下的系统配置(如 cat > /etc/xxx、tee /etc/yyy 不涉及此判断)。
	if sshWriteEtcRe.MatchString(seg) {
		return model.AISshRiskDestructive, "写入系统配置目录 /etc"
	}
	return model.AISshRiskNormal, ""
}

// commandHead 返回参数列表中的命令名(取首词并去掉路径前缀)。
func commandHead(fields []string) string {
	if len(fields) == 0 {
		return ""
	}
	head := fields[0]
	if idx := strings.LastIndex(head, "/"); idx >= 0 {
		head = head[idx+1:]
	}
	return head
}

// classifySystemctl 判定 systemctl 命令。
func classifySystemctl(args []string) (string, string) {
	na := nonOptionArgs(args)
	if len(na) == 0 {
		return model.AISshRiskNormal, ""
	}
	action := na[0]
	switch action {
	case "reboot", "poweroff", "halt", "kexec", "rescue", "emergency":
		return model.AISshRiskDeny, "关机、重启或切换救援模式"
	case "stop", "disable", "restart", "reload", "mask", "kill", "isolate":
		if len(na) >= 2 && isCriticalService(na[1]) {
			return model.AISshRiskDestructive, "停止或重启关键服务，可能导致当前 SSH 连接中断"
		}
	}
	return model.AISshRiskNormal, ""
}

// classifyService 判定 service 命令(service <name> <action>)。
func classifyService(args []string) (string, string) {
	na := nonOptionArgs(args)
	if len(na) < 2 {
		return model.AISshRiskNormal, ""
	}
	unit, action := na[0], na[1]
	if action == "stop" || action == "restart" || action == "reload" || action == "force-reload" {
		if isCriticalService(unit) {
			return model.AISshRiskDestructive, "停止或重启关键服务，可能导致当前 SSH 连接中断"
		}
	}
	return model.AISshRiskNormal, ""
}

// classifyDocker 判定 docker 命令中的删除类子命令。
func classifyDocker(args []string) (string, string) {
	na := nonOptionArgs(args)
	if len(na) == 0 {
		return model.AISshRiskNormal, ""
	}
	sub := na[0]
	switch sub {
	case "rm", "rmi":
		return model.AISshRiskDestructive, "删除 Docker 容器或镜像"
	case "volume", "network":
		if len(na) >= 2 && (na[1] == "rm" || na[1] == "remove" || na[1] == "prune") {
			return model.AISshRiskDestructive, "删除 Docker 卷或网络"
		}
	case "image", "container":
		if len(na) >= 2 && (na[1] == "prune" || na[1] == "rm" || na[1] == "remove") {
			return model.AISshRiskDestructive, "删除 Docker 容器或镜像"
		}
	case "system":
		if len(na) >= 2 && na[1] == "prune" {
			return model.AISshRiskDestructive, "清理 Docker 系统资源"
		}
	}
	return model.AISshRiskNormal, ""
}

// isCriticalService 判断是否属于断连/安全相关关键服务。
func isCriticalService(unit string) bool {
	u := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(unit), ".service"))
	switch u {
	case "sshd", "ssh", "network", "networkmanager", "firewalld", "iptables", "nftables", "auditd":
		return true
	}
	return false
}

// shellPrefixWords 可从命令前面去掉的前缀命令(不影响实际执行的命令判定)。
var shellPrefixWords = map[string]struct{}{
	"sudo": {}, "doas": {}, "nohup": {}, "time": {}, "nice": {}, "ionice": {},
	"command": {}, "exec": {}, "builtin": {}, "env": {},
}

// stripShellPrefixes 去掉 sudo/env/nohup 等前缀命令与环境变量赋值, 返回实际命令的参数列表。
func stripShellPrefixes(fields []string) []string {
	i := 0
	for i < len(fields) {
		f := fields[i]
		if _, ok := shellPrefixWords[f]; ok {
			prefix := f
			i++
			// 跳过前缀命令自身的选项: sudo -u root / nice -n 10 等带值选项额外跳一个值。
			for i < len(fields) && strings.HasPrefix(fields[i], "-") {
				opt := fields[i]
				i++
				if (prefix == "sudo" || prefix == "doas") && (opt == "-u" || opt == "-g" || opt == "-C" || opt == "-p" || opt == "-h") && i < len(fields) {
					i++
				}
				if (prefix == "nice" || prefix == "ionice") && (opt == "-n" || opt == "-c") && i < len(fields) {
					i++
				}
			}
			continue
		}
		if isEnvAssignment(f) {
			i++
			continue
		}
		break
	}
	if i >= len(fields) {
		return nil
	}
	return fields[i:]
}

// isEnvAssignment 判断是否为 VAR=value 形式的环境变量赋值。
func isEnvAssignment(s string) bool {
	eq := strings.IndexByte(s, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || (i > 0 && c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// nonOptionArgs 返回非选项参数(跳过以 - 开头的选项, 支持 -- 之后全部视为参数)。
func nonOptionArgs(args []string) []string {
	out := make([]string, 0, len(args))
	afterEnd := false
	for _, a := range args {
		if afterEnd {
			out = append(out, a)
			continue
		}
		if a == "--" {
			afterEnd = true
			continue
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			continue
		}
		out = append(out, a)
	}
	return out
}

// hasArg 判断参数列表中是否含指定参数(精确匹配)。
func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

// containsAnyWord 判断参数列表中是否含任一参数(精确匹配)。
func containsAnyWord(args []string, words ...string) bool {
	for _, a := range args {
		for _, w := range words {
			if a == w {
				return true
			}
		}
	}
	return false
}

// hasRecursiveFlag 判断是否带递归选项(如 -R / -r / --recursive)。
func hasRecursiveFlag(args []string) bool {
	for _, a := range args {
		if a == "--recursive" || a == "-R" {
			return true
		}
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsAny(a[1:], "Rr") {
			return true
		}
	}
	return false
}

// hasMode777 判断 chmod 的目标权限参数是否为 777 或 0777。
func hasMode777(args []string) bool {
	for _, a := range args {
		if a == "777" || a == "0777" || strings.EqualFold(a, "a+rwx") {
			return true
		}
	}
	return false
}

// isRootTarget 判断删除目标是否为系统根目录(/、/*、/. 等)。
func isRootTarget(t string) bool {
	switch strings.TrimSpace(t) {
	case "/", "/*", "/.", "/..", "/./", "/.//":
		return true
	}
	return false
}

// ===================== 只读命令判定(建议模式自动执行范围) =====================
//
// 建议模式下 AI 可自动执行「只读查询」命令并读取输出; 写操作只生成脚本卡片交给用户决定是否执行。
// 判定采用「白名单 + 写特征排除」的保守策略: 只有明确识别为只读且不含输出重定向、命令替换等
// 潜在写特征时才返回 true; 无法识别的命令一律视为写操作(不自动执行)。
// 该判定只决定建议模式是否自动执行, 不改变 ClassifySSHCommand 的 deny/destructive 风险评估。

var (
	// sshHarmlessRedirectRe 无害重定向: 丢弃输出到 /dev/null、文件描述符合并(2>&1)等, 不写文件。
	sshHarmlessRedirectRe = regexp.MustCompile(`(?:[0-9]?|&)>>?\s*/dev/null\b|[0-9]*>&[0-9]+`)
	// sshSedWriteScriptRe 匹配 sed 脚本中写文件(w)或执行命令(e/s///e)的指令(保守近似)。
	sshSedWriteScriptRe = regexp.MustCompile(`(?:^|[;\n\s/0-9$])w\s+\S|/[gpiI0-9]*e[gpiI0-9]*(?:\s|;|$)`)
	// sshAwkExecRe 匹配 awk 中调用外部命令或管道输出的特征。
	sshAwkExecRe = regexp.MustCompile(`\bsystem\s*\(|\|\s*"|"\s*\|`)
)

// sshReadOnlySimpleHeads 明确只读且无需额外参数约束的常见命令。
var sshReadOnlySimpleHeads = map[string]struct{}{
	"ls": {}, "cat": {}, "tac": {}, "head": {}, "nl": {}, "strings": {},
	"grep": {}, "egrep": {}, "fgrep": {}, "rg": {}, "zcat": {}, "zgrep": {},
	"wc": {}, "cut": {}, "tr": {}, "paste": {}, "column": {}, "comm": {},
	"diff": {}, "cmp": {}, "join": {}, "fold": {}, "fmt": {}, "rev": {},
	"expand": {}, "unexpand": {}, "md5sum": {}, "sha1sum": {}, "sha224sum": {},
	"sha256sum": {}, "sha384sum": {}, "sha512sum": {}, "cksum": {}, "base64": {},
	"stat": {}, "file": {}, "du": {}, "df": {}, "lsblk": {}, "lsmod": {},
	"lspci": {}, "lsusb": {}, "lscpu": {}, "free": {}, "uptime": {}, "uname": {},
	"whoami": {}, "id": {}, "groups": {}, "nproc": {}, "arch": {}, "locale": {},
	"lsb_release": {}, "getent": {}, "tty": {}, "w": {}, "who": {}, "last": {},
	"lastlog": {}, "logname": {}, "users": {}, "ps": {}, "pgrep": {}, "pidof": {},
	"ss": {}, "netstat": {}, "lsof": {}, "pwd": {}, "cd": {}, "true": {}, "false": {},
	"test": {}, "[": {}, "which": {}, "whereis": {}, "type": {}, "basename": {},
	"dirname": {}, "realpath": {}, "readlink": {}, "expr": {}, "seq": {},
	"echo": {}, "printf": {}, "jq": {}, "getenforce": {}, "sestatus": {},
	"lsattr": {}, "getfacl": {}, "dig": {}, "nslookup": {}, "host": {},
	"traceroute": {}, "tracepath": {}, "apt-cache": {}, "dpkg-query": {},
	"iptables-save": {}, "ip6tables-save": {},
}

// sshHostnameReadFlags hostname 的只读选项(带其他参数表示修改主机名)。
var sshHostnameReadFlags = map[string]struct{}{
	"-f": {}, "--fqdn": {}, "--long": {}, "-s": {}, "--short": {}, "-i": {}, "--ip-address": {},
	"-I": {}, "--all-ip-addresses": {}, "-d": {}, "--domain": {}, "-A": {}, "--all-fqdns": {},
	"-y": {}, "--yp": {}, "--nis": {}, "-a": {}, "--alias": {},
}

// IsSSHReadOnlyCommand 判断命令是否可在建议模式下自动执行(只读查询)。
// 保守原则: 含命令替换、输出重定向、后台执行、未知命令一律返回 false。
func IsSSHReadOnlyCommand(command string) bool {
	raw := strings.TrimSpace(command)
	if raw == "" || sshForkBombRe.MatchString(raw) || sshPipeExecRe.MatchString(raw) {
		return false
	}
	return sshReadOnlyCommand(raw)
}

// sshReadOnlyCommand 校验整条复合命令: 每个分段都必须是只读命令。
func sshReadOnlyCommand(command string) bool {
	// 命令替换可能执行任意子命令, 保守不自动执行。
	if strings.Contains(command, "$(") || strings.Contains(command, "`") {
		return false
	}
	segs := sshSegmentSplitRe.Split(command, -1)
	if len(segs) > 64 {
		return false
	}
	saw := false
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		saw = true
		if !sshSegmentReadOnly(seg) {
			return false
		}
	}
	return saw
}

// sshSegmentReadOnly 判定单个命令分段(已按 && || ; | 换行 拆分)是否只读。
func sshSegmentReadOnly(seg string) bool {
	seg = strings.TrimSpace(seg)
	if seg == "" {
		return true
	}
	// 末尾单个 & 表示后台执行, 可能留下常驻进程。
	if strings.HasSuffix(seg, "&") && !strings.HasSuffix(seg, "&&") {
		return false
	}
	// 去掉无害重定向后再检查输出重定向(引号内的 > 也按保守处理)。
	cleaned := sshHarmlessRedirectRe.ReplaceAllString(seg, " ")
	if strings.Contains(cleaned, ">") {
		return false
	}
	fields := stripShellPrefixes(strings.Fields(cleaned))
	if len(fields) == 0 {
		return true
	}
	head := commandHead(fields)
	args := fields[1:]
	switch head {
	case "find":
		// 带删除/执行/写文件动作的 find 不是只读。
		for _, a := range args {
			switch a {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls":
				return false
			}
		}
		return true
	case "sed":
		for _, a := range args {
			if a == "-i" || strings.HasPrefix(a, "-i") || a == "--in-place" || strings.HasPrefix(a, "--in-place=") {
				return false
			}
		}
		return !sshSedWriteScriptRe.MatchString(cleaned)
	case "awk", "gawk", "mawk", "nawk":
		return !sshAwkExecRe.MatchString(cleaned)
	case "sort":
		return !hasShortFlag(args, "o") && !hasLongFlag(args, "--output") && !hasLongFlag(args, "--compress-program")
	case "uniq":
		// 第二个位置参数是输出文件, 属于写操作。
		return len(nonOptionArgs(args)) <= 1
	case "tail":
		// -f / -F / --follow / --pid 会持续跟随挂起; --retry 同理。
		return !hasShortFlag(args, "fF") && !hasLongFlag(args, "--follow") && !hasLongFlag(args, "--retry") && !hasLongFlag(args, "--pid")
	case "date":
		if hasShortFlag(args, "s") || hasLongFlag(args, "--set") {
			return false
		}
		return true
	case "journalctl":
		if hasShortFlag(args, "f") || hasLongFlag(args, "--follow") {
			return false
		}
		for _, a := range args {
			switch {
			case a == "--rotate", a == "--flush", a == "--sync", a == "--relinquish-var", a == "--setup-keys", a == "--update-catalog",
				strings.HasPrefix(a, "--vacuum-"):
				return false
			}
		}
		return true
	case "dmesg":
		return !hasShortFlag(args, "cC") && !hasLongFlag(args, "--clear") && !hasLongFlag(args, "--read-clear")
	case "sysctl":
		if hasShortFlag(args, "wp") || hasLongFlag(args, "--write") || hasLongFlag(args, "--load") || hasLongFlag(args, "--system") {
			return false
		}
		// 位置参数含 "=" 表示设置内核参数(sysctl key=value)。
		for _, a := range nonOptionArgs(args) {
			if strings.Contains(a, "=") {
				return false
			}
		}
		return true
	case "hostname":
		for _, a := range args {
			if _, ok := sshHostnameReadFlags[a]; !ok {
				return false
			}
		}
		return true
	case "hostnamectl":
		na := nonOptionArgs(args)
		return len(na) == 0 || na[0] == "status" || na[0] == "show"
	case "timedatectl":
		na := nonOptionArgs(args)
		if len(na) == 0 {
			return true
		}
		switch na[0] {
		case "status", "show", "list-timezones", "timesync-status", "show-timesync":
			return true
		}
		return false
	case "localectl":
		na := nonOptionArgs(args)
		if len(na) == 0 {
			return true
		}
		switch na[0] {
		case "status", "show",
			"list-locales", "list-keymaps", "list-x11-keymap-models", "list-x11-keymap-layouts",
			"list-x11-keymap-variants", "list-x11-keymap-options":
			return true
		}
		return false
	case "systemctl":
		return sshSystemctlReadOnly(args)
	case "service":
		na := nonOptionArgs(args)
		return len(na) >= 2 && na[len(na)-1] == "status"
	case "crontab":
		if hasShortFlag(args, "er") || hasAnyExact(args, "--edit", "--remove") {
			return false
		}
		return hasShortFlag(args, "l") || hasLongFlag(args, "--list")
	case "ip":
		return sshIPReadOnly(args)
	case "ifconfig":
		na := nonOptionArgs(args)
		for _, a := range args {
			if strings.HasPrefix(a, "-") && a != "-a" && a != "-s" && a != "-v" {
				return false
			}
		}
		// 只允许无参、只带读选项或仅指定单个接口名(两个位置参数如 eth0 up 属于修改)。
		return len(na) <= 1
	case "arp":
		return !hasShortFlag(args, "dsf") && !hasLongFlag(args, "--delete") && !hasLongFlag(args, "--set") && !hasLongFlag(args, "--file")
	case "route":
		return !containsAnyWord(nonOptionArgs(args), "add", "del", "delete", "flush")
	case "iptables", "ip6tables":
		if hasShortFlag(args, "AIDFPXNRZE") {
			return false
		}
		for _, a := range args {
			switch {
			case strings.HasPrefix(a, "--append"), strings.HasPrefix(a, "--insert"), strings.HasPrefix(a, "--delete"),
				strings.HasPrefix(a, "--flush"), strings.HasPrefix(a, "--policy"), strings.HasPrefix(a, "--new-chain"),
				strings.HasPrefix(a, "--delete-chain"), strings.HasPrefix(a, "--rename-chain"), strings.HasPrefix(a, "--zero"),
				strings.HasPrefix(a, "--replace"):
				return false
			}
		}
		return hasShortFlag(args, "LS") || hasAnyExact(args, "--list", "--list-rules")
	case "nft":
		if hasShortFlag(args, "f") || hasLongFlag(args, "--file") {
			return false
		}
		na := nonOptionArgs(args)
		return len(na) > 0 && na[0] == "list"
	case "firewall-cmd":
		return sshFirewallCmdReadOnly(args)
	case "ufw":
		na := nonOptionArgs(args)
		return len(na) > 0 && (na[0] == "status" || na[0] == "show")
	case "dpkg":
		if hasAnyExact(args, "-i", "--install", "-r", "--remove", "-P", "--purge", "--unpack", "--configure", "--set-selections") {
			return false
		}
		return hasAnyExact(args, "-l", "--list", "-s", "--status", "-L", "--listfiles", "-S", "--search",
			"-I", "--info", "-p", "--print-avail", "--get-selections", "--verify", "--audit", "-c", "--contents")
	case "rpm":
		query := false
		for _, a := range args {
			if a == "-i" || a == "--install" || a == "-U" || a == "--upgrade" || a == "-F" || a == "--freshen" ||
				a == "-e" || a == "--erase" || a == "--reinstall" || a == "--import" || a == "--rebuilddb" || a == "--initdb" ||
				strings.HasPrefix(a, "--install") || strings.HasPrefix(a, "--erase") || strings.HasPrefix(a, "--upgrade") {
				return false
			}
			if strings.HasPrefix(a, "-q") || strings.HasPrefix(a, "--query") || a == "-V" || a == "--verify" || a == "-K" || a == "--checksig" {
				query = true
			}
		}
		return query
	case "apt", "apt-get":
		na := nonOptionArgs(args)
		if len(na) == 0 {
			return false
		}
		switch na[0] {
		case "list", "show", "search", "policy", "depends", "rdepends", "showsrc", "changelog":
			return true
		}
		return false
	case "yum", "dnf":
		na := nonOptionArgs(args)
		if len(na) == 0 {
			return false
		}
		switch na[0] {
		case "list", "info", "search", "repolist", "repinfo", "provides", "whatprovides", "deplist", "repoquery", "check-update":
			return true
		}
		return false
	case "apk":
		na := nonOptionArgs(args)
		if len(na) == 0 {
			return false
		}
		switch na[0] {
		case "info", "search", "list", "policy", "dot", "deps", "version", "audit":
			return true
		}
		return false
	case "docker":
		return sshDockerReadOnly(args)
	case "kubectl":
		return sshKubectlReadOnly(args)
	case "curl":
		return sshCurlReadOnly(args)
	case "ping", "ping6":
		// 未指定次数/截止时间会一直 ping, 不自动执行。
		return hasShortFlag(args, "cw") || hasLongFlag(args, "--count") || hasLongFlag(args, "--deadline")
	case "nginx":
		if hasShortFlag(args, "s") {
			return false
		}
		return hasShortFlag(args, "tTvV")
	case "vmstat", "iostat":
		// 带间隔参数会持续输出; 仅无位置参数(只输出一次)时允许。
		return len(nonOptionArgs(args)) == 0
	}
	_, ok := sshReadOnlySimpleHeads[head]
	return ok
}

// sshSystemctlReadOnly 判断 systemctl 是否为只读查询动作。
func sshSystemctlReadOnly(args []string) bool {
	na := nonOptionArgs(args)
	if len(na) == 0 {
		// 无子命令(如默认列出单元、--failed、--version)均为只读。
		return true
	}
	switch na[0] {
	case "status", "is-active", "is-enabled", "is-failed", "show", "cat", "help",
		"list-units", "list-unit-files", "list-sockets", "list-timers", "list-jobs",
		"list-dependencies", "list-machines", "list-automounts", "get-default", "show-environment":
		return true
	}
	return false
}

// sshIPReadOnly 判断 ip 命令是否为只读查询(addr/route/link 等 show/list, 且不含写动作)。
func sshIPReadOnly(args []string) bool {
	if hasAnyExact(args, "-b", "-batch", "-force") || hasLongFlag(args, "--batch") || hasLongFlag(args, "--force") {
		// -b/--batch 会批量执行文件中的命令, --force 可能忽略错误继续修改。
		return false
	}
	sub := ""
	rest := make([]string, 0, 4)
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if sub == "" {
			sub = a
			continue
		}
		rest = append(rest, a)
	}
	writeWords := []string{"add", "del", "delete", "change", "replace", "flush", "append", "prepend", "save", "restore", "set"}
	switch sub {
	case "addr", "address", "a":
		return !containsAnyWord(rest, writeWords...)
	case "route", "r", "ro":
		return !containsAnyWord(rest, writeWords...)
	case "link", "l":
		return !containsAnyWord(rest, writeWords...)
	case "neigh", "neighbor", "n":
		return !containsAnyWord(rest, writeWords...)
	case "rule", "ru":
		return !containsAnyWord(rest, writeWords...)
	case "netns":
		if len(rest) == 0 {
			return false
		}
		return rest[0] == "list" || rest[0] == "identify" || rest[0] == "pids"
	case "tunnel", "tun":
		return len(rest) == 0 || rest[0] == "show" || rest[0] == "list"
	case "maddress", "maddr", "m":
		return len(rest) == 0 || rest[0] == "show"
	}
	return false
}

// sshFirewallCmdReadOnly 判断 firewall-cmd 是否为查询操作(含 --list*/--get*/--state/--query* 且无修改动作)。
func sshFirewallCmdReadOnly(args []string) bool {
	hasRead := false
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--add-"), strings.HasPrefix(a, "--remove-"), strings.HasPrefix(a, "--set-"),
			strings.HasPrefix(a, "--change-"), strings.HasPrefix(a, "--delete-"), strings.HasPrefix(a, "--new-"),
			strings.HasPrefix(a, "--reload"), strings.HasPrefix(a, "--complete-reload"), strings.HasPrefix(a, "--panic-"),
			a == "--runtime-to-permanent":
			return false
		case a == "--state" || a == "--list-all" || a == "--list-all-zones" ||
			strings.HasPrefix(a, "--list-") || strings.HasPrefix(a, "--get-") || strings.HasPrefix(a, "--query-"):
			hasRead = true
		}
	}
	return hasRead
}

// sshDockerReadOnly 判断 docker 子命令是否为只读查询(避免删除/启停/执行类子命令)。
func sshDockerReadOnly(args []string) bool {
	na := nonOptionArgs(args)
	if len(na) == 0 {
		return false
	}
	notFollow := func() bool {
		return !hasShortFlag(args, "f") && !hasLongFlag(args, "--follow")
	}
	switch na[0] {
	case "ps", "images", "version", "info", "port", "top", "diff", "history", "search", "inspect":
		return true
	case "logs":
		return notFollow()
	case "stats":
		return hasLongFlag(args, "--no-stream")
	case "image":
		return len(na) >= 2 && (na[1] == "ls" || na[1] == "list" || na[1] == "inspect" || na[1] == "history")
	case "container":
		if len(na) < 2 {
			return false
		}
		switch na[1] {
		case "ls", "list", "inspect", "top", "port", "diff":
			return true
		case "logs":
			return notFollow()
		}
		return false
	case "volume", "network":
		return len(na) >= 2 && (na[1] == "ls" || na[1] == "list" || na[1] == "inspect")
	case "system":
		return len(na) >= 2 && na[1] == "df"
	case "compose":
		if len(na) < 2 {
			return false
		}
		switch na[1] {
		case "ps", "images", "config", "top":
			return true
		case "logs":
			return notFollow()
		}
		return false
	}
	return false
}

// sshKubectlReadOnly 判断 kubectl 子命令是否为只读查询。
func sshKubectlReadOnly(args []string) bool {
	na := nonOptionArgs(args)
	if len(na) == 0 {
		return false
	}
	switch na[0] {
	case "get", "describe", "top", "version", "cluster-info", "api-resources", "api-versions", "explain":
		return true
	case "logs":
		return !hasShortFlag(args, "f") && !hasLongFlag(args, "--follow")
	case "auth":
		return len(na) >= 2 && na[1] == "can-i"
	}
	return false
}

// sshCurlReadOnly 判断 curl 是否为只读请求: 非 POST 等写请求、不输出到文件。
func sshCurlReadOnly(args []string) bool {
	for _, a := range args {
		switch {
		case a == "-o" || a == "-O" || a == "-d" || a == "-F" || a == "-T" || a == "-X" || a == "-c" || a == "-K" || a == "-D" || a == "-J":
			return false
		case strings.HasPrefix(a, "--output"), strings.HasPrefix(a, "--remote-name"), strings.HasPrefix(a, "--data"),
			strings.HasPrefix(a, "--form"), strings.HasPrefix(a, "--upload-file"), strings.HasPrefix(a, "--request"),
			strings.HasPrefix(a, "--cookie-jar"), strings.HasPrefix(a, "--config"), strings.HasPrefix(a, "--dump-header"),
			strings.HasPrefix(a, "--trace"), strings.HasPrefix(a, "--stderr"), strings.HasPrefix(a, "--create-dirs"),
			strings.HasPrefix(a, "--json"):
			return false
		case strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsAny(a[1:], "oOdFTXcKDJ"):
			return false
		}
	}
	return true
}

// hasShortFlag 判断短选项(单横线, 可按 -nvL 形式合并)中是否包含任一字符。
func hasShortFlag(args []string, letters string) bool {
	for _, a := range args {
		if len(a) < 2 || a[0] != '-' || a[1] == '-' {
			continue
		}
		if strings.ContainsAny(a[1:], letters) {
			return true
		}
	}
	return false
}

// hasLongFlag 判断长选项(支持 --name 与 --name=value 两种写法)是否出现。
func hasLongFlag(args []string, names ...string) bool {
	for _, a := range args {
		for _, n := range names {
			if a == n || strings.HasPrefix(a, n+"=") {
				return true
			}
		}
	}
	return false
}

// hasAnyExact 判断参数列表中是否含任一精确匹配项。
func hasAnyExact(args []string, wants ...string) bool {
	for _, a := range args {
		for _, w := range wants {
			if a == w {
				return true
			}
		}
	}
	return false
}
