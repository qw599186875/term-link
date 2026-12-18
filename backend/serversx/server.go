// Package serversx 内置服务器运行时(已接入 HTTP 静态、Iperf 探针、Telnet、
// TFTP、FTP、Cron 调度、SSH/SFTP; NFS/VNC 类型待各自专用引擎接入后启用)。
package serversx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"termlink/backend/model"
)

// LogCap 每服务器保留日志条数。
const LogCap = 200

// Manager 内置服务器管理器。
type Manager struct {
	mu  sync.Mutex
	rns map[string]*runner
}

type runner struct {
	cfg    model.ServerConfig
	cancel context.CancelFunc
	done   chan struct{}
	logs   []string
	start  time.Time
}

func NewManager() *Manager { return &Manager{rns: make(map[string]*runner)} }

func (m *Manager) addLog(r *runner, level, msg string) {
	r.logs = append(r.logs, fmt.Sprintf("[%s] %s %s", time.Now().Format("15:04:05"), level, msg))
	if len(r.logs) > LogCap {
		r.logs = r.logs[len(r.logs)-LogCap:]
	}
	slog.Info("serverx", "server", r.cfg.ID, "level", level, "msg", msg)
}

// Start 启动服务器(幂等: 已运行返回错误)。
func (m *Manager) Start(cfg model.ServerConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rns[cfg.ID]; ok {
		return errors.New("服务器已在运行")
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &runner{cfg: cfg, cancel: cancel, done: make(chan struct{})}
	var err error
	switch cfg.ServerType {
	case model.ServerHTTP:
		err = m.startHTTP(ctx, r)
	case model.ServerIperf:
		err = m.startIperf(ctx, r)
	case model.ServerTelnet:
		err = m.startTelnet(ctx, r)
	case model.ServerTFTP:
		err = m.startTFTP(ctx, r)
	case model.ServerFTP:
		err = m.startFTP(ctx, r)
	case model.ServerCron:
		err = m.startCron(ctx, r)
	case model.ServerSSH:
		err = m.startSSH(ctx, r)
	default:
		err = fmt.Errorf("「%s」类型的运行时尚未接入", cfg.ServerType)
	}
	if err != nil {
		cancel()
		return err
	}
	r.start = time.Now()
	m.rns[cfg.ID] = r
	return nil
}

func hostPort(bind string, port uint16) string {
	if bind == "" {
		bind = "0.0.0.0"
	}
	return net.JoinHostPort(bind, strconv.Itoa(int(port)))
}

// ---- HTTP 静态服务器 ----

func (m *Manager) startHTTP(ctx context.Context, r *runner) error {
	root := r.cfg.HTTPRoot
	if root == "" {
		root = filepath.Join(os.TempDir(), "termlink-http-root")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	var h http.Handler
	if r.cfg.HTTPDirectoryListing {
		h = http.FileServer(http.Dir(root))
	} else {
		h = noListing(root)
	}
	if r.cfg.HTTPBasicAuthEnabled {
		h = basicAuth(h, r.cfg.HTTPBasicAuthUsername, r.cfg.HTTPBasicAuthPassword)
	}
	ln, err := net.Listen("tcp", hostPort(r.cfg.HTTPBind, r.cfg.Port))
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go func() {
		defer close(r.done)
		m.addLog(r, "info", fmt.Sprintf("HTTP 服务启动: http://%s 根目录 %s", ln.Addr(), root))
		err := srv.Serve(ln)
		if ctx.Err() == nil && err != nil && !strings.Contains(err.Error(), "closed") {
			m.addLog(r, "error", err.Error())
		}
	}()
	return nil
}

func noListing(root string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p := filepath.Join(root, filepath.Clean("/"+req.URL.Path))
		if st, err := os.Stat(p); err != nil {
			http.NotFound(w, req)
			return
		} else if st.IsDir() {
			http.Error(w, "Directory listing disabled", http.StatusForbidden)
			return
		}
		http.ServeFile(w, req, p)
	})
}

func basicAuth(next http.Handler, user, pass string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		u, p, ok := req.BasicAuth()
		if !ok || u != user || p != pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="termlink"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, req)
	})
}

// ---- Iperf 探针(TCP 吞吐测试服务器) ----

func (m *Manager) startIperf(ctx context.Context, r *runner) error {
	ln, err := net.Listen("tcp", hostPort(r.cfg.HTTPBind, r.cfg.Port))
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	go func() {
		defer close(r.done)
		m.addLog(r, "info", fmt.Sprintf("Iperf 监听: tcp://%s", ln.Addr()))
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				start := time.Now()
				var n int64
				buf := make([]byte, 64*1024)
				for {
					k, rerr := c.Read(buf)
					if k > 0 {
						n += int64(k)
					}
					if rerr != nil {
						break
					}
				}
				secs := time.Since(start).Seconds()
				if secs > 0 {
					m.addLog(r, "info", fmt.Sprintf("连接 %s 收包 %.2f MB, 平均 %.1f Mbps",
						c.RemoteAddr(), float64(n)/1024/1024, float64(n)*8/secs/1e6))
				}
			}(conn)
		}
	}()
	return nil
}

// ---- Telnet 简易服务器(调试用: banner + echo/date/help) ----

func (m *Manager) startTelnet(ctx context.Context, r *runner) error {
	ln, err := net.Listen("tcp", hostPort(r.cfg.HTTPBind, r.cfg.Port))
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	go func() {
		defer close(r.done)
		m.addLog(r, "info", fmt.Sprintf("Telnet 监听: %s", ln.Addr()))
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = fmt.Fprint(c, "TermLink Telnet 调试服务 (help/date/time/echo xxx)\r\n> ")
				buf := make([]byte, 256)
				for {
					n, err := c.Read(buf)
					if err != nil || n <= 0 {
						return
					}
					line := strings.TrimSpace(string(buf[:n]))
					switch {
					case strings.HasPrefix(line, "help"):
						_, _ = fmt.Fprint(c, "date | time | echo <txt>\r\n")
					case strings.HasPrefix(line, "echo "):
						_, _ = fmt.Fprintf(c, "%s\r\n", strings.TrimPrefix(line, "echo "))
					case line == "date" || line == "time":
						_, _ = fmt.Fprintf(c, "%s\r\n", time.Now().Format(time.RFC3339))
					default:
						_, _ = fmt.Fprint(c, "未知命令 (help)\r\n")
					}
					_, _ = fmt.Fprint(c, "> ")
				}
			}(conn)
		}
	}()
	return nil
}

// Stop 停止服务器。
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	r, ok := m.rns[id]
	if ok {
		delete(m.rns, id)
	}
	m.mu.Unlock()
	if !ok {
		return errors.New("服务器未运行")
	}
	r.cancel()
	<-r.done
	return nil
}

// IsRunning 查询运行状态。
func (m *Manager) IsRunning(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rns[id]
	return ok
}

// RunningIDs 运行中的服务器 id。
func (m *Manager) RunningIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.rns))
	for id := range m.rns {
		out = append(out, id)
	}
	return out
}

// Logs 返回服务器近期日志。
func (m *Manager) Logs(id string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rns[id]
	if !ok {
		return nil
	}
	return append([]string(nil), r.logs...)
}
