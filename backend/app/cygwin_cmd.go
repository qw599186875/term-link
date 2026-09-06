package app

import (
	"termlink/backend/cygwinx"
)

// CygwinDetect 探测本机 Cygwin/MSYS 安装。
func (a *App) CygwinDetect() cygwinx.Info {
	return cygwinx.Detect()
}
