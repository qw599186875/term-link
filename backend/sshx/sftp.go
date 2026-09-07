package sshx

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/pkg/sftp"

	"termlink/backend/model"
)

// ConnHandle 扩展: 惰性 SFTP 客户端。
// 开启并发读/写, 让单个文件句柄同时保有多个在途请求, 显著提升大文件吞吐。
func (h *ConnHandle) sftpClient() (*sftp.Client, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.client == nil {
		return nil, errors.New("sshx: 连接不可用")
	}
	if h.sftp != nil {
		return h.sftp, nil
	}
	sc, err := sftp.NewClient(h.client,
		sftp.UseConcurrentReads(true),
		sftp.UseConcurrentWrites(true),
	)
	if err != nil {
		return nil, err
	}
	h.sftp = sc
	return sc, nil
}

// transferBufSize 大文件流式传输缓冲(读入块), 与 pkg/sftp 并发请求配合覆盖网络延迟。
const transferBufSize = 256 * 1024

// SftpStreamCopy 单个文件流式传输(整文件只打开一次 SFTP 句柄), 取代逐块 Open 的慢实现。
// direction: 'upload' 本地→远端; 'download' 远端→本地。offset>0 支持断点续传。
// onProgress 每传输一个缓冲块回调累计字节(done=offset+已拷), 返回 error 时中止。
func (m *ConnManager) SftpStreamCopy(ctx context.Context, connID, direction, localPath, remotePath string, offset int64, onProgress func(done int64) error) (int64, error) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return 0, err
	}
	buf := make([]byte, transferBufSize)
	var total int64

	checkCtx := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	report := func() error {
		if onProgress != nil {
			if err := onProgress(offset + total); err != nil {
				return err
			}
		}
		return checkCtx()
	}

	if direction == "upload" {
		lf, err := os.Open(localPath)
		if err != nil {
			return 0, err
		}
		defer lf.Close()
		if offset > 0 {
			if _, err := lf.Seek(offset, io.SeekStart); err != nil {
				return 0, err
			}
		}
		rf, err := sc.OpenFile(remotePath, os.O_WRONLY|os.O_CREATE)
		if err != nil {
			return 0, err
		}
		if offset > 0 {
			if _, err := rf.Seek(offset, io.SeekStart); err != nil {
				rf.Close()
				return 0, err
			}
		}
		defer rf.Close()
		for {
			if err := checkCtx(); err != nil {
				return total, err
			}
			n, rerr := lf.Read(buf)
			if n > 0 {
				if _, werr := rf.Write(buf[:n]); werr != nil {
					return total, werr
				}
				total += int64(n)
				if err := report(); err != nil {
					return total, err
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				return total, rerr
			}
		}
		return total, rf.Close()
	}

	// download
	if err := os.MkdirAll(path.Dir(localPath), 0o755); err != nil {
		return 0, err
	}
	lf, err := os.OpenFile(localPath, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	defer lf.Close()
	if offset > 0 {
		if _, err := lf.Seek(offset, io.SeekStart); err != nil {
			return 0, err
		}
	}
	rf, err := sc.Open(remotePath)
	if err != nil {
		return 0, err
	}
	defer rf.Close()
	if offset > 0 {
		if _, err := rf.Seek(offset, io.SeekStart); err != nil {
			return 0, err
		}
	}
	for {
		if err := checkCtx(); err != nil {
			return total, err
		}
		n, rerr := rf.Read(buf)
		if n > 0 {
			if _, werr := lf.Write(buf[:n]); werr != nil {
				return total, werr
			}
			total += int64(n)
			if err := report(); err != nil {
				return total, err
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			// sftp 读可能返回 io.EOF 之外的正常结尾; 有数据则继续
			if n == 0 {
				return total, rerr
			}
		}
	}
	return total, nil
}

// GetSFTP 获取连接对应的 SFTP 客户端。
func (m *ConnManager) GetSFTP(connID string) (*sftp.Client, error) {
	h := m.get(connID)
	if h == nil {
		return nil, errors.New("sshx: 连接不存在")
	}
	return h.sftpClient()
}

// SftpListDir 远程目录列表。
func (m *ConnManager) SftpListDir(connID, remotePath string) ([]model.FileEntry, error) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return nil, err
	}
	info, err := sc.ReadDir(remotePath)
	if err != nil {
		return nil, err
	}
	out := make([]model.FileEntry, 0, len(info))
	for _, fi := range info {
		name := fi.Name()
		isDir := fi.IsDir()
		out = append(out, model.FileEntry{
			Name:        name,
			Path:        path.Join(remotePath, name),
			IsDir:       isDir,
			Size:        uint64(fi.Size()),
			Modified:    fi.ModTime().Format(time.RFC3339),
			Permissions: fi.Mode().Perm().String(),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// SftpReadAt 从 offset 读取 length 字节(供传输/浏览器下载)。
func (m *ConnManager) SftpReadAt(connID, remotePath string, offset, length int64) ([]byte, error) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return nil, err
	}
	f, err := sc.Open(remotePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	buf := make([]byte, length)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:n], nil
}

// SftpWriteAt 写入数据: offset>=0 覆盖写入; offset<0 追加。
func (m *ConnManager) SftpWriteAt(connID, remotePath string, offset int64, data []byte) error {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return err
	}
	if offset < 0 {
		fi, err := sc.Stat(remotePath)
		if err == nil {
			offset = fi.Size()
		} else {
			offset = 0
		}
	}
	// 用 O_WRONLY|O_CREATE, 若 offset 大于 0 则需要保留原头部数据(OpenFile 截断问题)
	// 方案: 以 O_WRONLY|O_CREATE 打开(不截断), 再 seek 写入; pkg/sftp 的 O_CREATE 不自动截断。
	flags := os.O_WRONLY | os.O_CREATE
	f, err := sc.OpenFile(remotePath, flags)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Close()
}

// SftpMkdir 新建目录。
func (m *ConnManager) SftpMkdir(connID, remotePath string) error {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return err
	}
	return sc.Mkdir(remotePath)
}

