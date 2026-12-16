//go:build windows

package cygwinx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Detect 探测 Cygwin / MSYS2 安装位置。
func Detect() Info {
	// 1. 显式环境变量与常见根目录(兼容 MSYS2 的 usr/bin/bash.exe 布局)。
	roots := []string{
		os.Getenv("CYGWIN_ROOT"),
		os.Getenv("MSYS2_ROOT"),
		`C:\cygwin64`, `C:\cygwin`, `C:\msys64`, `C:\msys32`,
		`C:\tools\msys64`, `C:\tools\cygwin`,
		`D:\cygwin64`, `D:\cygwin`, `D:\msys64`,
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		if bash, ok := bashUnder(root); ok {
			return Info{Found: true, Root: root, Bash: bash, Version: cygwinVersion(bash)}
		}
	}

	// 2. 从 PATH 中的 bash.exe 反推(排除 Git for Windows 自带的 Git Bash)。
	if p, err := exec.LookPath("bash.exe"); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(p); rerr == nil {
			p = resolved
		}
		binDir := filepath.Dir(p)
		root := filepath.Dir(binDir)
		if isCygwinOrMsysBin(binDir) {
			return Info{Found: true, Root: root, Bash: p, Version: cygwinVersion(p)}
		}
	}
	return Info{Found: false}
}

// bashUnder 检查某根目录下的 Cygwin/MSYS2 bash.exe。
func bashUnder(root string) (string, bool) {
	for _, rel := range []string{
		filepath.Join("bin", "bash.exe"),
		filepath.Join("usr", "bin", "bash.exe"),
	} {
		p := filepath.Join(root, rel)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	return "", false
}

// isCygwinOrMsysBin 通过同目录 DLL 判断是否为 Cygwin/MSYS2, 避免误判 Git Bash。
func isCygwinOrMsysBin(binDir string) bool {
	for _, dll := range []string{"cygwin1.dll", "msys-2.0.dll", "msys-1.0.dll"} {
		if _, err := os.Stat(filepath.Join(binDir, dll)); err == nil {
			return true
		}
	}
	return false
}

func cygwinVersion(bash string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bash, "--version").Output()
	if err != nil {
		return ""
	}
	first := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if len(first) > 120 {
		first = first[:120]
	}
	return first
}
