//go:build windows

package localterm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DetectGitBash 探测本机 Git for Windows 自带的 Git Bash。
func DetectGitBash() ShellInfo {
	for _, bash := range gitBashCandidates() {
		if isRegularFile(bash) {
			return ShellInfo{Found: true, Path: bash, Version: gitBashVersion(bash)}
		}
	}
	return ShellInfo{Found: false}
}

func isRegularFile(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// gitBashCandidates 按优先级收集可能的 bash.exe 路径。
func gitBashCandidates() []string {
	seen := make(map[string]bool)
	add := func(list *[]string, p string) {
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		key := strings.ToLower(p)
		if seen[key] {
			return
		}
		seen[key] = true
		*list = append(*list, p)
	}
	var out []string

	// 1. 显式环境变量 GIT_BASH: 可以是 bash.exe 文件, 也可以是 Git 根目录。
	if env := strings.TrimSpace(os.Getenv("GIT_BASH")); env != "" {
		if isRegularFile(env) {
			add(&out, env)
		} else {
			for _, p := range bashFromRoot(env) {
				add(&out, p)
			}
		}
	}

	// 2. 通过 PATH 中的 git.exe 反推 Git 根目录。
	if gitExe, err := exec.LookPath("git.exe"); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(gitExe); rerr == nil {
			gitExe = resolved
		}
		if root := gitRootFromExe(gitExe); root != "" {
			for _, p := range bashFromRoot(root) {
				add(&out, p)
			}
		}
	}

	// 3. 通过 git --exec-path 反推 Git 根目录(兼容自定义安装位置)。
	if outPath, err := exec.Command("git.exe", "--exec-path").Output(); err == nil {
		execPath := strings.TrimSpace(string(outPath))
		if execPath != "" {
			execPath = filepath.FromSlash(execPath)
			if root := gitRootFromDir(filepath.Dir(execPath)); root != "" {
				for _, p := range bashFromRoot(root) {
					add(&out, p)
				}
			}
		}
	}

	// 4. 常见安装位置。
	var roots []string
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		roots = append(roots, filepath.Join(pf, "Git"))
	}
	if pf86 := os.Getenv("ProgramFiles(x86)"); pf86 != "" {
		roots = append(roots, filepath.Join(pf86, "Git"))
	}
	if lad := os.Getenv("LOCALAPPDATA"); lad != "" {
		roots = append(roots, filepath.Join(lad, "Programs", "Git"))
	}
	roots = append(roots, `C:\Program Files\Git`, `C:\Program Files (x86)\Git`, `C:\Git`, `D:\Git`)
	for _, root := range roots {
		for _, p := range bashFromRoot(root) {
			add(&out, p)
		}
	}
	return out
}

func bashFromRoot(root string) []string {
	return []string{
		filepath.Join(root, "bin", "bash.exe"),
		filepath.Join(root, "usr", "bin", "bash.exe"),
	}
}

// gitRootFromExe 从 git.exe 路径向上查找 Git 根目录(含 bin/git.exe 或 cmd/git.exe)。
func gitRootFromExe(exe string) string {
	return gitRootFromDir(filepath.Dir(exe))
}

func gitRootFromDir(dir string) string {
	for i := 0; i < 5; i++ {
		if isRegularFile(filepath.Join(dir, "bin", "git.exe")) || isRegularFile(filepath.Join(dir, "cmd", "git.exe")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir || parent == "" {
			break
		}
		dir = parent
	}
	return ""
}

func gitBashVersion(bash string) string {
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
