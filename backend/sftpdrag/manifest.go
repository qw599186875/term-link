// Package sftpdrag 实现 SFTP 远端文件/文件夹向操作系统拖出下载。
// 清单枚举与 Windows FILEDESCRIPTORW 构建与平台无关, 原生 OLE 拖放在
// drag_windows.go 中实现; 其他平台仅返回不支持错误。
package sftpdrag

import (
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
	"unicode/utf16"

	"termlink/backend/model"
)

// maxDescriptorPathUnits FILEDESCRIPTORW.cFileName 最多容纳 259 个 UTF-16 单元
// (MAX_PATH 260 含结尾 NUL)。
const maxDescriptorPathUnits = 259

// maxWalkDepth 目录递归深度上限, 防止异常链接/构造数据导致无限递归。
const maxWalkDepth = 64

// RemoteFS 拖拽下载所需的远端文件系统能力(由 app 层适配 sshx.ConnManager)。
type RemoteFS interface {
	// Stat 读取条目信息(软链接需带目标类型/断链信息)。
	Stat(connID, remotePath string) (*model.FileEntry, error)
	// ListDir 列出目录子项。
	ListDir(connID, remotePath string) ([]model.FileEntry, error)
	// Open 打开远端文件供按需流式读取。
	Open(connID, remotePath string) (io.ReadSeekCloser, error)
}

// ManifestEntry 拖出清单中的单个对象。
type ManifestEntry struct {
	// RelPath 相对拖出目标的 Windows 路径(反斜杠分隔), 写入 FILEDESCRIPTORW.cFileName。
	RelPath string
	// RemotePath 远端绝对路径, 供按需打开读取。
	RemotePath string
	// Size 文件大小(目录恒为 0)。
	Size int64
	// IsDir 是否为目录(含空目录描述符)。
	IsDir bool
	// ModTime 远端修改时间(解析失败为零值)。
	ModTime time.Time
}

// Manifest 一次拖拽的文件树清单。
type Manifest struct {
	RootName       string
	RootRemotePath string
	Entries        []ManifestEntry
	TotalBytes     int64
	FileCount      int
	DirCount       int
}

// Request 拖出下载请求。
type Request struct {
	FS         RemoteFS
	ConnID     string
	RemotePath string
	Name       string
	// RunOnUI 把回调派发到拥有窗口与消息循环的 UI 主线程执行(Windows OLE 拖放要求)。
	// 为空时退化为在独立锁定的 OS 线程上执行(仅用于非 Wails 环境/测试)。
	RunOnUI func(func())
	// NewTask 在壳层首次读取文件流时创建拖出下载任务(可选)。
	// 返回的任务用于上报进度/失败/完成; 为空表示不跟踪进度。
	NewTask func(DragTaskInfo) DragTask
}

// DragTaskInfo 拖出下载任务创建信息。
type DragTaskInfo struct {
	Name       string
	RemotePath string
	TotalBytes int64
	FileCount  int
	DirCount   int
}

// DragTask 拖出下载任务句柄(由 app 层用传输队列实现)。
// AddBytes 返回错误表示任务已被取消, 流读取应立即中止。
type DragTask interface {
	AddBytes(n int64) error
	Fail(err error)
	Done()
}

