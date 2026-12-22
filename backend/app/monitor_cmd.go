package app

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"regexp"
	"strconv"
	"strings"

	"termlink/backend/model"
	"termlink/backend/monitor"
)

// serviceNamePattern systemd 单元名白名单(允许 @ . _ : - 与转义用的反斜杠),
// 防止把远端返回的名称直接拼进 shell 造成注入。
var serviceNamePattern = regexp.MustCompile(`^[A-Za-z0-9@._:\\-]+$`)

// 防火墙参数白名单。
var (
	fwZonePattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	fwServicePattern = regexp.MustCompile(`^[A-Za-z0-9_.@:-]{1,64}$`)
	fwPortPattern    = regexp.MustCompile(`^([0-9]{1,5})(-[0-9]{1,5})?/(tcp|udp|sctp|dccp)$`)
	// fwRichPattern 富规则允许的字符集(字母数字 空格 . _ : ; = " ' , / * ( ) @ -)
	// 注: Go RE2 重复次数上限为 1000, 长度上限 1024 在动作处理中单独校验
	fwRichPattern = regexp.MustCompile(`^[A-Za-z0-9 ._:;="',/*()@-]{1,1000}$`)
)

func validateUnit(unit string) (string, error) {
	unit = strings.TrimSuffix(strings.TrimSpace(unit), ".service")
	if unit == "" || !serviceNamePattern.MatchString(unit) {
		return "", errors.New("非法的服务名: " + unit)
	}
	return unit, nil
}

// MonitorSample 按指标段对活跃 SSH 连接执行一次监控采样。
// sections 为空时仅采集基础性能段(base); force=true 忽略缓存强制重新采集。
// filter 为进程过滤词(仅 processes 段生效, 空串表示不过滤; 远端先过滤再截断)。
func (a *App) MonitorSample(sessionID string, connectionID string, sections []string, force bool, filter string) (*model.MonitorSnapshot, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	return monitor.New(a.ssh).SampleWithFilter(sessionID, connectionID, sections, force, filter)
}

// MonitorFirewallSample 按指定类型采集防火墙段(kind 为空自动探测, 优先 firewalld)。
// 供前端防火墙页的类型切换使用; 返回快照结构与 MonitorSample 一致, 前端按 firewall 段合并。
func (a *App) MonitorFirewallSample(connectionID, kind string) (*model.MonitorSnapshot, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	return monitor.New(a.ssh).SampleFirewall(connectionID, kind)
}

// MonitorServiceAction 对远端 systemd 服务执行运维动作(通常需 root)。
// 支持: start/stop/restart/reload(运行控制), enable/disable(开机自启开关), status(查看状态文本)。
// status 返回原始 systemctl status 输出, 供前端弹层等宽展示。
// 关键系统服务(ssh/systemd-journald 等)禁止停止/重启/重载/禁用, 后端强制校验。
func (a *App) MonitorServiceAction(connectionID, action, unit string) (string, error) {
	switch action {
	case "start", "stop", "restart", "reload", "enable", "disable":
	default:
		return "", errors.New("不支持的操作: " + action)
	}
	name, err := validateUnit(unit)
	if err != nil {
		return "", err
	}
	if reason := monitor.ProtectedServiceReason(name); reason != "" && isDangerousServiceAction(action) {
		slog.Warn("monitor: 拒绝关键系统服务操作", "conn", connectionID, "unit", name, "action", action, "reason", reason)
		return "", errors.New("禁止对关键系统服务「" + name + "」执行 " + action + ": " + reason)
	}
	if a.ssh == nil {
		return "", errNoService
	}
	out, err := a.ssh.ExecOutput(connectionID, "systemctl "+action+" "+name+".service")
	if err == nil {
		slog.Info("monitor: 服务操作", "conn", connectionID, "unit", name, "action", action)
	}
	return out, err
}

// isDangerousServiceAction 判断服务动作是否属于会中断关键系统服务的危险操作。
func isDangerousServiceAction(action string) bool {
	switch action {
	case "stop", "restart", "reload", "disable":
		return true
	}
	return false
}

