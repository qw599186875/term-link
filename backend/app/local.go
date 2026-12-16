package app

import "termlink/backend/localterm"

// LocalTermSpawn 启动本地终端(cmd/powershell/wsl/gitbash/路径)。
func (a *App) LocalTermSpawn(terminalID string, opt localterm.SpawnOption) error {
	return a.local.Spawn(terminalID, opt)
}

// GitBashDetect 探测本机 Git for Windows 的 Git Bash 安装。
func (a *App) GitBashDetect() localterm.ShellInfo {
	return localterm.DetectGitBash()
}

func (a *App) LocalTermWrite(terminalID string, data []byte) error {
	return a.local.Write(terminalID, data)
}

func (a *App) LocalTermResize(terminalID string, cols, rows int) error {
	return a.local.Resize(terminalID, cols, rows)
}

func (a *App) LocalTermClose(terminalID string) error {
	a.local.Close(terminalID)
	return nil
}

// LocalWslList 枚举 WSL 发行版。
func (a *App) LocalWslList() ([]string, error) {
	return localterm.ListWsl()
}
