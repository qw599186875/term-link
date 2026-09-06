// Package ftpx 提供一个最小可用的 FTP 客户端连接管理器(标准库实现,
// 无第三方依赖)。命令均为顺序执行(FTP 控制连接语义), 内部用互斥串行化。
package ftpx

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"termlink/backend/model"
)

// ConnectRequest FTP 连接参数。
type ConnectRequest struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	TimeoutSecs int    `json:"timeoutSecs"`
}

// Manager FTP 连接注册表(id = 窗格 id)。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*Client
}

func NewManager() *Manager { return &Manager{clients: make(map[string]*Client)} }

type Client struct {
	mu      sync.Mutex
	conn    net.Conn
	rd      *bufio.Reader
	host    string
	user    string
	cwd     string
	timeout time.Duration
	closed  bool
}

// Connect 建立连接并登录。
func (m *Manager) Connect(id string, req ConnectRequest) error {
	m.Disconnect(id) // 幂等清理旧连接
	timeout := time.Duration(req.TimeoutSecs) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	port := req.Port
	if port == 0 {
		port = 21
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(req.Host, strconv.Itoa(port)), timeout)
	if err != nil {
		return err
	}
	c := &Client{
		conn: conn, rd: bufio.NewReader(conn),
		host: req.Host, user: req.Username, timeout: timeout, cwd: "/",
	}
	if code, msg, err := c.readReply(); err != nil {
		conn.Close()
		return err
	} else if code >= 400 {
		conn.Close()
		return fmt.Errorf("FTP 服务器拒绝连接: %s", msg)
	}
	user := req.Username
	if user == "" {
		user = "anonymous"
	}
	if err := c.commandCheck("USER " + user); err != nil {
		conn.Close()
		return err
	}
	pass := req.Password
	if user == "anonymous" && pass == "" {
		pass = "termink@example.com"
	}
	if code, msg, err := c.command("PASS " + pass); err != nil {
		conn.Close()
		return err
	} else if code >= 400 {
		conn.Close()
		return fmt.Errorf("登录失败: %s", msg)
	}
	_ = c.commandCheck("TYPE I") // 切换二进制(失败可忽略)
	if _, msg, err := c.command("PWD"); err == nil {
		c.cwdFromPwd(msg)
	} else {
		c.cwd = "/"
	}
	m.mu.Lock()
	m.clients[id] = c
	m.mu.Unlock()
	return nil
}

func (c *Client) Disconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	if c.conn != nil {
		_ = c.conn.Close()
	}
}

func (m *Manager) Disconnect(id string) {
	m.mu.RLock()
	c, ok := m.clients[id]
	m.mu.RUnlock()
	if !ok {
		return
	}
	c.Disconnect()
	m.mu.Lock()
	delete(m.clients, id)
	m.mu.Unlock()
}

// Client 返回已连接的 FTP 客户端。
func (m *Manager) Client(id string) (*Client, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.clients[id]
	if !ok {
		return nil, errors.New("FTP 连接不存在")
	}
	return c, nil
}

func (m *Manager) get(id string) (*Client, error) {
	return m.Client(id)
}

// Active 活跃连接 id。
func (m *Manager) Active() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.clients))
	for id := range m.clients {
		out = append(out, id)
	}
	return out
}

// readReply 读取应答, 支持 1xx 续行直至以同码行结束。
func (c *Client) readReply() (int, string, error) {
	line, err := c.readLine()
	if err != nil {
		return 0, "", err
	}
	if len(line) < 3 {
		return 0, "", errors.New("FTP 应答格式错误")
	}
	code, _ := strconv.Atoi(line[:3])
	msg := line
	if len(line) > 4 && line[3] == '-' {
		for {
			line, err = c.readLine()
			if err != nil {
				return 0, "", err
			}
			if strings.HasPrefix(line, fmt.Sprintf("%03d ", code)) {
				break
			}
		}
	}
	return code, strings.TrimSpace(msg), nil
}

func (c *Client) readLine() (string, error) {
	line, err := c.rd.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func (c *Client) command(cmd string) (int, string, error) {
	if _, err := fmt.Fprintf(c.conn, "%s\r\n", cmd); err != nil {
		return 0, "", err
	}
	return c.readReply()
}

func (c *Client) commandCheck(cmd string) error {
	code, msg, err := c.command(cmd)
	if err != nil {
		return err
	}
	if code >= 400 {
		return fmt.Errorf("FTP: %s", msg)
	}
	return nil
}

func (c *Client) cwdFromPwd(msg string) {
	// 257 "/path" is current directory
	if i := strings.Index(msg, `"`); i >= 0 {
		if rest := msg[i+1:]; strings.HasSuffix(rest, `"`) || strings.Contains(rest, `" `) {
			j := strings.Index(rest, `"`)
			c.cwd = rest[:j]
			if c.cwd == "" {
				c.cwd = "/"
			}
			return
		}
	}
	c.cwd = "/"
}

func (c *Client) Pwd() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cwd == "" {
		c.cwd = "/"
	}
	return c.cwd
}