// MonitorServiceStatus 查看远端 systemd 服务状态文本(独立动作, 便于前端复用)。
func (a *App) MonitorServiceStatus(connectionID, unit string) (string, error) {
	name, err := validateUnit(unit)
	if err != nil {
		return "", err
	}
	if a.ssh == nil {
		return "", errNoService
	}
	return a.ssh.ExecOutput(connectionID, "systemctl status "+name+".service --no-pager -l 2>&1")
}

/* ======================== 服务配置查看/编辑(REQ-13) ======================== */

// parseSystemctlCat 解析 `systemctl cat` 输出为配置文件列表。
// 每个文件以顶格 "# /path" 注释行开始, 其后为文件内容。
func parseSystemctlCat(out string) []model.ServiceConfigFile {
	files := []model.ServiceConfigFile{}
	var cur *model.ServiceConfigFile
	var buf []string
	flush := func() {
		if cur == nil {
			return
		}
		cur.Content = strings.TrimRight(strings.Join(buf, "\n"), "\n") + "\n"
		cur.DropIn = strings.Contains(cur.Path, ".d/")
		files = append(files, *cur)
		cur = nil
		buf = nil
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "# /") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "#"))
			if strings.HasPrefix(p, "/") && !strings.ContainsAny(p, " \t") {
				flush()
				cur = &model.ServiceConfigFile{Path: p}
				continue
			}
		}
		if cur != nil {
			buf = append(buf, strings.TrimRight(line, "\r"))
		}
	}
	flush()
	return files
}

// parseUIDOutput 从 `id -u` 输出解析当前登录用户 UID: 只认最后一个纯数字行。
// 远端 shell 启动脚本(如 nvm 自动切换)可能先打印多行噪声并被 CombinedOutput 合并到输出前面,
// 旧实现用整串 TrimSpace 比较 "0", 会把 root 账号误判成非 root(进而提示权限不足)。
func parseUIDOutput(out string) (int, bool) {
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		s := strings.TrimSpace(lines[i])
		if s == "" {
			continue
		}
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			return n, true
		}
	}
	return 0, false
}

// serviceWritable 判断当前连接是否具备写 unit 文件的权限(root 或已开启 sudo 监控提权)。
func (a *App) serviceWritable(connectionID string) (bool, string) {
	if a.ssh == nil {
		return false, errNoService.Error()
	}
	uidOut, _ := a.ssh.ExecOutput(connectionID, "id -u 2>/dev/null")
	if uid, ok := parseUIDOutput(uidOut); ok && uid == 0 {
		return true, ""
	}
	mode, monElev := a.ssh.ElevationState(connectionID)
	if mode == "sudo" && monElev {
		return true, ""
	}
	return false, "权限不足: 当前账号非 root 且未开启 sudo 提权(需在会话中启用自动提权并勾选「监控」)"
}

// MonitorCanWrite 查询当前连接是否具备写权限(root 或已开启 sudo 监控提权)。
// 供防火墙/服务配置等写操作按钮禁用与提示使用; 无权限时返回错误说明原因。
func (a *App) MonitorCanWrite(connectionID string) (bool, error) {
	if a.ssh == nil {
		return false, errNoService
	}
	ok, why := a.serviceWritable(connectionID)
	if !ok {
		return false, errors.New(why)
	}
	return true, nil
}

// MonitorServiceConfig 查看服务配置(主 unit 文件 + drop-in 片段)与可写权限。
func (a *App) MonitorServiceConfig(connectionID, unit string) (*model.ServiceConfig, error) {
	name, err := validateUnit(unit)
	if err != nil {
		return nil, err
	}
	if a.ssh == nil {
		return nil, errNoService
	}
	out, _ := a.ssh.ExecOutput(connectionID, "systemctl cat "+name+".service --no-pager 2>&1")
	cfg := &model.ServiceConfig{Unit: name, Files: parseSystemctlCat(out)}
	if len(cfg.Files) == 0 {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = "未获取到该服务的配置文件(可能为运行时/模板实例生成, 无静态 unit 文件)"
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		cfg.Message = msg
		return cfg, nil
	}
	ok, why := a.serviceWritable(connectionID)
	cfg.Writable = ok
	if !ok {
		cfg.Message = why
	}
	return cfg, nil
}

