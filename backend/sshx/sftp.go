package sshx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
)

// ConnHandle 扩展: 惰性 SFTP 客户端。
// 开启并发读/写, 让单个文件句柄同时保有多个在途请求, 显著提升大文件吞吐。
// 启用 sudo 提权 SFTP 时, 通过 sudo 启动 sftp-server 并用 NewClientPipe 驱动;
// 启动失败会记录原因并回退普通 SFTP(前端可读取错误提示)。
func (h *ConnHandle) sftpClient() (*sftp.Client, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.client == nil {
		return nil, errors.New("sshx: 连接不可用")
	}
	if h.sftp != nil {
		return h.sftp, nil
	}
	if h.elevSftp && h.elevMode == modeSudo {
		sc, sess, err := newSudoSftpClient(h.client, h.elevPassword)
		if err == nil {
			h.sftp = sc
			h.sftpSess = sess
			h.sftpElevErr = ""
			return sc, nil
		}
		h.sftpElevErr = err.Error()
		slog.Warn("sshx sftp elevation failed", "conn", h.id, "err", err)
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

// newSudoSftpClient 通过 sudo 启动远端 sftp-server 并建立 SFTP 通道。
// 密码写入 stdin(sudo -S), 全程不进入命令行; 目录/权限沿用远端 root 视角。
func newSudoSftpClient(client *ssh.Client, password string) (*sftp.Client, *ssh.Session, error) {
	pathOut, err := plainClientOutput(client,
		`for p in /usr/lib/openssh/sftp-server /usr/libexec/openssh/sftp-server /usr/lib/ssh/sftp-server; do `+
			`[ -x "$p" ] && { echo "$p"; exit 0; }; done; command -v sftp-server 2>/dev/null`)
	if err != nil {
		return nil, nil, fmt.Errorf("探测 sftp-server 失败: %w", err)
	}
	serverPath := ""
	for _, line := range strings.Split(pathOut, "\n") {
		if v := strings.TrimSpace(line); v != "" {
			serverPath = v
			break
		}
	}
	if serverPath == "" {
		return nil, nil, errors.New("未找到 sftp-server, 无法启用提权 SFTP")
	}

	sess, err := client.NewSession()
	if err != nil {
		return nil, nil, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return nil, nil, err
	}
	var errBuf bytes.Buffer
	sess.Stderr = &errBuf

	cmd := "sudo " + sudoFlags(password) + " " + shellQuote(serverPath)
	if err := sess.Start(cmd); err != nil {
		_ = sess.Close()
		return nil, nil, fmt.Errorf("启动提权 sftp-server 失败: %w", err)
	}
	if password != "" {
		if _, err := fmt.Fprintf(stdin, "%s\n", password); err != nil {
			_ = sess.Close()
			return nil, nil, err
		}
	}
	sc, err := sftp.NewClientPipe(stdout, stdin,
		sftp.UseConcurrentReads(true),
		sftp.UseConcurrentWrites(true),
	)
	if err != nil {
		_ = sess.Close()
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, nil, fmt.Errorf("提权 SFTP 握手失败: %s", msg)
	}
	return sc, sess, nil
}

// plainClientOutput 在原始 SSH client 上执行一次性命令(不经过提权)。
func plainClientOutput(client *ssh.Client, command string) (string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	out, err := sess.Output(command)
	if err != nil && len(out) == 0 {
		return "", err
	}
	return string(out), nil
}

// transferBufSize 大文件流式传输缓冲(读入块), 与 pkg/sftp 并发请求配合覆盖网络延迟。
const transferBufSize = 256 * 1024

// streamOpenFlags 流式写入的打开方式: 从头传输(offset<=0)时截断旧内容, 避免同名大文件
// 被小文件覆盖后残留尾部; 断点续传时保留前缀, 只覆盖续传位置之后的数据。
func streamOpenFlags(offset int64) int {
	flags := os.O_WRONLY | os.O_CREATE
	if offset <= 0 {
		flags |= os.O_TRUNC
	}
	return flags
}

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
			return 0, fmt.Errorf("打开本地文件失败: %w", err)
		}
		defer lf.Close()
		if offset > 0 {
			if _, err := lf.Seek(offset, io.SeekStart); err != nil {
				return 0, fmt.Errorf("定位本地文件失败: %w", err)
			}
		}
		rf, err := sc.OpenFile(remotePath, streamOpenFlags(offset))
		if err != nil {
			return 0, sftpFriendlyError(err)
		}
		if offset > 0 {
			if _, err := rf.Seek(offset, io.SeekStart); err != nil {
				rf.Close()
				return 0, sftpFriendlyError(err)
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
					return total, sftpFriendlyError(werr)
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
				return total, fmt.Errorf("读取本地文件失败: %w", rerr)
			}
		}
		return total, sftpFriendlyError(rf.Close())
	}

	// download
	if err := os.MkdirAll(path.Dir(localPath), 0o755); err != nil {
		return 0, fmt.Errorf("创建本地目录失败: %w", err)
	}
	lf, err := os.OpenFile(localPath, streamOpenFlags(offset), 0o644)
	if err != nil {
		return 0, fmt.Errorf("创建本地文件失败: %w", err)
	}
	defer lf.Close()
	if offset > 0 {
		if _, err := lf.Seek(offset, io.SeekStart); err != nil {
			return 0, fmt.Errorf("定位本地文件失败: %w", err)
		}
	}
	rf, err := sc.Open(remotePath)
	if err != nil {
		return 0, sftpFriendlyError(err)
	}
	defer rf.Close()
	if offset > 0 {
		if _, err := rf.Seek(offset, io.SeekStart); err != nil {
			return 0, sftpFriendlyError(err)
		}
	}
	for {
		if err := checkCtx(); err != nil {
			return total, err
		}
		n, rerr := rf.Read(buf)
		if n > 0 {
			if _, werr := lf.Write(buf[:n]); werr != nil {
				return total, fmt.Errorf("写入本地文件失败: %w", werr)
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
				return total, sftpFriendlyError(rerr)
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

// resolveLinkTarget 把 ReadLink 返回的目标解析为绝对路径: 绝对路径直接清理,
// 相对路径按链接所在目录展开(如 ../lib -> /usr/lib)。
func resolveLinkTarget(remotePath, target string) string {
	if path.IsAbs(target) {
		return path.Clean(target)
	}
	return path.Clean(path.Join(path.Dir(remotePath), target))
}

// entryFromInfo 由 lstat 结果构建目录项; 软链接额外解析目标路径与目标类型(断链不报错)。
// remotePath 必须是绝对远程路径, 便于把相对链接目标按所在目录展开。
func entryFromInfo(sc *sftp.Client, remotePath, name string, fi os.FileInfo) model.FileEntry {
	e := model.FileEntry{
		Name:        name,
		Path:        remotePath,
		IsDir:       fi.IsDir(),
		Size:        uint64(fi.Size()),
		Modified:    fi.ModTime().Format(time.RFC3339),
		Permissions: fi.Mode().Perm().String(),
	}
	// UID/GID 数值属主: 名称由目录列表后统一解析, 解析失败时展示数字
	if st, ok := fi.Sys().(*sftp.FileStat); ok {
		e.UID = st.UID
		e.GID = st.GID
		e.Owner = strconv.FormatUint(uint64(st.UID), 10)
		e.Group = strconv.FormatUint(uint64(st.GID), 10)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		return e
	}
	e.IsSymlink = true
	target, err := sc.ReadLink(remotePath)
	if err != nil || target == "" {
		e.LinkBroken = true
		// lstat 的 size 是链接自身长度(目标字符串字节数), 断链时展示成文件大小会误导
		e.Size = 0
		return e
	}
	e.LinkTarget = resolveLinkTarget(remotePath, target)
	// Stat 跟随链接: 用于判断目标目录/文件及展示目标大小与修改时间。
	ti, serr := sc.Stat(remotePath)
	if serr != nil {
		e.LinkBroken = true
		e.Size = 0
		return e
	}
	e.LinkIsDir = ti.IsDir()
	e.Size = uint64(ti.Size())
	e.Modified = ti.ModTime().Format(time.RFC3339)
	e.Permissions = ti.Mode().Perm().String()
	if st, ok := ti.Sys().(*sftp.FileStat); ok {
		e.UID = st.UID
		e.GID = st.GID
		e.Owner = strconv.FormatUint(uint64(st.UID), 10)
		e.Group = strconv.FormatUint(uint64(st.GID), 10)
	}
	return e
}

// ownerNameMaps 惰性拉取 uid/gid → 用户/组名映射(每连接一次)。
// getent 不可用时回退读取 /etc/passwd、/etc/group; 都失败则返回空映射, 前端展示数字。
func (h *ConnHandle) ownerNameMaps() (map[uint32]string, map[uint32]string) {
	h.mu.Lock()
	if h.uidNames != nil {
		u, g := h.uidNames, h.gidNames
		h.mu.Unlock()
		return u, g
	}
	client := h.client
	h.mu.Unlock()

	uids := map[uint32]string{}
	gids := map[uint32]string{}
	if client != nil {
		if out, err := plainClientOutput(client, "getent passwd 2>/dev/null || cat /etc/passwd 2>/dev/null"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				f := strings.Split(line, ":")
				if len(f) < 3 {
					continue
				}
				if id, err := strconv.ParseUint(f[2], 10, 32); err == nil {
					uids[uint32(id)] = f[0]
				}
			}
		}
		if out, err := plainClientOutput(client, "getent group 2>/dev/null || cat /etc/group 2>/dev/null"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				f := strings.Split(line, ":")
				if len(f) < 3 {
					continue
				}
				if id, err := strconv.ParseUint(f[2], 10, 32); err == nil {
					gids[uint32(id)] = f[0]
				}
			}
		}
	}
	h.mu.Lock()
	if h.uidNames == nil {
		h.uidNames = uids
	}
	if h.gidNames == nil {
		h.gidNames = gids
	}
	u, g := h.uidNames, h.gidNames
	h.mu.Unlock()
	return u, g
}

// fillOwnerNames 把目录项里的 uid/gid 换成可读名称(找不到则保留数字)。
func (h *ConnHandle) fillOwnerNames(list []model.FileEntry) {
	uids, gids := h.ownerNameMaps()
	if len(uids) == 0 && len(gids) == 0 {
		return
	}
	for i := range list {
		if name, ok := uids[list[i].UID]; ok {
			list[i].Owner = name
		}
		if name, ok := gids[list[i].GID]; ok {
			list[i].Group = name
		}
	}
}

// SftpHomeDir 返回 SFTP 登录后的默认目录(通常为用户家目录)。
// 用于 SFTP 默认起始目录留空时定位家目录, 以及前端 ~/ 路径候选展开。
func (m *ConnManager) SftpHomeDir(connID string) (string, error) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return "", err
	}
	wd, err := sc.Getwd()
	if err != nil || strings.TrimSpace(wd) == "" {
		// Getwd 依赖 RealPath, 部分受限服务端不支持: 回落到根目录而不是报错。
		return "/", nil
	}
	return wd, nil
}

