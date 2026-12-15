package sshx

import (
	"errors"
	"strings"

	"github.com/pkg/sftp"
)

// sftpFriendlyError 将底层 SFTP / 文件系统错误转换为面向用户的中文失败原因。
// 无法归类的错误原样返回, 避免丢失服务端返回的关键信息。
func sftpFriendlyError(err error) error {
	if err == nil {
		return nil
	}
	var se *sftp.StatusError
	if errors.As(err, &se) {
		switch se.FxCode() {
		case sftp.ErrSSHFxNoSuchFile:
			return errors.New("目标不存在或已被删除")
		case sftp.ErrSSHFxPermissionDenied:
			return errors.New("权限不足, 当前账号无权执行此操作")
		case sftp.ErrSSHFxConnectionLost, sftp.ErrSSHFxNoConnection, sftp.ErrSSHFxEOF:
			return errors.New("SSH 连接已断开, 请重连后重试")
		case sftp.ErrSSHFxOpUnsupported:
			return errors.New("远端服务器不支持该 SFTP 操作")
		case sftp.ErrSSHFxFailure:
			return errors.New("远端服务器拒绝执行该操作(可能原因: 目标同名已存在、目录非空或权限不足)")
		}
	}
	raw := err.Error()
	switch {
	case hasAnyFold(raw, "permission denied", "access is denied", "operation not permitted"):
		return errors.New("权限不足, 当前账号无权执行此操作")
	case hasAnyFold(raw, "no such file or directory", "no such file", "the system cannot find the file", "the system cannot find the path"):
		return errors.New("目标不存在或已被删除")
	case hasAnyFold(raw, "file exists", "already exists"):
		return errors.New("目标已存在同名文件或目录")
	case hasAnyFold(raw, "directory not empty"):
		return errors.New("目录非空, 无法删除或覆盖")
	case hasAnyFold(raw, "read-only file system"):
		return errors.New("远端文件系统为只读, 无法写入")
	case hasAnyFold(raw, "no space left on device", "disk full", "not enough space"):
		return errors.New("磁盘空间不足")
	case hasAnyFold(raw, "connection lost", "broken pipe", "connection reset", "use of closed network connection", "channel closed", "transport is closing"):
		return errors.New("SSH 连接已断开, 请重连后重试")
	}
	return err
}

// remoteCommandReason 将远端 shell 命令(chmod/chown/rm/tar 等)的 stderr 转为中文原因,
// 并保留原始输出便于排查。
func remoteCommandReason(err error) string {
	if err == nil {
		return ""
	}
	raw := strings.TrimSpace(err.Error())
	lower := strings.ToLower(raw)
	reason := ""
	switch {
	case strings.Contains(lower, "operation not permitted"), strings.Contains(lower, "permission denied"):
		reason = "权限不足, 当前账号无权执行该操作(可尝试使用 sudo 提权或 root 账号)"
	case strings.Contains(lower, "no such file or directory"):
		reason = "目标不存在或已被删除"
	case strings.Contains(lower, "read-only file system"):
		reason = "远端文件系统为只读"
	case strings.Contains(lower, "invalid user"), strings.Contains(lower, "unknown user"),
		strings.Contains(lower, "invalid group"), strings.Contains(lower, "unknown group"):
		reason = "用户或组不存在"
	case strings.Contains(lower, "no space left on device"):
		reason = "磁盘空间不足"
	}
	if reason == "" {
		if raw == "" {
			return "远端命令执行失败"
		}
		return raw
	}
	if raw == "" {
		return reason
	}
	return reason + ": " + raw
}

// hasAnyFold 判断字符串(忽略大小写)是否包含任一关键片段。
func hasAnyFold(s string, subs ...string) bool {
	low := strings.ToLower(s)
	for _, sub := range subs {
		if strings.Contains(low, sub) {
			return true
		}
	}
	return false
}
