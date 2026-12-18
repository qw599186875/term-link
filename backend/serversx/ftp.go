package serversx

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ftpSession 单条 FTP 控制连接会话状态。
type ftpSession struct {
	m      *Manager
	r      *runner
	root   string
	conn   net.Conn
	br     *bufio.Reader
	bw     *bufio.Writer
	user   string
	authed bool
	cwd    string // 虚拟路径, 始终以 / 开头
	binary bool
	pasv   net.Listener
	active string // PORT/EPRT 指定的主动模式地址
	rest   int64
	rnFrom string
}

// startFTP 启动 FTP 服务端(被动/主动模式, 浏览/上传/下载/重命名/删除/权限展示)。
func (m *Manager) startFTP(ctx context.Context, r *runner) error {
	root := r.cfg.FTPRoot
	if root == "" {
		root = filepath.Join(os.TempDir(), "termlink-ftp-root")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", hostPort("", r.cfg.Port))
	if err != nil {
		return err
	}
	// 记录活动连接, 停止时统一关闭
	var conns sync.Map
	go func() {
		<-ctx.Done()
		_ = ln.Close()
		conns.Range(func(_, v any) bool {
			_ = v.(net.Conn).Close()
			return true
		})
	}()
	go func() {
		defer close(r.done)
		m.addLog(r, "info", fmt.Sprintf("FTP 监听: tcp://%s 根目录 %s", ln.Addr(), root))
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			conns.Store(c, c)
			s := &ftpSession{
				m: m, r: r, root: root, conn: c,
				br: bufio.NewReader(c), bw: bufio.NewWriter(c), cwd: "/",
			}
			go func() {
				defer func() {
					conns.Delete(c)
					_ = c.Close()
				}()
				s.serve()
			}()
		}
	}()
	return nil
}

func (s *ftpSession) reply(code int, msg string) {
	_, _ = fmt.Fprintf(s.bw, "%d %s\r\n", code, msg)
	_ = s.bw.Flush()
}

func (s *ftpSession) closePasv() {
	if s.pasv != nil {
		_ = s.pasv.Close()
		s.pasv = nil
	}
}

func (s *ftpSession) serve() {
	defer s.closePasv()
	s.reply(220, "TermLink FTP Server ready")
	for {
		line, err := s.br.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		cmd, arg := line, ""
		if i := strings.IndexByte(line, ' '); i >= 0 {
			cmd, arg = line[:i], line[i+1:]
		}
		if s.dispatch(strings.ToUpper(cmd), strings.TrimSpace(arg)) {
			return
		}
	}
}

// resolve 把客户端路径解析为真实绝对路径与虚拟路径。
func (s *ftpSession) resolve(arg string) (string, string, error) {
	arg = strings.ReplaceAll(strings.TrimSpace(arg), "\\", "/")
	virt := arg
	if !strings.HasPrefix(virt, "/") {
		virt = path.Join(s.cwd, virt)
	}
	virt = path.Clean("/" + virt)
	full, err := resolveUnder(s.root, virt)
	if err != nil {
		return "", "", err
	}
	return full, virt, nil
}

