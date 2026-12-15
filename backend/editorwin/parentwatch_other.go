//go:build !windows

package editorwin

import (
	"syscall"
	"time"
)

// waitProcessExit 轮询父进程是否仍存在; 不存在后返回。
func waitProcessExit(pid int) {
	if pid <= 0 {
		return
	}
	for {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}
