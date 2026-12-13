package app

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"termlink/backend/model"
)

const (
	// sftpTextDefaultMaxBytes 未指定编辑上限时的默认大小(5MB)。
	sftpTextDefaultMaxBytes int64 = 5 << 20
	// sftpTextProbeBytes 二进制探测只读前 8KB, 避免大文件整读后才发现不可编辑。
	sftpTextProbeBytes = 8 << 10
	// utf8BOM UTF-8 文件可能带的字节序标记。
	utf8BOM = "\xEF\xBB\xBF"
)

var (
	errSftpTextBinary  = errors.New("该文件不是文本文件(含二进制内容), 请下载后用本机工具编辑")
	errSftpTextNotUTF8 = errors.New("该文件不是 UTF-8 编码, 暂不支持在编辑器内编辑")
)

// SftpReadTextFile 读取远端文本文件供内置编辑器使用。
// maxBytes<=0 时使用默认 5MB; 超限、二进制、非 UTF-8 均返回明确错误。
func (a *App) SftpReadTextFile(connectionID, remotePath string, maxBytes int64) (model.SftpTextFile, error) {
	return a.readSftpText(connectionID, remotePath, maxBytes)
}

// readSftpText 是读取实现: 同时供绑定方法与外部编辑会话(本机编辑器)复用。
func (a *App) readSftpText(connectionID, remotePath string, maxBytes int64) (model.SftpTextFile, error) {
	if a.ssh == nil {
		return model.SftpTextFile{}, errNoService
	}
	if maxBytes <= 0 {
		maxBytes = sftpTextDefaultMaxBytes
	}
	entry, err := a.ssh.SftpStat(connectionID, remotePath)
	if err != nil {
		return model.SftpTextFile{}, err
	}
	if entry.IsDir {
		return model.SftpTextFile{}, fmt.Errorf("不能编辑目录: %s", remotePath)
	}
	size := int64(entry.Size)
	if size > maxBytes {
		return model.SftpTextFile{}, fmt.Errorf(
			"文件过大(%s), 超过编辑上限 %s, 请下载后编辑", textSize(size), textSize(maxBytes))
	}
	data, err := a.ssh.SftpReadAt(connectionID, remotePath, 0, size)
	if err != nil {
		return model.SftpTextFile{}, err
	}
	content, bom, crlf, err := decodeText(data)
	if err != nil {
		slog.Warn("sftp-editor: 拒绝打开", "path", remotePath, "size", size, "err", err)
		return model.SftpTextFile{}, err
	}
	return model.SftpTextFile{
		Content:     content,
		Size:        size,
		Modified:    entry.Modified,
		Permissions: entry.Permissions,
		Bom:         bom,
		Crlf:        crlf,
		MaxBytes:    maxBytes,
	}, nil
}

// SftpSaveTextFile 保存远端文本文件。
// 非 Force 时先比对打开时的 mtime/size 基线, 不一致返回 Conflict 且不写入;
// 写入使用整文件截断覆盖, 保留远端原权限。
func (a *App) SftpSaveTextFile(req model.SftpSaveRequest) (model.SftpSaveResult, error) {
	return a.saveSftpText(req)
}

// saveSftpText 是保存实现: 同时供绑定方法与外部编辑会话(本机编辑器)复用。
func (a *App) saveSftpText(req model.SftpSaveRequest) (model.SftpSaveResult, error) {
	if a.ssh == nil {
		return model.SftpSaveResult{}, errNoService
	}
	if req.ConnID == "" || req.RemotePath == "" {
		return model.SftpSaveResult{}, errors.New("保存参数不完整")
	}
	if !req.Force && req.ExpectedModified != "" {
		cur, err := a.ssh.SftpStat(req.ConnID, req.RemotePath)
		if err != nil {
			return model.SftpSaveResult{
				Conflict: true,
				Message:  "无法读取远端文件状态: " + err.Error(),
			}, nil
		}
		if isConflict(req.ExpectedModified, req.ExpectedSize, cur.Modified, int64(cur.Size)) {
			slog.Warn("sftp-editor: 检测到远端变更",
				"path", req.RemotePath, "baseline", req.ExpectedModified, "remote", cur.Modified)
			return model.SftpSaveResult{
				Conflict: true,
				Modified: cur.Modified,
				Size:     int64(cur.Size),
				Message:  "远端文件已被修改",
			}, nil
		}
	}
	data := encodeText(req.Content, req.Bom, req.Crlf)
	if err := a.ssh.SftpWriteAll(req.ConnID, req.RemotePath, data); err != nil {
		slog.Error("sftp-editor: 保存失败", "path", req.RemotePath, "err", err)
		return model.SftpSaveResult{}, err
	}
	res := model.SftpSaveResult{OK: true, Size: int64(len(data))}
	cur, err := a.ssh.SftpStat(req.ConnID, req.RemotePath)
	if err != nil {
		res.Message = "已保存, 但无法读取新状态: " + err.Error()
		slog.Warn("sftp-editor: 保存后读取状态失败", "path", req.RemotePath, "err", err)
		return res, nil
	}
	res.Modified = cur.Modified
	res.Size = int64(cur.Size)
	slog.Info("sftp-editor: 已保存", "path", req.RemotePath, "size", res.Size)
	return res, nil
}

// probeHasNul 前 8KB 是否含 NUL 字节(文本文件不会出现, 用于快速识别二进制)。
func probeHasNul(data []byte) bool {
	probe := data
	if len(probe) > sftpTextProbeBytes {
		probe = probe[:sftpTextProbeBytes]
	}
	return bytes.IndexByte(probe, 0) >= 0
}

// looksBinary 含 NUL 或整体不是合法 UTF-8 即视为不可编辑。
func looksBinary(data []byte) bool {
	return probeHasNul(data) || !utf8.Valid(data)
}

// decodeText 校验并解码文本: 去 BOM、统一 LF, 同时记录原文件的 BOM/CRLF 特征。
func decodeText(data []byte) (content string, bom, crlf bool, err error) {
	if probeHasNul(data) {
		return "", false, false, errSftpTextBinary
	}
	body := data
	if bytes.HasPrefix(body, []byte(utf8BOM)) {
		bom = true
		body = body[len(utf8BOM):]
	}
	if !utf8.Valid(body) {
		return "", bom, false, errSftpTextNotUTF8
	}
	crlf = bytes.Contains(body, []byte("\r\n"))
	return strings.ReplaceAll(string(body), "\r\n", "\n"), bom, crlf, nil
}

// encodeText 按原文件特征还原内容: 统一为 LF 后按需转 CRLF, 需要时补回 BOM。
func encodeText(content string, bom, crlf bool) []byte {
	s := strings.ReplaceAll(content, "\r\n", "\n")
	if crlf {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	out := make([]byte, 0, len(s)+len(utf8BOM))
	if bom {
		out = append(out, []byte(utf8BOM)...)
	}
	return append(out, s...)
}

// isConflict 远端 mtime/size 与打开时基线不一致即冲突; 空基线不做检测。
func isConflict(expectedModified string, expectedSize int64, curModified string, curSize int64) bool {
	if expectedModified == "" {
		return false
	}
	return expectedModified != curModified || expectedSize != curSize
}

// textSize 人类可读的字节数(错误提示用)。
func textSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