// SftpListDir 远程目录列表(含软链接解析: 指向目录的链接可继续进入)。
func (m *ConnManager) SftpListDir(connID, remotePath string) ([]model.FileEntry, error) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return nil, err
	}
	info, err := sc.ReadDir(remotePath)
	if err != nil {
		return nil, sftpFriendlyError(err)
	}
	out := make([]model.FileEntry, 0, len(info))
	for _, fi := range info {
		full := path.Join(remotePath, fi.Name())
		out = append(out, entryFromInfo(sc, full, fi.Name(), fi))
	}
	if h := m.get(connID); h != nil {
		h.fillOwnerNames(out)
	}
	sort.SliceStable(out, func(i, j int) bool {
		di := out[i].IsDir || out[i].LinkIsDir
		dj := out[j].IsDir || out[j].LinkIsDir
		if di != dj {
			return di
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// SftpOpenRead 打开远端文件供按需流式读取(拖拽下载 IStream 使用)。
func (m *ConnManager) SftpOpenRead(connID, remotePath string) (io.ReadSeekCloser, error) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return nil, err
	}
	f, err := sc.Open(remotePath)
	if err != nil {
		return nil, sftpFriendlyError(err)
	}
	return f, nil
}

// SftpReadAt 从 offset 读取 length 字节(供传输/浏览器下载)。
func (m *ConnManager) SftpReadAt(connID, remotePath string, offset, length int64) ([]byte, error) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return nil, err
	}
	f, err := sc.Open(remotePath)
	if err != nil {
		return nil, sftpFriendlyError(err)
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, sftpFriendlyError(err)
	}
	buf := make([]byte, length)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, sftpFriendlyError(err)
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
		return sftpFriendlyError(err)
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return sftpFriendlyError(err)
	}
	if _, err := f.Write(data); err != nil {
		return sftpFriendlyError(err)
	}
	return sftpFriendlyError(f.Close())
}