// monitorServiceSaveConfig 保存服务配置到远端路径(后端内部使用, 已做权限与路径校验)。
// 流程: 备份原文件(保留最近 3 份) → base64 写入 → systemd-analyze verify(存在时, 失败回滚) →
// systemctl daemon-reload → 可选 restart。
func monitorServiceSaveConfig(a *App, connectionID, name, target, content string, restart bool) (string, error) {
	// 目标路径仅允许 systemd 单元常见目录, 防止被构造成任意路径写入
	allowed := strings.HasPrefix(target, "/etc/systemd/system/") || strings.HasPrefix(target, "/usr/lib/systemd/system/") ||
		strings.HasPrefix(target, "/lib/systemd/system/") || strings.HasPrefix(target, "/run/systemd/system/")
	if !allowed || !reAbsPath.MatchString(target) || strings.Contains(target, "..") {
		return "", errors.New("非法的配置文件路径: " + target)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(content))
	targetQ := shellQuote(target)
	unitQ := shellQuote(name + ".service")
	var sb strings.Builder
	sb.WriteString("set -u\n")
	sb.WriteString("target=" + targetQ + "\n")
	sb.WriteString("mkdir -p \"$(dirname \"$target\")\" || exit 1\n")
	sb.WriteString("bak=\"\"\n")
	sb.WriteString("if [ -f \"$target\" ]; then bak=\"$target.bak.$(date +%Y%m%d%H%M%S)\"; cp -p \"$target\" \"$bak\" || exit 1; ls -1t \"$target\".bak.* 2>/dev/null | tail -n +4 | xargs -r rm -f; fi\n")
	sb.WriteString("printf '%s' '" + b64 + "' | base64 -d > \"$target\" || { echo '写入配置文件失败'; exit 1; }\n")
	// 校验: 有 systemd-analyze 时执行, 失败则回滚
	sb.WriteString("if command -v systemd-analyze >/dev/null 2>&1; then\n")
	sb.WriteString("  vout=$(systemd-analyze verify \"$target\" 2>&1); vrc=$?\n")
	sb.WriteString("  if [ $vrc -ne 0 ]; then\n")
	sb.WriteString("    echo \"systemd-analyze verify 校验失败: $vout\"\n")
	sb.WriteString("    if [ -n \"$bak\" ]; then cp -p \"$bak\" \"$target\" && echo \"已回滚到备份: $bak\"; else rm -f \"$target\" && echo \"已删除无效文件\"; fi\n")
	sb.WriteString("    exit 3\n")
	sb.WriteString("  fi\n")
	sb.WriteString("  [ -n \"$vout\" ] && echo \"verify: $vout\"\n")
	sb.WriteString("fi\n")
	sb.WriteString("systemctl daemon-reload 2>&1 || { echo 'daemon-reload 失败'; exit 4; }\n")
	if restart {
		sb.WriteString("systemctl restart " + unitQ + " 2>&1 || { echo '服务重启失败'; exit 5; }\n")
	}
	sb.WriteString("echo \"__TL_OK__${bak}\"\n")
	out, err := a.ssh.ExecOutputChecked(connectionID, sb.String())
	out = strings.TrimSpace(out)
	if err != nil || !strings.Contains(out, "__TL_OK__") {
		if out == "" {
			out = err.Error()
		}
		if len(out) > 2000 {
			out = out[:2000]
		}
		return out, errors.New("保存失败: " + out)
	}
	res := strings.Replace(out, "__TL_OK__", "", 1)
	res = strings.TrimSpace(res)
	if res == "" {
		res = "保存成功, 已执行 daemon-reload" + map[bool]string{true: " 并重启服务", false: ""}[restart]
	}
	return res, nil
}

