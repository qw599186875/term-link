//go:build windows

// Windows 平台: 自动探测系统 Edge/Chrome 并以独立用户数据目录拉起普通窗口,
// 通过 --proxy-server 把该窗口的全部流量指向本地 SOCKS5 代理。
package browserx

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// locateBrowser 按「常见安装路径 → App Paths 注册表 → PATH」顺序查找浏览器可执行文件。
// exe 为 msedge.exe 或 chrome.exe。
func locateBrowser(exe string) string {
	// 常见安装目录: 系统级 x86 / 系统级 x64 / 用户级
	sub := map[string]string{
		"msedge.exe": `Microsoft\Edge\Application`,
		"chrome.exe": `Google\Chrome\Application`,
}[exe]
	if sub != "" {
		bases := []string{
			os.Getenv("ProgramFiles(x86)"),
			os.Getenv("ProgramFiles"),
			os.Getenv("LOCALAPPDATA"),
		}
		for _, base := range bases {
			if strings.TrimSpace(base) == "" {
				continue
			}
			p := filepath.Join(base, sub, exe)
			if fileExists(p) {
				return p
			}
		}
	}
	// App Paths 注册表(兼容非默认安装路径)
	regPaths := []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\` + exe},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\App Paths\` + exe},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\` + exe},
	}
	for _, rp := range regPaths {
		k, err := registry.OpenKey(rp.root, rp.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		val, _, err := k.GetStringValue("")
		_ = k.Close()
		if err != nil {
			continue
		}
		p := strings.Trim(strings.TrimSpace(val), `"`)
		if fileExists(p) {
			return p
		}
	}
	// 最后尝试 PATH
	if p, err := exec.LookPath(exe); err == nil && fileExists(p) {
		return p
	}
	return ""
}

// fileExists 判断路径是否为存在的普通文件。
func fileExists(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// findBrowser 自动探测本机浏览器: 优先 Edge, 其次 Chrome。返回可执行路径与显示名。
func findBrowser() (string, string, error) {
	cands := []struct {
		name string
		exe  string
	}{
		{"Edge", "msedge.exe"},
		{"Chrome", "chrome.exe"},
	}
	for _, c := range cands {
		if p := locateBrowser(c.exe); p != "" {
			return p, c.name, nil
		}
	}
	return "", "", errors.New("未找到系统浏览器: 请先安装 Microsoft Edge 或 Google Chrome")
}

// startBrowser 以独立配置目录启动浏览器普通窗口, 全部流量经本地 SOCKS5 代理。
// profileDir 为会话持久化配置目录(保留内网系统登录态), port 为本地 SOCKS5 端口。
func startBrowser(bin, profileDir string, port int) (*exec.Cmd, error) {
	args := []string{
		"--user-data-dir=" + profileDir,
		fmt.Sprintf("--proxy-server=socks5://127.0.0.1:%d", port),
		// SOCKS5 代理不承载 UDP, 关闭 QUIC 避免浏览器反复尝试 UDP 回退。
		"--disable-quic",
		"--no-first-run",
		"--no-default-browser-check",
		"--new-window",
		"about:blank",
	}
	cmd := exec.Command(bin, args...)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("拉起 %s 失败: %w", filepath.Base(bin), err)
	}
	return cmd, nil
}
