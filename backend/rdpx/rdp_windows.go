//go:build windows

package rdpx

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Launch 写临时 .rdp 并通过 cmdkey 保存凭据, 拉起 mstsc 后清理。
// 密码为空时跳过 cmdkey(由 mstsc 自行弹凭据框), 不写 .rdp 密码。
func Launch(req Request) error {
	host := strings.TrimSpace(req.Host)
	if host == "" {
		return fmt.Errorf("RDP 主机为空")
	}
	port := req.Port
	if port <= 0 {
		port = 3389
	}
	// 1) 写入凭据(供 mstsc 免密登录); 密码为空时交给 mstsc 弹框
	if req.Password != "" {
		user := req.Username
		domain := strings.TrimSpace(req.Domain)
		if domain == "" {
			domain = strings.TrimSpace(req.Options.Domain)
		}
		if domain != "" && user != "" && !strings.Contains(user, "\\") && !strings.Contains(user, "@") {
			user = domain + "\\" + user
		}
		cmd := exec.Command("cmdkey",
			"/add:"+CredName(host),
			"/user:"+user,
			"/pass:"+req.Password)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("cmdkey 保存凭据失败(请确认系统已安装 cmdkey 且当前用户有权限): %v %s", err, trim(out))
		}
	}
	// 1.1) 网关单独凭据时同步写入网关目标凭据
	if req.Options.GatewayUsage != GatewayUsageNever &&
		strings.TrimSpace(req.Options.GatewayHostname) != "" &&
		req.Options.GatewayCredSource == GatewayCredentialCustom &&
		req.Options.GatewayPassword != "" {
		gw := strings.TrimSpace(req.Options.GatewayHostname)
		gwUser := strings.TrimSpace(req.Options.GatewayUsername)
		if gwUser == "" {
			gwUser = req.Username
		}
		cmd := exec.Command("cmdkey",
			"/add:"+CredName(gw),
			"/user:"+gwUser,
			"/pass:"+req.Options.GatewayPassword)
		if out, err := cmd.CombinedOutput(); err != nil {
			// 网关凭据失败不阻断连接, mstsc 会再次提示输入
			_ = out
		}
	}
	// 2) 生成临时 .rdp(不含密码)
	rdp := buildRdp(req, host, port)
	path := filepath.Join(os.TempDir(), fmt.Sprintf("termlink-%d.rdp", time.Now().UnixNano()))
	if err := os.WriteFile(path, []byte(rdp), 0o600); err != nil {
		return err
	}
	// 3) 拉起 mstsc(不等待窗口结束)
	launch := exec.Command("mstsc", path)
	if err := launch.Start(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("启动 mstsc 失败: %v", err)
	}
	// 4) 稍后清理临时文件(留给 mstsc 读取时间)
	go func() {
		time.Sleep(15 * time.Second)
		_ = os.Remove(path)
	}()
	return nil
}

// ClearCredential 清除该主机对应的 cmdkey 凭据(目标不存在时也视为成功)。
func ClearCredential(host string) error {
	out, err := exec.Command("cmdkey", "/delete:"+CredName(host)).CombinedOutput()
	if err != nil {
		// 凭据不存在也视为成功
		return nil
	}
	_ = out
	return nil
}

func trim(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		return s[:200]
	}
	return s
}