// SftpWriteAll 整文件覆盖写入(远程文本编辑保存用)。
// 使用 O_WRONLY|O_CREATE|O_TRUNC 从头写, 保持文件原有权限(不做 chmod)。
func (m *ConnManager) SftpWriteAll(connID, remotePath string, data []byte) error {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return err
	}
	f, err := sc.OpenFile(remotePath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return sftpFriendlyError(err)
	}
	n, werr := f.Write(data)
	if werr != nil {
		_ = f.Close()
		return sftpFriendlyError(werr)
	}
	if n != len(data) {
		_ = f.Close()
		return fmt.Errorf("sshx: 写入不完整(%d/%d 字节)", n, len(data))
	}
	return sftpFriendlyError(f.Close())
}

// SftpMkdir 新建目录; 已存在同名项时明确报重名错误。
func (m *ConnManager) SftpMkdir(connID, remotePath string) error {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return err
	}
	// 先检查同名项, 避免服务端只返回笼统的 Failure; 断链/无权限等由后续 Mkdir 统一报错。
	if _, lerr := sc.Lstat(remotePath); lerr == nil {
		return errors.New("目标已存在同名文件或目录: " + path.Base(remotePath))
	}
	if err := sc.Mkdir(remotePath); err != nil {
		return sftpFriendlyError(err)
	}
	return nil
}