// MonitorServiceSaveConfig 保存服务配置(前端已做二次确认)。
// mode: main(编辑主 unit 文件) / dropin(新建或编辑 /etc/systemd/system/<unit>.service.d/override.conf)。
// restart=true 时保存成功后重启服务。
func (a *App) MonitorServiceSaveConfig(connectionID, unit, mode, content string, restart bool) (string, error) {
	name, err := validateUnit(unit)
	if err != nil {
		return "", err
	}
	if reason := monitor.ProtectedServiceReason(name); reason != "" {
		slog.Warn("monitor: 拒绝修改关键系统服务配置", "conn", connectionID, "unit", name, "reason", reason)
		return "", errors.New("禁止修改关键系统服务「" + name + "」的配置: " + reason)
	}
	if a.ssh == nil {
		return "", errNoService
	}
	if len(content) > 256*1024 {
		return "", errors.New("配置文件过大(超过 256KB 限制)")
	}
	if strings.ContainsRune(content, 0) {
		return "", errors.New("配置内容包含二进制字符, 无法保存")
	}
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if strings.TrimSpace(content) == "" {
		return "", errors.New("配置内容不能为空")
	}
	ok, why := a.serviceWritable(connectionID)
	if !ok {
		return "", errors.New(why)
	}
	target := ""
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "main", "":
		frag, _ := a.ssh.ExecOutput(connectionID, "systemctl show -p FragmentPath --value "+shellQuote(name+".service")+" 2>/dev/null")
		target = strings.TrimSpace(frag)
		if target == "" || target == "FragmentPath=" {
			return "", errors.New("未找到该服务的主 unit 文件(可能为运行时/模板实例生成), 可改用 drop-in 覆盖片段")
		}
	case "dropin":
		target = "/etc/systemd/system/" + name + ".service.d/override.conf"
	default:
		return "", errors.New("不支持的编辑模式: " + mode)
	}
	return monitorServiceSaveConfig(a, connectionID, name, target, content, restart)
}

// MonitorServiceRestoreConfig 恢复服务配置的上一份备份并 daemon-reload(前端已做二次确认)。
func (a *App) MonitorServiceRestoreConfig(connectionID, unit, path string) (string, error) {
	name, err := validateUnit(unit)
	if err != nil {
		return "", err
	}
	if reason := monitor.ProtectedServiceReason(name); reason != "" {
		slog.Warn("monitor: 拒绝恢复关键系统服务配置", "conn", connectionID, "unit", name, "reason", reason)
		return "", errors.New("禁止修改关键系统服务「" + name + "」的配置: " + reason)
	}
	if a.ssh == nil {
		return "", errNoService
	}
	ok, why := a.serviceWritable(connectionID)
	if !ok {
		return "", errors.New(why)
	}
	allowed := strings.HasPrefix(path, "/etc/systemd/system/") || strings.HasPrefix(path, "/usr/lib/systemd/system/") ||
		strings.HasPrefix(path, "/lib/systemd/system/") || strings.HasPrefix(path, "/run/systemd/system/")
	if !allowed || !reAbsPath.MatchString(path) || strings.Contains(path, "..") {
		return "", errors.New("非法的配置文件路径: " + path)
	}
	pq := shellQuote(path)
	script := "set -u\n" +
		"bak=$(ls -1t " + pq + ".bak.* 2>/dev/null | head -n1)\n" +
		"if [ -z \"$bak\" ]; then echo '未找到可恢复的备份文件'; exit 1; fi\n" +
		"cp -p \"$bak\" " + pq + " || { echo '恢复备份失败'; exit 2; }\n" +
		"systemctl daemon-reload 2>&1 || { echo 'daemon-reload 失败'; exit 3; }\n" +
		"echo \"__TL_OK__已恢复备份: $bak (服务: " + name + ")\"\n"
	out, err := a.ssh.ExecOutputChecked(connectionID, script)
	out = strings.TrimSpace(out)
	if err != nil || !strings.Contains(out, "__TL_OK__") {
		if out == "" && err != nil {
			out = err.Error()
		}
		return out, errors.New(out)
	}
	return strings.TrimSpace(strings.Replace(out, "__TL_OK__", "", 1)), nil
}

/* ======================== firewalld zone 规则管理(REQ-10) ======================== */

