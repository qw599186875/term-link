package monitor

import (
	"fmt"
	"strconv"
	"strings"

	"termlink/backend/model"
)

// 系统关键进程/服务的保护名单: 后端强制校验, 前端仅做置灰提示。
// 口径为「明确可识别的系统关键项」, 无法识别的普通进程不拦截, 由前端二次确认兜底。

// protectedProcessNames 进程名(小写)到保护原因的映射。
// Linux comm 最长 15 字符, 名单需覆盖可能被截断后的名字(如 systemd-* 另行按前缀判断)。
var protectedProcessNames = map[string]string{
	"systemd":        "init 系统进程",
	"init":           "init 系统进程",
	"sshd":           "SSH 远程登录服务进程",
	"dbus-daemon":    "系统消息总线",
	"dbus-broker":    "系统消息总线",
	"networkmanager": "网络管理守护进程",
	"kthreadd":       "内核线程",
}

// ProtectedProcessReason 返回进程受保护原因; 空串表示不在保护名单内。
func ProtectedProcessReason(pid, ppid uint32, name string) string {
	switch {
	case pid == 1:
		return "系统 1 号进程(init/systemd)"
	case pid == 2:
		return "内核线程(kthreadd)"
	case ppid == 0:
		return "内核线程"
	case ppid == 2:
		return "内核线程(kthreadd 子进程)"
	}
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return ""
	}
	// 方括号包裹的内核线程名(部分 ps 实现展示为 [kworker/0:1])
	if strings.HasPrefix(n, "[") && strings.HasSuffix(n, "]") {
		return "内核线程"
	}
	if r, ok := protectedProcessNames[n]; ok {
		return r
	}
	if strings.HasPrefix(n, "systemd-") {
		return "systemd 关键系统服务"
	}
	return ""
}

// protectedServiceNames 关键系统服务名(小写、去掉 .service 与 @ 实例后缀)。
var protectedServiceNames = map[string]string{
	"ssh":              "SSH 远程登录服务",
	"sshd":             "SSH 远程登录服务",
	"systemd-journald": "系统日志服务",
	"systemd-logind":   "登录会话管理服务",
	"systemd-udevd":    "设备管理服务",
	"systemd-networkd": "网络管理服务",
	"systemd-resolved": "DNS 解析服务",
	"networkmanager":   "网络管理服务",
	"dbus":             "系统消息总线",
	"dbus-broker":      "系统消息总线",
}

// ProtectedServiceReason 返回服务受保护原因; 空串表示不在保护名单内。
func ProtectedServiceReason(unit string) string {
	name := strings.ToLower(strings.TrimSpace(unit))
	name = strings.TrimSuffix(name, ".service")
	if i := strings.IndexByte(name, '@'); i > 0 {
		name = name[:i]
	}
	return protectedServiceNames[name]
}

// InspectProcess 查询单个远端进程的基本信息与保护标记, 用于结束进程前二次校验
// (防止前端绕过或进程列表过期导致误杀)。found=false 表示进程不存在。
func InspectProcess(exec Executor, connID string, pid uint32) (model.ProcessInfo, bool, error) {
	if exec == nil {
		return model.ProcessInfo{}, false, fmt.Errorf("监控执行器未初始化")
	}
	cmd := fmt.Sprintf("ps -o pid=,ppid=,user=,comm= -p %d 2>/dev/null", pid)
	out, err := exec.ExecOutput(connID, cmd)
	if err != nil {
		return model.ProcessInfo{}, false, err
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 4 {
			continue
		}
		p, perr := strconv.ParseUint(f[0], 10, 32)
		if perr != nil || uint32(p) != pid {
			continue
		}
		pp, _ := strconv.ParseUint(f[1], 10, 32)
		name := strings.Join(f[3:], " ")
		info := model.ProcessInfo{PID: uint32(p), PPID: uint32(pp), User: f[2], Name: name, Command: name}
		if reason := ProtectedProcessReason(info.PID, info.PPID, info.Name); reason != "" {
			info.Protected = true
			info.ProtectReason = reason
		}
		return info, true, nil
	}
	return model.ProcessInfo{}, false, nil
}
