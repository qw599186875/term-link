package app

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func runLocalCmd(bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// NetPing 对主机执行 ping(系统自带命令)。
func (a *App) NetPing(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errNoHost
	}
	if runtime.GOOS == "windows" {
		return runLocalCmd("ping", "-n", "4", host)
	}
	return runLocalCmd("ping", "-c", "4", host)
}

// NetTraceroute 追踪到主机的路由。
func (a *App) NetTraceroute(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errNoHost
	}
	if runtime.GOOS == "windows" {
		return runLocalCmd("tracert", "-d", host)
	}
	return runLocalCmd("traceroute", "-n", host)
}

// NetNslookup 查询域名解析。
func (a *App) NetNslookup(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errNoHost
	}
	return runLocalCmd("nslookup", host)
}

var errNoHost = errors.New("请输入目标主机或地址")
