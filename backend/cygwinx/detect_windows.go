//go:build windows

package cygwinx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Detect 探测 Cygwin / MSYS2 安装位置。
func Detect() Info {
	// 依次探测常见根
	candidates := []string{
		os.Getenv("CYGWIN_ROOT"),
		`C:\cygwin64`, `C:\cygwin`, `C:\msys64`, `D:\cygwin64`, `D:\cygwin`,
	}
	for _, root := range candidates {
		if root == "" {
			continue
		}
		bash := filepath.Join(root, "bin", "bash.exe")
		if st, err := os.Stat(bash); err == nil && !st.IsDir() {
			return Info{Found: true, Root: root, Bash: bash, Version: cygwinVersion(bash)}
		}
	}
	return Info{Found: false}
}

func cygwinVersion(bash string) string {
	out, err := exec.Command(bash, "--version").Output()
	if err != nil {
		return ""
	}
	first := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if len(first) > 120 {
		first = first[:120]
	}
	return first
}
