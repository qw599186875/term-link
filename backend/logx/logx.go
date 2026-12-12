// Package logx 提供应用日志落盘: 基于标准库 log/slog, 按文件大小轮转。
// 设计目标: 不引入第三方依赖, 进程内并发安全, 日志同时输出到文件与控制台,
// 便于 wails dev 期间观察, 也满足"关键操作可追溯"的部署要求。
package logx

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

const (
	// DefaultMaxSize 单个日志文件上限(10MB)。
	DefaultMaxSize int64 = 10 << 20
	// DefaultKeep 日志文件总份数(含当前文件), 超出后删除最旧备份。
	DefaultKeep = 5
	// DefaultFileName 默认日志文件名。
	DefaultFileName = "termlink.log"
)

// Options 日志初始化参数。
type Options struct {
	// Dir 日志目录(不存在会自动创建)。
	Dir string
	// FileName 主日志文件名, 默认 termlink.log。
	FileName string
	// MaxSize 单文件上限(字节), 默认 10MB。
	MaxSize int64
	// Keep 文件总份数(含当前文件), 默认 5。
	Keep int
}

// RotatingWriter 按大小轮转的文件写入器。
// 轮转命名: termlink.log(当前) / termlink.log.1(次新) … termlink.log.N。
type RotatingWriter struct {
	mu       sync.Mutex
	path     string
	fileName string
	maxSize  int64
	keep     int
	file     *os.File
	size     int64
	closed   bool
}

// NewRotatingWriter 创建写入器; 已存在的日志文件会以追加方式继续写入。
func NewRotatingWriter(opts Options) (*RotatingWriter, error) {
	if opts.Dir == "" {
		return nil, fmt.Errorf("logx: 日志目录不能为空")
	}
	if opts.FileName == "" {
		opts.FileName = DefaultFileName
	}
	if opts.MaxSize <= 0 {
		opts.MaxSize = DefaultMaxSize
	}
	if opts.Keep < 1 {
		opts.Keep = DefaultKeep
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("logx: 创建日志目录失败: %w", err)
	}
	w := &RotatingWriter{
		path:     filepath.Join(opts.Dir, opts.FileName),
		fileName: opts.FileName,
		maxSize:  opts.MaxSize,
		keep:     opts.Keep,
	}
	if err := w.openLocked(); err != nil {
		return nil, err
	}
	return w, nil
}

// openLocked 以追加方式打开当前日志文件并记录已有大小; 调用方需持有锁(初始化阶段除外)。
func (w *RotatingWriter) openLocked() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("logx: 打开日志文件失败: %w", err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("logx: 读取日志文件状态失败: %w", err)
	}
	w.file = f
	w.size = st.Size()
	return nil
}

// Write 写入日志; 超过上限时先轮转再写。
func (w *RotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	// 单条日志本身超过上限时也允许写入(否则会丢日志), 由下一次写入触发轮转。
	if w.size > 0 && w.size+int64(len(p)) > w.maxSize {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// rotateLocked 关闭当前文件并顺移备份, 然后重新打开空文件; 调用方需持有锁。
func (w *RotatingWriter) rotateLocked() error {
	if w.file != nil {
		_ = w.file.Sync()
		if err := w.file.Close(); err != nil {
			return fmt.Errorf("logx: 关闭日志文件失败: %w", err)
		}
		w.file = nil
	}
	// 备份编号越大越旧: 删除最旧, 其余依次后移。
	for i := w.keep - 1; i >= 1; i-- {
		src := w.path + "." + strconv.Itoa(i)
		if i == w.keep-1 {
			_ = os.Remove(src)
			continue
		}
		_ = os.Rename(src, w.path+"."+strconv.Itoa(i+1))
	}
	if w.keep == 1 {
		// 只保留当前文件: 直接丢弃旧内容。
		_ = os.Remove(w.path)
	} else if err := os.Rename(w.path, w.path+".1"); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("logx: 轮转日志文件失败: %w", err)
	}
	w.size = 0
	return w.openLocked()
}

// Close 同步并关闭当前文件; 重复调用安全。
func (w *RotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.file == nil {
		return nil
	}
	_ = w.file.Sync()
	err := w.file.Close()
	w.file = nil
	return err
}

// Setup 安装全局 slog: 文本格式, 同时写轮转文件与 stderr。
// 返回的 close 用于退出前刷新并关闭文件; 失败时不改变全局 logger。
func Setup(opts Options) (func(), error) {
	w, err := NewRotatingWriter(opts)
	if err != nil {
		return nil, err
	}
	handler := slog.NewTextHandler(io.MultiWriter(w, os.Stderr), &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})
	slog.SetDefault(slog.New(handler))
	return func() { _ = w.Close() }, nil
}
