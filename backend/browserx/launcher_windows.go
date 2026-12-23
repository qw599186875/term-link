//go:build windows

// Windows 平台: 按全局设置探测 Edge/Chrome/360/自定义浏览器, 并以普通窗口拉起:
// 通过 --proxy-server 把该窗口的全部流量指向本地 SOCKS5 代理;
// 会话独立 profile 模式额外传 --user-data-dir, 日常 profile 模式不传并使用系统默认 profile。
package browserx

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"termlink/backend/model"
)

// browserInstallDirs 各浏览器 exe 相对常见安装根目录的子目录列表。
var browserInstallDirs = map[string][]string{
	// Microsoft Edge
	"msedge.exe": {`Microsoft\Edge\Application`},
	// Google Chrome
	"chrome.exe": {`Google\Chrome\Application`},
	// 360 极速浏览器 / 360 极速浏览器 X / 360 安全浏览器
	"360chrome.exe":  {`360Chrome\Chrome\Application`, `360\360Chrome\Chrome\Application`},
	"360ChromeX.exe": {`360ChromeX\Chrome\Application`, `360\360ChromeX\Chrome\Application`},
	"360se.exe":      {`360se6\Application`, `360\360se6\Application`},
}

// locateBrowser 按「常见安装路径 → App Paths 注册表 → PATH」顺序查找浏览器可执行文件。
func locateBrowser(exe string) string {
	dirs := browserInstallDirs[exe]
	if len(dirs) > 0 {
		bases := []string{
			os.Getenv("ProgramFiles(x86)"),
			os.Getenv("ProgramFiles"),
			os.Getenv("LOCALAPPDATA"),
			os.Getenv("APPDATA"),
		}
		for _, sub := range dirs {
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

// findBrowser 按浏览器选择探测可执行文件, 返回可执行路径与显示名。
// Agent 为空时自动探测 Edge → Chrome; custom 使用自定义路径。
func findBrowser(choice Choice) (string, string, error) {
	agent := strings.ToLower(strings.TrimSpace(choice.Agent))
	switch agent {
	case model.BrowserAgentEdge:
		if p := locateBrowser("msedge.exe"); p != "" {
			return p, "Edge", nil
		}
		return "", "", errors.New("未找到 Microsoft Edge: 请在全局设置中确认已安装，或改用 Chrome/360/自定义路径")
	case model.BrowserAgentChrome:
		if p := locateBrowser("chrome.exe"); p != "" {
			return p, "Chrome", nil
		}
		return "", "", errors.New("未找到 Google Chrome: 请在全局设置中确认已安装，或改用 Edge/360/自定义路径")
	case model.BrowserAgent360:
		// 依次探测 360 极速浏览器 → 360 极速浏览器 X → 360 安全浏览器。
		cands := []struct {
			name string
			exe  string
		}{
			{"360极速浏览器", "360chrome.exe"},
			{"360极速浏览器X", "360ChromeX.exe"},
			{"360安全浏览器", "360se.exe"},
		}
		for _, c := range cands {
			if p := locateBrowser(c.exe); p != "" {
				return p, c.name, nil
			}
		}
		return "", "", errors.New("未找到 360 浏览器: 请在全局设置中确认已安装 360 极速/安全浏览器，或改用自定义浏览器路径")
	case model.BrowserAgentCustom:
		p := strings.Trim(strings.TrimSpace(choice.CustomPath), `"`)
		if p == "" {
			return "", "", errors.New("已选择自定义浏览器但未填写可执行文件路径，请在全局设置中配置")
		}
		if !fileExists(p) {
			return "", "", fmt.Errorf("自定义浏览器路径不存在: %s", p)
		}
		return p, "自定义(" + filepath.Base(p) + ")", nil
	default:
		// 空值(旧配置): 自动探测 Edge → Chrome。
		for _, c := range []struct {
			name string
			exe  string
		}{
			{"Edge", "msedge.exe"},
			{"Chrome", "chrome.exe"},
		} {
			if p := locateBrowser(c.exe); p != "" {
				return p, c.name, nil
			}
		}
		return "", "", errors.New("未找到系统浏览器: 请先安装 Microsoft Edge 或 Google Chrome，或在全局设置中指定浏览器")
	}
}

// DetectBrowser 按全局设置中的浏览器选择探测可执行文件路径(全局设置页展示与重新探测)。
func DetectBrowser(agent, customPath string) model.BrowserDetectResult {
	bin, name, err := findBrowser(Choice{Agent: agent, CustomPath: customPath})
	if err != nil {
		return model.BrowserDetectResult{Message: err.Error()}
	}
	return model.BrowserDetectResult{Found: true, Browser: name, Path: bin}
}

// isProcessRunning 判断指定可执行文件名(不含路径)的进程是否正在运行。
// 用于日常 profile 模式启动前拦截: 浏览器已有实例时新窗口会复用现有进程, 代理参数不生效。
func isProcessRunning(exeName string) bool {
	exeName = strings.TrimSpace(exeName)
	if exeName == "" {
		return false
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		if strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), exeName) {
			return true
		}
	}
	return false
}

// browserArgs 构造浏览器启动参数: globalProfile=true 不传 --user-data-dir(使用系统日常 profile)。
func browserArgs(profileDir string, port int, globalProfile bool) []string {
	args := []string{
		fmt.Sprintf("--proxy-server=socks5://127.0.0.1:%d", port),
		// SOCKS5 代理不承载 UDP, 关闭 QUIC 避免浏览器反复尝试 UDP 回退。
		"--disable-quic",
		"--no-first-run",
		"--no-default-browser-check",
		"--new-window",
		"about:blank",
	}
	if !globalProfile {
		args = append([]string{"--user-data-dir=" + profileDir}, args...)
	}
	return args
}

// startBrowser 启动浏览器普通窗口, 全部流量经本地 SOCKS5 代理。
// globalProfile=false 时以 profileDir 作为独立配置目录(保留会话持久化登录态);
// globalProfile=true 时不传 --user-data-dir, 使用系统日常浏览器 profile。
func startBrowser(bin, profileDir string, port int, globalProfile bool) (*exec.Cmd, error) {
	cmd := exec.Command(bin, browserArgs(profileDir, port, globalProfile)...)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("拉起 %s 失败: %w", filepath.Base(bin), err)
	}
	return cmd, nil
}