// SftpMkdirAll 递归创建远端目录(已存在不报错), 供目录上传重建层级使用。
func (m *ConnManager) SftpMkdirAll(connID, remotePath string) error {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return err
	}
	return sc.MkdirAll(remotePath)
}

// SftpRename 重命名/移动; 目标已存在同名项时拦截并报重名错误, 避免静默覆盖原文件。
func (m *ConnManager) SftpRename(connID, oldPath, newPath string) error {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return err
	}
	if oldPath == newPath {
		return nil
	}
	if _, lerr := sc.Lstat(newPath); lerr == nil {
		return errors.New("目标已存在同名文件或目录: " + path.Base(newPath))
	}
	if err := sc.Rename(oldPath, newPath); err != nil {
		return sftpFriendlyError(err)
	}
	return nil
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
// 符号链接只删除链接本身(Lstat 判定), 绝不跟随链接删除目标目录内容。
func (m *ConnManager) SftpDelete(connID, remotePath string) error {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return err
	}
	fi, err := sc.Lstat(remotePath)
	if err != nil {
		return sftpFriendlyError(err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return sftpFriendlyError(sc.Remove(remotePath))
	}
	entries, err := sc.ReadDir(remotePath)
	if err != nil {
		return sftpFriendlyError(err)
	}
	for _, e := range entries {
		if err := m.SftpDelete(connID, path.Join(remotePath, e.Name())); err != nil {
			return err
		}
	}
	return sftpFriendlyError(sc.RemoveDirectory(remotePath))
}