// BuildManifest 根据远端路径生成拖出清单。
// 目录递归枚举, 同时登记目录描述符以支持空目录; 不跟随指向目录的软链接(避免环与越界);
// 断链跳过, 指向文件的软链接按目标文件下载。
func BuildManifest(fs RemoteFS, connID, remotePath, name string) (*Manifest, error) {
	if fs == nil {
		return nil, errors.New("拖拽下载未就绪")
	}
	if connID == "" {
		return nil, errors.New("连接尚未建立")
	}
	remotePath = strings.TrimSpace(remotePath)
	if remotePath == "" {
		return nil, errors.New("远端路径不能为空")
	}

	root, err := fs.Stat(connID, remotePath)
	if err != nil {
		return nil, fmt.Errorf("读取远端路径失败: %w", err)
	}
	if root == nil {
		return nil, errors.New("远端路径不存在")
	}
	if root.IsSymlink && root.LinkBroken {
		return nil, fmt.Errorf("链接「%s」的目标不存在, 无法下载", root.Name)
	}
	rootIsDir := root.IsDir || (root.IsSymlink && root.LinkIsDir)

	baseName := strings.TrimSpace(name)
	if baseName == "" {
		baseName = root.Name
	}
	if baseName == "" {
		baseName = path.Base(remotePath)
	}
	rootName := sanitizeWinComponent(baseName)
	if err := checkDescriptorPath(rootName); err != nil {
		return nil, err
	}

	m := &Manifest{RootName: rootName, RootRemotePath: remotePath}
	if !rootIsDir {
		m.Entries = append(m.Entries, ManifestEntry{
			RelPath:    rootName,
			RemotePath: remotePath,
			Size:       int64(root.Size),
			ModTime:    parseRemoteTime(root.Modified),
		})
		m.TotalBytes = int64(root.Size)
		m.FileCount = 1
		return m, nil
	}

	// 根目录本身先登记描述符, 这样仅含空目录(或空文件夹)也能落盘。
	m.Entries = append(m.Entries, ManifestEntry{
		RelPath:    rootName,
		RemotePath: remotePath,
		IsDir:      true,
		ModTime:    parseRemoteTime(root.Modified),
	})
	m.DirCount = 1

	var walk func(absDir, relDir string, depth int) error
	walk = func(absDir, relDir string, depth int) error {
		if depth > maxWalkDepth {
			return errors.New("目录层级过深(可能包含链接环)")
		}
		children, err := fs.ListDir(connID, absDir)
		if err != nil {
			return fmt.Errorf("读取远端目录 %s 失败: %w", absDir, err)
		}
		for _, child := range children {
			// 跳过断链与指向目录的软链接: 目录链接不跟随, 与现有整目录下载/上传策略保持一致。
			if child.IsSymlink {
				if child.LinkBroken || child.LinkIsDir {
					continue
				}
			}
			rel := relDir + `\` + sanitizeWinComponent(child.Name)
			if err := checkDescriptorPath(rel); err != nil {
				return err
			}
			mod := parseRemoteTime(child.Modified)
			if child.IsDir {
				m.Entries = append(m.Entries, ManifestEntry{
					RelPath:    rel,
					RemotePath: child.Path,
					IsDir:      true,
					ModTime:    mod,
				})
				m.DirCount++
				if err := walk(child.Path, rel, depth+1); err != nil {
					return err
				}
				continue
			}
			size := int64(child.Size)
			if size < 0 {
				size = 0
			}
			m.Entries = append(m.Entries, ManifestEntry{
				RelPath:    rel,
				RemotePath: child.Path,
				Size:       size,
				ModTime:    mod,
			})
			m.TotalBytes += size
			m.FileCount++
		}
		return nil
	}
	if err := walk(remotePath, rootName, 0); err != nil {
		return nil, err
	}
	return m, nil
}

// checkDescriptorPath 校验相对路径不超过 FILEDESCRIPTORW.cFileName 容量。
func checkDescriptorPath(rel string) error {
	if len(utf16.Encode([]rune(rel))) > maxDescriptorPathUnits {
		return fmt.Errorf("路径或名称过长(超过 Windows %d 字符限制), 无法拖出: %s",
			maxDescriptorPathUnits, rel)
	}
	return nil
}

// parseRemoteTime 解析 model.FileEntry.Modified(RFC3339), 失败返回零值。
func parseRemoteTime(s string) time.Time {
	if strings.TrimSpace(s) == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// illegalWinNameChars Windows 文件名非法字符。
const illegalWinNameChars = `<>:"/\|?*`

// sanitizeWinComponent 清洗单个路径分量, 避免远端 Linux 合法命名在 Windows 无法落盘。
// 非法字符与控制字符替换为 '_', 去掉结尾空格/点, 并为保留设备名加前缀。
func sanitizeWinComponent(s string) string {
	s = strings.ToValidUTF8(s, "_")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || strings.ContainsRune(illegalWinNameChars, r) {
			b.WriteRune('_')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimRight(b.String(), " .")
	if out == "" || out == "." || out == ".." {
		out = "_"
	}
	base := out
	if i := strings.IndexByte(out, '.'); i >= 0 {
		base = out[:i]
	}
	if isReservedWinDevice(base) {
		out = "_" + out
	}
	return out
}

// isReservedWinDevice 判断是否为 Windows 保留设备名(CON/PRN/AUX/NUL/COM1-9/LPT1-9)。
func isReservedWinDevice(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	switch upper {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) {
		return upper[3] >= '1' && upper[3] <= '9'
	}
	return false
}
