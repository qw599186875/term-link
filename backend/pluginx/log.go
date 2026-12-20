package pluginx

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// maxPluginLogBytes 单个插件日志文件上限, 超过则在下次启动时轮转为 .1。
	maxPluginLogBytes = 5 << 20
	// logTailChunkBytes 读取日志尾部时最多读取的字节数。
	logTailChunkBytes = 256 << 10
)

// logPath 返回插件独立日志文件路径。
func (m *Manager) logPath(id string) string {
	return filepath.Join(m.logDir, filepath.Base(id)+".log")
}

// openPluginLog 打开插件日志文件(追加); 超过上限时轮转一次, 避免无限增长。
func openPluginLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil && info.Size() > maxPluginLogBytes {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	// 时间戳行便于在管理界面区分多次启动。
	_, _ = f.WriteString(fmt.Sprintf("===== %s =====\n", time.Now().Format("2006-01-02 15:04:05")))
	return f, nil
}

// readLogTail 读取文件末尾最多 lines 行(只读末尾 256KB, 避免大日志占用内存)。
func readLogTail(path string, lines int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	size := info.Size()
	offset := int64(0)
	if size > logTailChunkBytes {
		offset = size - logTailChunkBytes
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return ""
	}
	text := string(raw)
	all := strings.Split(strings.TrimRight(text, "\n"), "\n")
	// 从文件中段开始读取时, 第一行可能被截断, 丢弃。
	if offset > 0 && len(all) > 1 {
		all = all[1:]
	}
	if lines > 0 && len(all) > lines {
		all = all[len(all)-lines:]
	}
	if len(all) == 1 && all[0] == "" {
		return ""
	}
	return strings.Join(all, "\n")
}
