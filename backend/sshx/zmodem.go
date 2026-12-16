package sshx

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xiwh/zmodem/zmodem"
	"golang.org/x/crypto/ssh"
)

// ZmodemInfo 远端 lrzsz 可用性检测结果。
type ZmodemInfo struct {
	HasRz bool `json:"hasRz"`
	HasSz bool `json:"hasSz"`
}

// ZmodemCheck 检测远端是否安装 rz/sz(lrzsz)。
func (m *ConnManager) ZmodemCheck(connID string) (ZmodemInfo, error) {
	out, err := m.ExecOutput(connID, `command -v rz >/dev/null 2>&1 && printf rz; command -v sz >/dev/null 2>&1 && printf sz`)
	if err != nil {
		// 命令不存在时 shell 返回非零, 但输出为空, 视为都不可用
		if strings.TrimSpace(out) == "" {
			return ZmodemInfo{}, nil
		}
		return ZmodemInfo{}, err
	}
	return ZmodemInfo{HasRz: strings.Contains(out, "rz"), HasSz: strings.Contains(out, "sz")}, nil
}

// zmShellQuote 单引号转义远端 shell 参数。
func zmShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// zmRemotePathExpr 生成远端路径表达式: 支持 ~/ 展开, 其余按字面量引用。
func zmRemotePathExpr(p string) string {
	if p == "~" {
		return `"$HOME"`
	}
	if strings.HasPrefix(p, "~/") {
		return `"$HOME"/` + zmShellQuote(strings.TrimPrefix(p, "~/"))
	}
	return zmShellQuote(p)
}

// zmShellEscape 单引号 shell 转义(供 app 包复用)。
func ZmodemShellQuote(s string) string { return zmShellQuote(s) }

// openZmodemSession 打开独立 SSH 会话/PTY 执行命令。
func (m *ConnManager) openZmodemSession(connID, cmd string) (*ssh.Session, io.WriteCloser, io.Reader, error) {
	h := m.get(connID)
	if h == nil {
		return nil, nil, nil, errors.New("sshx: 连接不存在")
	}
	h.mu.Lock()
	client := h.client
	h.mu.Unlock()
	if client == nil {
		return nil, nil, nil, errors.New("sshx: 尚未建立连接")
	}
	sess, err := client.NewSession()
	if err != nil {
		return nil, nil, nil, err
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          0,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm", 24, 80, modes); err != nil {
		_ = sess.Close()
		return nil, nil, nil, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, nil, nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return nil, nil, nil, err
	}
	if err := sess.Start(cmd); err != nil {
		_ = sess.Close()
		return nil, nil, nil, err
	}
	return sess, stdin, stdout, nil
}

// feedZmodem 在协议未启动时缓冲数据并只投递完整起始帧, 避免分片导致识别失败。
func feedZmodem(z *zmodem.ZModem, buf *[]byte, data []byte) {
	if z.GetStatus() != zmodem.StatusIdle {
		_, _ = z.Write(data)
		return
	}
	*buf = append(*buf, data...)
	for {
		idx := bytes.Index(*buf, []byte{'*', '*', 0x18, 'B'})
		if idx < 0 {
			// 保留可能跨块的半个前缀
			if len(*buf) > 4 {
				*buf = (*buf)[len(*buf)-4:]
			}
			return
		}
		if len(*buf) < idx+21 {
			return
		}
		cand := append([]byte(nil), (*buf)[idx:idx+21]...)
		_, _ = z.Write(cand)
		if z.GetStatus() != zmodem.StatusIdle {
			rest := append([]byte(nil), (*buf)[idx+21:]...)
			*buf = (*buf)[:0]
			if len(rest) > 0 {
				_, _ = z.Write(rest)
			}
			return
		}
		*buf = (*buf)[idx+1:]
		if len(*buf) > 64*1024 {
			*buf = (*buf)[len(*buf)-4:]
		}
	}
}

