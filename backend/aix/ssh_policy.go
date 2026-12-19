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