// SftpRemoveQuiet 删除远端文件, 不存在或删除失败都不影响主流程, 用于清理临时压缩包。
func (m *ConnManager) SftpRemoveQuiet(connID, remotePath string) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return
	}
	_ = sc.Remove(remotePath)
}

// SftpStat 获取单个文件信息(软链接返回链接信息并附带目标信息)。
func (m *ConnManager) SftpStat(connID, remotePath string) (*model.FileEntry, error) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return nil, err
	}
	fi, err := sc.Lstat(remotePath)
	if err != nil {
		return nil, sftpFriendlyError(err)
	}
	e := entryFromInfo(sc, remotePath, path.Base(remotePath), fi)
	if h := m.get(connID); h != nil {
		one := []model.FileEntry{e}
		h.fillOwnerNames(one)
		e = one[0]
	}
	return &e, nil
}

// SftpWalkFiles 递归枚举远端目录下的普通文件(相对路径 + 大小)。
// 不跟随指向目录的软链接(避免环与越界); 指向文件的链接按目标大小计入并由下载侧跟随。
func (m *ConnManager) SftpWalkFiles(connID, remoteRoot string) ([]model.RemoteFile, error) {
	sc, err := m.GetSFTP(connID)
	if err != nil {
		return nil, err
	}
	out := make([]model.RemoteFile, 0, 64)
	var walk func(abs, rel string, depth int) error
	walk = func(abs, rel string, depth int) error {
		if depth > 64 {
			return errors.New("目录层级过深(可能包含链接环)")
		}
		entries, err := sc.ReadDir(abs)
		if err != nil {
			return sftpFriendlyError(err)
		}
		for _, fi := range entries {
			name := fi.Name()
			childAbs := path.Join(abs, name)
			childRel := path.Join(rel, name)
			if fi.Mode()&os.ModeSymlink != 0 {
				ti, serr := sc.Stat(childAbs)
				if serr != nil {
					continue // 断链跳过
				}
				if ti.IsDir() {
					continue // 不跟随目录链接
				}
				out = append(out, model.RemoteFile{RelPath: childRel, Size: ti.Size()})
				continue
			}
			if fi.IsDir() {
				// 先登记目录本身, 保证空目录也能在本地重建
				out = append(out, model.RemoteFile{RelPath: childRel, IsDir: true})
				if err := walk(childAbs, childRel, depth+1); err != nil {
					return err
				}
				continue
			}
			out = append(out, model.RemoteFile{RelPath: childRel, Size: fi.Size()})
		}
		return nil
	}
	if err := walk(remoteRoot, "", 0); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].RelPath < out[j].RelPath })
	return out, nil
}

// SftpChmodEx 修改权限: recursive 走远端 chmod -R(大目录快), inherit 时对目录设置 setgid。
// 启用 sudo 提权 SFTP 时自动提权; 路径与八进制模式在后端严格校验。
func (m *ConnManager) SftpChmodEx(connID, remotePath, mode string, recursive, inherit bool) error {
	clean, err := validateRemotePath(remotePath)
	if err != nil {
		return err
	}
	if !validOctalMode(mode) {
		return errors.New("权限必须是 3-4 位八进制数字")
	}
	if isRootPath(clean) && recursive {
		return errors.New("不允许递归修改根目录权限")
	}
	h := m.get(connID)
	if h == nil {
		return errors.New("sshx: 连接不存在")
	}
	elevated := h.elevSftp && h.elevMode == modeSudo
	cmd := "chmod "
	if recursive {
		cmd += "-R "
	}
	cmd += mode + " -- " + shellQuote(clean)
	if _, err := m.RunRemote(connID, cmd, elevated); err != nil {
		return errors.New(remoteCommandReason(err))
	}
	if inherit {
		if err := m.setDirSetgid(connID, clean, recursive, elevated); err != nil {
			return err
		}
	}
	return nil
}