// SftpRename 重命名/移动。
func (m *ConnManager) SftpRename(connID, oldPath, newPath string) error {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return err
	}
	return sc.Rename(oldPath, newPath)
}

// SftpChmod 修改权限(mode 八进制)。
func (m *ConnManager) SftpChmod(connID, remotePath string, mode os.FileMode) error {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return err
	}
	return sc.Chmod(remotePath, mode)
}

// SftpDelete 递归删除文件或目录。
func (m *ConnManager) SftpDelete(connID, remotePath string) error {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return err
	}
	fi, err := sc.Stat(remotePath)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return sc.Remove(remotePath)
	}
	entries, err := sc.ReadDir(remotePath)
	if err != nil {
		return err
	}
	for _, e := range entries {
		child := path.Join(remotePath, e.Name())
		if e.IsDir() {
			if err := m.SftpDelete(connID, child); err != nil {
				return err
			}
		} else if err := sc.Remove(child); err != nil {
			return err
		}
	}
	return sc.RemoveDirectory(remotePath)
}

// SftpStat 获取单个文件信息。
func (m *ConnManager) SftpStat(connID, remotePath string) (*model.FileEntry, error) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return nil, err
	}
	fi, err := sc.Stat(remotePath)
	if err != nil {
		return nil, err
	}
	return &model.FileEntry{
		Name:        path.Base(remotePath),
		Path:        remotePath,
		IsDir:       fi.IsDir(),
		Size:        uint64(fi.Size()),
		Modified:    fi.ModTime().Format(time.RFC3339),
		Permissions: fi.Mode().Perm().String(),
	}, nil
}

// closeSFTP 连接释放时关闭 sftp。
func (h *ConnHandle) closeSFTP() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sftp != nil {
		_ = h.sftp.Close()
		h.sftp = nil
	}
}