// dispatch 处理一条 FTP 命令, 返回 true 表示关闭连接。
func (s *ftpSession) dispatch(cmd, arg string) bool {
	switch cmd {
	case "USER":
		if arg == "" {
			s.reply(501, "Missing username")
			return false
		}
		s.user = arg
		s.authed = false
		s.reply(331, "Password required")
		return false
	case "PASS":
		if s.user == "" {
			s.reply(503, "Login with USER first")
			return false
		}
		anon := s.r.cfg.FTPAllowAnonymous && (strings.EqualFold(s.user, "anonymous") || strings.EqualFold(s.user, "ftp"))
		ok := anon || (s.r.cfg.FTPUsername != "" && s.user == s.r.cfg.FTPUsername && arg == s.r.cfg.FTPPassword)
		if !ok {
			s.reply(530, "Login incorrect")
			s.m.addLog(s.r, "warn", fmt.Sprintf("FTP 登录失败: 用户 %s (%s)", s.user, s.conn.RemoteAddr()))
			return false
		}
		s.authed = true
		s.cwd = "/"
		s.reply(230, "Login successful")
		s.m.addLog(s.r, "info", fmt.Sprintf("FTP 客户端登录: %s (%s)", s.user, s.conn.RemoteAddr()))
		return false
	case "QUIT":
		s.reply(221, "Goodbye")
		return true
	case "FEAT":
		// 多行响应: 211- 开头, 以 211 结束
		_, _ = fmt.Fprint(s.bw, "211-Features:\r\n EPSV\r\n PASV\r\n SIZE\r\n MDTM\r\n UTF8\r\n211 End\r\n")
		_ = s.bw.Flush()
		return false
	case "OPTS":
		if strings.HasPrefix(strings.ToUpper(arg), "UTF8") {
			s.reply(200, "Always in UTF8 mode")
		} else {
			s.reply(501, "Unsupported option")
		}
		return false
	case "NOOP":
		s.reply(200, "OK")
		return false
	case "SYST":
		s.reply(215, "UNIX Type: L8")
		return false
	}
	if !s.authed {
		s.reply(530, "Please login with USER and PASS")
		return false
	}
	switch cmd {
	case "PWD", "XPWD":
		s.reply(257, fmt.Sprintf("\"%s\" is current directory", s.cwd))
	case "CWD", "XCWD":
		full, virt, err := s.resolve(arg)
		if err != nil {
			s.reply(550, "Failed to change directory")
			return false
		}
		if st, serr := os.Stat(full); serr != nil || !st.IsDir() {
			s.reply(550, "Failed to change directory")
			return false
		}
		s.cwd = virt
		s.reply(250, "Directory successfully changed")
	case "CDUP", "XCUP":
		_, virt, _ := s.resolve("..")
		s.cwd = virt
		s.reply(250, "Directory successfully changed")
	case "TYPE":
		u := strings.ToUpper(arg)
		if strings.HasPrefix(u, "I") || strings.HasPrefix(u, "L 8") {
			s.binary = true
			s.reply(200, "Type set to I")
		} else {
			s.binary = false
			s.reply(200, "Type set to A")
		}
	case "MODE":
		if strings.EqualFold(arg, "S") {
			s.reply(200, "Mode set to S")
		} else {
			s.reply(504, "Only stream mode supported")
		}
	case "STRU":
		if strings.EqualFold(arg, "F") {
			s.reply(200, "Structure set to F")
		} else {
			s.reply(504, "Only file structure supported")
		}
	case "PASV":
		s.enterPassive(false)
	case "EPSV":
		s.enterPassive(true)
	case "PORT":
		if addr, ok := parseFtpPort(arg); ok {
			s.closePasv()
			s.active = addr
			s.reply(200, "PORT command successful")
		} else {
			s.reply(501, "Bad PORT argument")
		}
	case "EPRT":
		if addr, ok := parseFtpEPort(arg); ok {
			s.closePasv()
			s.active = addr
			s.reply(200, "EPRT command successful")
		} else {
			s.reply(501, "Bad EPRT argument")
		}
	case "LIST", "NLST", "MLSD":
		s.list(cmd, arg)
	case "SIZE":
		full, _, err := s.resolve(arg)
		if err != nil {
			s.reply(550, "Failed to get file size")
			return false
		}
		st, serr := os.Stat(full)
		if serr != nil || st.IsDir() {
			s.reply(550, "Failed to get file size")
			return false
		}
		s.reply(213, strconv.FormatInt(st.Size(), 10))
	case "MDTM":
		full, _, err := s.resolve(arg)
		if err != nil {
			s.reply(550, "Failed to get modification time")
			return false
		}
		st, serr := os.Stat(full)
		if serr != nil {
			s.reply(550, "Failed to get modification time")
			return false
		}
		s.reply(213, st.ModTime().UTC().Format("20060102150405"))
	case "REST":
		if n, err := strconv.ParseInt(arg, 10, 64); err == nil && n >= 0 {
			s.rest = n
			s.reply(350, "Restart position accepted")
		} else {
			s.reply(501, "Bad REST argument")
		}
	case "RETR":
		s.retr(arg)
	case "STOR":
		s.stor(arg)
	case "DELE":
		full, _, err := s.resolve(arg)
		if err != nil {
			s.reply(550, "Failed to delete file")
			return false
		}
		if rerr := os.Remove(full); rerr != nil {
			s.reply(550, "Failed to delete file: "+rerr.Error())
			return false
		}
		s.m.addLog(s.r, "info", fmt.Sprintf("FTP 删除文件: %s", arg))
		s.reply(250, "Delete operation successful")
	case "MKD", "XMKD":
		full, virt, err := s.resolve(arg)
		if err != nil {
			s.reply(550, "Failed to create directory")
			return false
		}
		if merr := os.Mkdir(full, 0o755); merr != nil {
			s.reply(550, "Failed to create directory: "+merr.Error())
			return false
		}
		s.m.addLog(s.r, "info", fmt.Sprintf("FTP 新建目录: %s", virt))
		s.reply(257, fmt.Sprintf("\"%s\" created", virt))
	case "RMD", "XRMD":
		full, _, err := s.resolve(arg)
		if err != nil {
			s.reply(550, "Failed to remove directory")
			return false
		}
		if rerr := os.Remove(full); rerr != nil {
			s.reply(550, "Failed to remove directory: "+rerr.Error())
			return false
		}
		s.reply(250, "Remove directory operation successful")
	case "RNFR":
		full, _, err := s.resolve(arg)
		if err != nil {
			s.reply(550, "Failed to locate file")
			return false
		}
		if _, serr := os.Stat(full); serr != nil {
			s.reply(550, "Failed to locate file")
			return false
		}
		s.rnFrom = full
		s.reply(350, "Ready for RNTO")
	case "RNTO":
		if s.rnFrom == "" {
			s.reply(503, "RNFR required first")
			return false
		}
		full, _, err := s.resolve(arg)
		if err != nil {
			s.reply(550, "Failed to rename file")
			return false
		}
		if rerr := os.Rename(s.rnFrom, full); rerr != nil {
			s.reply(550, "Failed to rename file: "+rerr.Error())
			return false
		}
		s.m.addLog(s.r, "info", fmt.Sprintf("FTP 重命名: %s -> %s", filepath.Base(s.rnFrom), arg))
		s.rnFrom = ""
		s.reply(250, "Rename successful")
	case "STAT":
		s.reply(211, "TermLink FTP Server status")
	case "ABOR":
		s.reply(226, "Closing data connection")
	default:
		s.reply(502, "Command not implemented")
	}
	return false
}

