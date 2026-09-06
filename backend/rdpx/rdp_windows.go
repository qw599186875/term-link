//go:build windows

package rdpx

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Launch 写临时 .rdp 并通过 cmdkey 保存凭据, 拉起 mstsc 后清理。
func Launch(req Request) error {
	host := req.Host
	if host == "" {
		return fmt.Errorf("RDP 主机为空")
	}
	port := req.Port
	if port <= 0 {
		port = 3389
	}
	// 1) 写入凭据(供 mstsc 免输密码)
	cmd := exec.Command("cmdkey",
		"/generic:"+CredName(host),
		"/user:"+req.Username,
		"/pass:"+req.Password)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("cmdkey 保存凭据失败: %v %s", err, trim(out))
	}
	// 2) 生成临时 .rdp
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

// ClearCredential 清除该主机对应的 cmdkey 凭据。
func ClearCredential(host string) error {
	out, err := exec.Command("cmdkey", "/delete:"+CredName(host)).CombinedOutput()
	if err != nil {
		// 凭据不存在也视为成功
		return nil
	}
	_ = out
	return nil
}

func buildRdp(req Request, host string, port int) string {
	mode := "1" // 窗口
	if req.Fullscreen {
		mode = "2"
	}
	return fmt.Sprintf(`full address:s:%s:%d
username:s:%s
screen mode id:i:%s
session bpp:i:32
disable wallpaper:i:1
disable full window drag:i:1
disable menu anims:i:1
disable themes:i:0
prompt for credentials:i:0
authentication level:i:0
alternate shell:s:
shell working directory:s:
`, host, port, req.Username, mode)
}

func trim(b []byte) string {
	s := string(b)
	if len(s) > 200 {
		return s[:200]
	}
	return s
}