// Cwd 切换目录。
func (c *Client) Cwd(dir string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.commandCheck("CWD " + dir); err != nil {
		return err
	}
	if _, msg, err := c.command("PWD"); err == nil {
		c.cwdFromPwd(msg)
	}
	return nil
}

// dataPassive 建立被动数据连接。
func (c *Client) dataPassive() (net.Conn, error) {
	if err := c.commandCheck("TYPE I"); err != nil {
		return nil, err
	}
	code, msg, err := c.command("PASV")
	if err != nil {
		return nil, err
	}
	if code != 227 {
		return nil, fmt.Errorf("PASV 失败: %s", msg)
	}
	m := regexp.MustCompile(`\(([0-9,]+)\)`).FindStringSubmatch(msg)
	if len(m) < 2 {
		return nil, errors.New("无法解析 PASV 地址")
	}
	parts := strings.Split(m[1], ",")
	if len(parts) != 6 {
		return nil, errors.New("PASV 地址不完整")
	}
	host := strings.Join(parts[:4], ".")
	p1, _ := strconv.Atoi(parts[4])
	p2, _ := strconv.Atoi(parts[5])
	if p1 < 0 || p1 > 255 || p2 < 0 || p2 > 255 {
		return nil, errors.New("PASV 端口非法")
	}
	port := p1*256 + p2
	if host == "0.0.0.0" {
		host = c.host
	}
	return net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), c.timeout)
}

// List 列目录(Unix 风格行解析)。
func (c *Client) List(path string) ([]model.FileEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, err := c.dataPassive()
	if err != nil {
		return nil, err
	}
	defer data.Close()
	target := path
	if target == "" {
		target = c.cwd
	}
	if err := c.commandCheck("LIST " + target); err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(data)
	if err != nil {
		return nil, err
	}
	if _, _, err := c.readReply(); err != nil {
		return nil, err
	}
	return parseList(string(raw), target)
}

func parseList(raw, dir string) ([]model.FileEntry, error) {
	lines := strings.Split(strings.TrimRight(raw, "\r\n"), "\n")
	out := make([]model.FileEntry, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "total") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 8 {
			// 简单 NLST 风格: 仅名称
			out = append(out, model.FileEntry{Name: line, Path: joinRemote(dir, line)})
			continue
		}
		perm := f[0]
		name := strings.Join(f[8:], " ")
		if i := strings.Index(name, " -> "); i >= 0 {
			name = name[:i]
		}
		isDir := strings.HasPrefix(perm, "d")
		sz, _ := strconv.ParseUint(f[4], 10, 64)
		mtime := strings.Join(f[5:8], " ")
		out = append(out, model.FileEntry{
			Name:        name,
			Path:        joinRemote(dir, name),
			IsDir:       isDir,
			Size:        sz,
			Permissions: perm,
			Modified:    mtime,
		})
	}
	if out == nil {
		out = []model.FileEntry{}
	}
	return out, nil
}

func joinRemote(dir, name string) string {
	if dir == "" || dir == "/" {
		return "/" + name
	}
	return strings.TrimRight(dir, "/") + "/" + name
}

func (c *Client) Mkdir(path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.commandCheck("MKD " + path)
}

func (c *Client) Remove(path string, isDir bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cmd := "DELE"
	if isDir {
		cmd = "RMD"
	}
	return c.commandCheck(cmd + " " + path)
}

func (c *Client) Rename(from, to string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.commandCheck("RNFR " + from); err != nil {
		return err
	}
	return c.commandCheck("RNTO " + to)
}

// Download 下载远端文件到本地路径。
func (c *Client) Download(remotePath, localPath string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, err := c.dataPassive()
	if err != nil {
		return err
	}
	defer data.Close()
	if err := c.commandCheck("RETR " + remotePath); err != nil {
		return err
	}
	f, err := os.Create(localPath)
	if err != nil {
		return err
	}
	_, cerr := io.Copy(f, data)
	f.Close()
	if cerr != nil {
		return cerr
	}
	if _, _, err := c.readReply(); err != nil {
		return err
	}
	return nil
}

// Upload 上传本地文件到当前目录的 name。
func (c *Client) Upload(localPath, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := c.dataPassive()
	if err != nil {
		return err
	}
	defer data.Close()
	if err := c.commandCheck("STOR " + name); err != nil {
		return err
	}
	if _, err := io.Copy(data, f); err != nil {
		return err
	}
	if err := data.Close(); err != nil {
		return err
	}
	if _, _, err := c.readReply(); err != nil {
		return err
	}
	return nil
}