// ZmodemSend 通过远端 rz 原生 ZMODEM 上传本地文件到远端目录。
func (m *ConnManager) ZmodemSend(connID, localPath, remoteDir string) (int64, error) {
	local, err := zmodem.NewZModemLocalFile(localPath)
	if err != nil {
		return 0, fmt.Errorf("打开本地文件失败: %w", err)
	}
	dirExpr := `"$HOME"`
	if strings.TrimSpace(remoteDir) != "" {
		dirExpr = zmRemotePathExpr(strings.TrimSpace(remoteDir))
	}
	cmd := `cd ` + dirExpr + ` && rz -y -q`
	sess, stdin, stdout, err := m.openZmodemSession(connID, cmd)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = stdin.Close()
		_ = sess.Close()
	}()

	var uploaded atomic.Bool
	var uploadMu sync.Mutex
	var uploadErr error
	z := zmodem.New(zmodem.ZModemConsumer{
		Writer:     stdin,
		EchoWriter: io.Discard,
		OnUpload: func() *zmodem.ZModemFile {
			uploaded.Store(true)
			return local
		},
		OnUploadSkip: func(file *zmodem.ZModemFile) {
			uploadMu.Lock()
			uploadErr = errors.New("远端跳过了上传文件")
			uploadMu.Unlock()
		},
		OnCheckDownload: func(file *zmodem.ZModemFile) { file.Skip() },
		OnDownload:      func(file *zmodem.ZModemFile, reader io.ReadCloser) error { return nil },
	})

	readDone := make(chan error, 1)
	go func() {
		buf := make([]byte, 8192)
		pending := make([]byte, 0, 1024)
		for {
			n, rerr := stdout.Read(buf)
			if n > 0 {
				feedZmodem(z, &pending, append([]byte(nil), buf[:n]...))
			}
			if rerr != nil {
				if rerr == io.EOF {
					readDone <- nil
				} else {
					readDone <- rerr
				}
				return
			}
		}
	}()

	timeout := 5 * time.Minute
	select {
	case rerr := <-readDone:
		if rerr != nil {
			return 0, fmt.Errorf("ZMODEM 读取失败: %w", rerr)
		}
	case <-time.After(timeout):
		_ = sess.Close()
		return 0, errors.New("ZMODEM 上传超时")
	}

	// 等待协议 goroutine 收尾(释放状态)
	deadline := time.Now().Add(3 * time.Second)
	for z.GetStatus() != zmodem.StatusIdle && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	_ = stdin.Close()
	waitErr := sess.Wait()
	uploadMu.Lock()
	err = uploadErr
	uploadMu.Unlock()
	if !uploaded.Load() {
		if waitErr != nil {
			return 0, fmt.Errorf("远端 rz 未开始传输: %w", waitErr)
		}
		return 0, errors.New("远端 rz 未开始传输(可能未安装 lrzsz 或目录不可写)")
	}
	if err != nil {
		return 0, err
	}
	if waitErr != nil {
		return 0, fmt.Errorf("ZMODEM 上传结束异常: %w", waitErr)
	}
	return int64(local.Size), nil
}

// ZmodemReceive 通过远端 sz 原生 ZMODEM 下载远端文件到本地路径。
func (m *ConnManager) ZmodemReceive(connID, remoteFile, localPath string) (int64, error) {
	cmd := `sz -q ` + zmRemotePathExpr(remoteFile)
	sess, stdin, stdout, err := m.openZmodemSession(connID, cmd)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = stdin.Close()
		_ = sess.Close()
	}()

	var started atomic.Bool
	var gotBytes atomic.Int64
	downloadDone := make(chan error, 1)
	z := zmodem.New(zmodem.ZModemConsumer{
		Writer:     stdin,
		EchoWriter: io.Discard,
		OnUpload:   func() *zmodem.ZModemFile { return nil },
		OnUploadSkip: func(file *zmodem.ZModemFile) {
		},
		OnCheckDownload: func(file *zmodem.ZModemFile) {
			// 仅允许单文件传输, 由本端决定保存路径
			if strings.ContainsAny(file.Filename, `/\`) {
				file.Skip()
			}
		},
		OnDownload: func(file *zmodem.ZModemFile, reader io.ReadCloser) error {
			started.Store(true)
			f, err := openLocalForWrite(localPath)
			if err != nil {
				downloadDone <- err
				return err
			}
			n, cerr := io.Copy(f, reader)
			gotBytes.Store(n)
			if cerr == nil {
				cerr = f.Close()
			} else {
				_ = f.Close()
			}
			downloadDone <- cerr
			return cerr
		},
	})

	readDone := make(chan error, 1)
	go func() {
		buf := make([]byte, 8192)
		pending := make([]byte, 0, 1024)
		for {
			n, rerr := stdout.Read(buf)
			if n > 0 {
				feedZmodem(z, &pending, append([]byte(nil), buf[:n]...))
			}
			if rerr != nil {
				if rerr == io.EOF {
					readDone <- nil
				} else {
					readDone <- rerr
				}
				return
			}
		}
	}()

	timeout := 5 * time.Minute
	select {
	case rerr := <-readDone:
		if rerr != nil {
			return 0, fmt.Errorf("ZMODEM 读取失败: %w", rerr)
		}
	case <-time.After(timeout):
		_ = sess.Close()
		return 0, errors.New("ZMODEM 下载超时")
	}

	if started.Load() {
		select {
		case derr := <-downloadDone:
			if derr != nil {
				return 0, fmt.Errorf("写入本地文件失败: %w", derr)
			}
		case <-time.After(5 * time.Second):
			return 0, errors.New("ZMODEM 下载写入超时")
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for z.GetStatus() != zmodem.StatusIdle && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	_ = stdin.Close()
	waitErr := sess.Wait()
	if !started.Load() {
		if waitErr != nil {
			return 0, fmt.Errorf("远端 sz 未开始传输: %w", waitErr)
		}
		return 0, errors.New("远端 sz 未开始传输(可能未安装 lrzsz 或文件不存在)")
	}
	if waitErr != nil {
		return 0, fmt.Errorf("ZMODEM 下载结束异常: %w", waitErr)
	}
	return gotBytes.Load(), nil
}

// RemoteJoin 拼接远端 POSIX 路径。
func RemoteJoin(dir, name string) string {
	if dir == "" || dir == "." {
		return name
	}
	return path.Join(dir, name)
}

func openLocalForWrite(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
}