// SftpChownEx 修改归属(user/group 可只填一个), recursive 走远端 chown -R。
// inherit 会额外对目录设置 setgid, 使新建文件/子目录自动继承该组。
func (m *ConnManager) SftpChownEx(connID, remotePath, user, group string, recursive, inherit bool) error {
	clean, err := validateRemotePath(remotePath)
	if err != nil {
		return err
	}
	user, group = strings.TrimSpace(user), strings.TrimSpace(group)
	if user == "" && group == "" {
		return errors.New("请填写用户或组")
	}
	if err := validateOwnershipToken(user, "用户"); err != nil {
		return err
	}
	if err := validateOwnershipToken(group, "组"); err != nil {
		return err
	}
	if isRootPath(clean) && recursive {
		return errors.New("不允许递归修改根目录归属")
	}
	h := m.get(connID)
	if h == nil {
		return errors.New("sshx: 连接不存在")
	}
	elevated := h.elevSftp && h.elevMode == modeSudo
	spec := user
	if group != "" {
		spec += ":" + group
	}
	cmd := "chown "
	if recursive {
		cmd += "-R "
	}
	cmd += "-- " + shellQuote(spec) + " " + shellQuote(clean)
	if _, err := m.RunRemote(connID, cmd, elevated); err != nil {
		return errors.New(remoteCommandReason(err))
	}
	if inherit {
		if err := m.setDirSetgid(connID, clean, recursive, elevated); err != nil {
			return err
		}
	}
	return nil
}

// setDirSetgid 对目录设置 setgid 位(组继承); recursive=false 时只作用于当前目录。
func (m *ConnManager) setDirSetgid(connID, clean string, recursive, elevated bool) error {
	var cmd string
	if recursive {
		cmd = "find " + shellQuote(clean) + " -type d -exec chmod g+s -- {} \\;"
	} else {
		cmd = "chmod g+s -- " + shellQuote(clean)
	}
	if _, err := m.RunRemote(connID, cmd, elevated); err != nil {
		return fmt.Errorf("设置目录组继承失败: %s", remoteCommandReason(err))
	}
	return nil
}

// SftpDeleteFast 用 rm -rf 快速删除(不逐项递归), 安全约束:
//   - 禁止根目录;
//   - 禁止一级系统目录(见 protectedRootDirs);
//   - 其他一级目录必须由调用方传入目录名作为 confirm(前端二次输入确认);
//   - 路径经绝对路径/非法字符校验, 并经单引号引用后交给 shell。
func (m *ConnManager) SftpDeleteFast(connID, remotePath, confirm string) error {
	clean, err := validateRemotePath(remotePath)
	if err != nil {
		return err
	}
	if isRootPath(clean) {
		return errors.New("禁止删除根目录")
	}
	if name := firstLevelName(clean); name != "" {
		if protectedRootDirs[name] {
			return fmt.Errorf("/%s 属于系统目录, 禁止快速删除", name)
		}
		if strings.TrimSpace(confirm) != name {
			return fmt.Errorf("一级目录需要输入目录名 %q 二次确认", name)
		}
	}
	h := m.get(connID)
	if h == nil {
		return errors.New("sshx: 连接不存在")
	}
	elevated := h.elevSftp && h.elevMode == modeSudo
	if _, err := m.RunRemote(connID, "rm -rf -- "+shellQuote(clean), elevated); err != nil {
		return errors.New(remoteCommandReason(err))
	}
	return nil
}

// closeSFTP 连接释放时关闭 sftp 及提权 SFTP 的 sudo 会话。
func (h *ConnHandle) closeSFTP() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sftp != nil {
		_ = h.sftp.Close()
		h.sftp = nil
	}
	if h.sftpSess != nil {
		_ = h.sftpSess.Close()
		h.sftpSess = nil
	}
}