// enterPassive 进入被动模式: 在控制连接本地 IP 上监听临时端口。
func (s *ftpSession) enterPassive(extended bool) {
	s.closePasv()
	localIP := "127.0.0.1"
	if ta, ok := s.conn.LocalAddr().(*net.TCPAddr); ok && len(ta.IP) == 4 {
		localIP = ta.IP.String()
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(localIP, "0"))
	if err != nil {
		s.reply(425, "Cannot open passive connection")
		return
	}
	s.pasv = ln
	tcpAddr := ln.Addr().(*net.TCPAddr)
	if extended {
		s.reply(229, fmt.Sprintf("Entering Extended Passive Mode (|||%d|)", tcpAddr.Port))
		return
	}
	ip := tcpAddr.IP.To4()
	if ip == nil {
		ip = net.IPv4(127, 0, 0, 1)
	}
	s.reply(227, fmt.Sprintf("Entering Passive Mode (%d,%d,%d,%d,%d,%d)",
		ip[0], ip[1], ip[2], ip[3], tcpAddr.Port/256, tcpAddr.Port%256))
}

// parseFtpPort 解析 PORT h1,h2,h3,h4,p1,p2。
func parseFtpPort(arg string) (string, bool) {
	parts := strings.Split(arg, ",")
	if len(parts) != 6 {
		return "", false
	}
	nums := make([]int, 6)
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 || n > 255 {
			return "", false
		}
		nums[i] = n
	}
	port := nums[4]*256 + nums[5]
	if port <= 0 || port > 65535 {
		return "", false
	}
	return fmt.Sprintf("%d.%d.%d.%d:%d", nums[0], nums[1], nums[2], nums[3], port), true
}

// parseFtpEPort 解析 EPRT |af|addr|port。
func parseFtpEPort(arg string) (string, bool) {
	parts := strings.Split(strings.TrimSpace(arg), "|")
	// 形如 ["", "1", "ip", "port", ""]
	if len(parts) < 4 {
		return "", false
	}
	host := parts[2]
	port := parts[3]
	n, err := strconv.Atoi(port)
	if err != nil || n <= 0 || n > 65535 {
		return "", false
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), true
}

// openData 根据当前被动/主动模式建立数据连接。
func (s *ftpSession) openData() (net.Conn, error) {
	if s.pasv != nil {
		ln := s.pasv
		s.pasv = nil
		if tl, ok := ln.(*net.TCPListener); ok {
			_ = tl.SetDeadline(time.Now().Add(30 * time.Second))
		}
		c, err := ln.Accept()
		_ = ln.Close()
		return c, err
	}
	if s.active != "" {
		addr := s.active
		s.active = ""
		return net.DialTimeout("tcp", addr, 10*time.Second)
	}
	return nil, errors.New("no data connection")
}

// unixMode 输出 ls 风格 10 位权限串。
func unixMode(m fs.FileMode) string {
	b := []byte("----------")
	switch {
	case m.IsDir():
		b[0] = 'd'
	case m&fs.ModeSymlink != 0:
		b[0] = 'l'
	}
	const rwx = "rwxrwxrwx"
	bits := []fs.FileMode{0400, 0200, 0100, 0040, 0020, 0010, 0004, 0002, 0001}
	for i, bit := range bits {
		if m&bit != 0 {
			b[i+1] = rwx[i]
		}
	}
	return string(b)
}

