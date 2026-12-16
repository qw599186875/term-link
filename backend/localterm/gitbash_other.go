//go:build !windows

package localterm

// DetectGitBash 非 Windows 平台不提供 Git Bash。
func DetectGitBash() ShellInfo {
	return ShellInfo{Found: false}
}
