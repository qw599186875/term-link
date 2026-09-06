//go:build !windows

package cygwinx

import (
	"os"
)

// Detect 非 Windows: 探测系统自带的 cygwin/msys(通常不存在, 走系统 shell)。
func Detect() Info {
	if st, err := os.Stat("/usr/bin/bash"); err == nil && !st.IsDir() {
		return Info{Found: true, Root: "/usr", Bash: "/usr/bin/bash"}
	}
	return Info{Found: false}
}