// ftpListLine 生成单条 LIST 输出。
func ftpListLine(name string, st fs.FileInfo) string {
	mod := st.ModTime()
	var ts string
	if time.Since(mod) > 180*24*time.Hour {
		ts = mod.Format("Jan _2  2006")
	} else {
		ts = mod.Format("Jan _2 15:04")
	}
	return fmt.Sprintf("%s 1 ftp ftp %d %s %s\r\n", unixMode(st.Mode()), st.Size(), ts, name)
}

// list 处理 LIST/NLST/MLSD。
func (s *ftpSession) list(cmd, arg string) {
	// 过滤 -la 等选项, 取最后一个非选项参数作为路径
	target := ""
	for _, f := range strings.Fields(arg) {
		if !strings.HasPrefix(f, "-") {
			target = f
		}
	}
	full, _, err := s.resolve(target)
	if err != nil {
		s.reply(550, "Failed to list directory")
		return
	}
	st, serr := os.Stat(full)
	if serr != nil {
		s.reply(550, "Failed to list directory")
		return
	}
	// 先准备好列表内容(避免已回复 150 后再报错)
	var out strings.Builder
	if !st.IsDir() {
		out.WriteString(s.formatEntry(cmd, filepath.Base(full), st))
	} else {
		entries, rerr := os.ReadDir(full)
		if rerr != nil {
			s.reply(550, "Failed to read directory")
			return
		}
		for _, e := range entries {
			info, ierr := e.Info()
			if ierr != nil {
				continue
			}
			out.WriteString(s.formatEntry(cmd, e.Name(), info))
		}
	}
	if s.pasv == nil && s.active == "" {
		s.reply(425, "Use PASV/EPSV or PORT first")
		return
	}
	s.reply(150, "Here comes the directory listing")
	dc, derr := s.openData()
	if derr != nil {
		s.reply(425, "Cannot open data connection")
		return
	}
	_, _ = io.WriteString(dc, out.String())
	_ = dc.Close()
	s.reply(226, "Directory send OK")
}

// formatEntry 按命令生成一行列表项。
func (s *ftpSession) formatEntry(cmd, name string, info fs.FileInfo) string {
	switch cmd {
	case "NLST":
		return name + "\r\n"
	case "MLSD":
		typ := "file"
		if info.IsDir() {
			typ = "dir"
		}
		return fmt.Sprintf("type=%s;size=%d;modify=%s; %s\r\n", typ, info.Size(),
			info.ModTime().UTC().Format("20060102150405"), name)
	default:
		return ftpListLine(name, info)
	}
}

// retr 下载文件。
func (s *ftpSession) retr(arg string) {
	full, _, err := s.resolve(arg)
	if err != nil {
		s.reply(550, "Failed to open file")
		return
	}
	f, oerr := os.Open(full)
	if oerr != nil {
		s.reply(550, "Failed to open file: "+oerr.Error())
		return
	}
	defer f.Close()
	st, serr := f.Stat()
	if serr != nil || st.IsDir() {
		s.reply(550, "Not a regular file")
		return
	}
	if s.rest > 0 {
		if _, err = f.Seek(s.rest, io.SeekStart); err != nil {
			s.reply(550, "Failed to seek file")
			return
		}
	}
	s.rest = 0
	s.reply(150, "Opening binary mode data connection")
	dc, derr := s.openData()
	if derr != nil {
		s.reply(425, "Cannot open data connection")
		return
	}
	n, cerr := io.Copy(dc, f)
	_ = dc.Close()
	if cerr != nil {
		s.reply(426, "Connection closed; transfer aborted")
		return
	}
	s.m.addLog(s.r, "info", fmt.Sprintf("FTP 下载: %s (%d 字节)", arg, n))
	s.reply(226, "Transfer complete")
}

// stor 上传文件。
func (s *ftpSession) stor(arg string) {
	full, _, err := s.resolve(arg)
	if err != nil {
		s.reply(550, "Failed to store file")
		return
	}
	if merr := os.MkdirAll(filepath.Dir(full), 0o755); merr != nil {
		s.reply(550, "Failed to store file")
		return
	}
	f, oerr := os.Create(full)
	if oerr != nil {
		s.reply(550, "Failed to store file: "+oerr.Error())
		return
	}
	defer f.Close()
	s.reply(150, "Ok to send data")
	dc, derr := s.openData()
	if derr != nil {
		s.reply(425, "Cannot open data connection")
		return
	}
	n, cerr := io.Copy(f, dc)
	_ = dc.Close()
	if cerr != nil {
		s.reply(426, "Connection closed; transfer aborted")
		return
	}
	s.m.addLog(s.r, "info", fmt.Sprintf("FTP 上传: %s (%d 字节)", arg, n))
	s.reply(226, "Transfer complete")
}