// MonitorFirewallRule 按 zone 管理 firewalld 规则。
// action: add-service / remove-service / add-port / remove-port / add-rich / remove-rich /
// set-default-zone / reload / panic-on / panic-off。
// zone 对除 reload/panic 外的动作必填; permanent=true 时带 --permanent(需随后显式 reload 生效)。
// 所有写操作均需 confirm=true(前端已二次确认)。
func (a *App) MonitorFirewallRule(connectionID, action, zone, value string, permanent, confirm bool) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	action = strings.ToLower(strings.TrimSpace(action))
	zone = strings.TrimSpace(zone)
	value = strings.TrimSpace(value)
	if !confirm {
		return "", errors.New("该防火墙操作需要二次确认")
	}
	var args []string
	switch action {
	case "reload":
		args = []string{"--reload"}
	case "panic-on":
		args = []string{"--panic-on"}
	case "panic-off":
		args = []string{"--panic-off"}
	case "set-default-zone":
		if !fwZonePattern.MatchString(zone) {
			return "", errors.New("非法的 zone 名称")
		}
		args = []string{"--permanent", "--set-default-zone=" + zone}
	case "add-service", "remove-service":
		if !fwZonePattern.MatchString(zone) {
			return "", errors.New("非法的 zone 名称")
		}
		if !fwServicePattern.MatchString(value) {
			return "", errors.New("非法的服务名称: " + value)
		}
		flag := "--add-service="
		if action == "remove-service" {
			flag = "--remove-service="
		}
		args = append(zoneArgs(zone, permanent), flag+value)
	case "add-port", "remove-port":
		if !fwZonePattern.MatchString(zone) {
			return "", errors.New("非法的 zone 名称")
		}
		m := fwPortPattern.FindStringSubmatch(value)
		if m == nil {
			return "", errors.New("端口格式不正确(示例 8080/tcp 或 8000-8010/tcp)")
		}
		check := func(s string) error {
			n, _ := strconv.Atoi(s)
			if n < 1 || n > 65535 {
				return errors.New("端口需在 1-65535 之间")
			}
			return nil
		}
		if err := check(m[1]); err != nil {
			return "", err
		}
		if m[2] != "" {
			if err := check(m[2][1:]); err != nil {
				return "", err
			}
		}
		flag := "--add-port="
		if action == "remove-port" {
			flag = "--remove-port="
		}
		args = append(zoneArgs(zone, permanent), flag+value)
	case "add-rich", "remove-rich":
		if !fwZonePattern.MatchString(zone) {
			return "", errors.New("非法的 zone 名称")
		}
		if value == "" || len(value) > 1024 || !fwRichPattern.MatchString(value) || !strings.HasPrefix(strings.TrimSpace(value), "rule ") {
			return "", errors.New("富规则格式不正确(需以 rule 开头, 不超过 1024 字符, 且不含不安全字符)")
		}
		flag := "--add-rich-rule="
		if action == "remove-rich" {
			flag = "--remove-rich-rule="
		}
		args = append(zoneArgs(zone, permanent), flag+value)
	default:
		return "", errors.New("不支持的防火墙操作: " + action)
	}
	// 逐参数 shell 转义(--xxx=... 形式整体按单引号保护)
	quoted := make([]string, 0, len(args))
	for _, s := range args {
		quoted = append(quoted, shellQuote(s))
	}
	cmd := "firewall-cmd " + strings.Join(quoted, " ") + " 2>&1"
	out, err := a.ssh.ExecOutputChecked(connectionID, cmd)
	out = strings.TrimSpace(out)
	if err != nil {
		if out == "" {
			out = err.Error()
		}
		return out, wrapPermissionErr(err, out)
	}
	if permanent && action != "set-default-zone" {
		out += "\n(已写入永久配置, 需执行「重载配置」(firewall-cmd --reload) 后生效)"
	} else if action == "set-default-zone" {
		out += "\n(默认 zone 已写入永久配置)"
	}
	return out, nil
}

// zoneArgs 组装 zone 与 --permanent 参数(firewalld 要求 --zone 与 --permanent 位于动作之前)。
func zoneArgs(zone string, permanent bool) []string {
	args := []string{"--zone=" + zone}
	if permanent {
		args = append(args, "--permanent")
	}
	return args
}
