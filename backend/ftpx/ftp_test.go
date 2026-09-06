package ftpx

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeFTPServer 极简内存 FTP 服务器(单控制连接, 顺序执行) 供引擎测试。
type fakeFTPServer struct {
	ln      net.Listener
	dataLn  net.Listener
	cwd     string
	files   map[string]string // path -> content
	dirs    map[string]bool
	rnfr    string
	wg      sync.WaitGroup
}

func newFakeServer(t *testing.T, files map[string]string, dirs []string) *fakeFTPServer {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeFTPServer{ln: ln, cwd: "/", files: files, dirs: map[string]bool{"/": true}}
	for _, d := range dirs {
		s.dirs[d] = true
	}
	s.wg.Add(1)
	go s.serve()
	return s
}

func (s *fakeFTPServer) addr() string { return s.ln.Addr().String() }
func (s *fakeFTPServer) close() {
	_ = s.ln.Close()
	if s.dataLn != nil {
		_ = s.dataLn.Close()
	}
	s.wg.Wait()
}

func (s *fakeFTPServer) serve() {
	defer s.wg.Done()
	conn, err := s.ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	rd := bufio.NewReader(conn)
	fmt.Fprint(conn, "220 test ready\r\n")
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return
		}
		raw := strings.TrimRight(line, "\r\n")
		parts := strings.SplitN(raw, " ", 2)
		op := strings.ToUpper(parts[0])
		arg := ""
		if len(parts) > 1 {
			arg = parts[1]
		}
		switch op {
		case "USER":
			fmt.Fprint(conn, "331 ok\r\n")
		case "PASS":
			fmt.Fprint(conn, "230 ok\r\n")
		case "TYPE":
			fmt.Fprint(conn, "200 ok\r\n")
		case "PWD":
			fmt.Fprintf(conn, "257 \"%s\"\r\n", s.cwd)
		case "CWD":
			if s.dirs[arg] {
				s.cwd = arg
				fmt.Fprint(conn, "250 ok\r\n")
			} else {
				fmt.Fprintf(conn, "550 missing: %s\r\n", arg)
			}
		case "PASV":
			s.dataLn, _ = net.Listen("tcp", "127.0.0.1:0")
			_, p, _ := net.SplitHostPort(s.dataLn.Addr().String())
			po, _ := strconv.Atoi(p)
			hi, lo := po/256, po%256
			fmt.Fprintf(conn, "227 Entering Passive Mode (127,0,0,1,%d,%d)\r\n", hi, lo)
		case "LIST":
			fmt.Fprint(conn, "150 data\r\n")
			dc, err := s.dataLn.Accept()
			if err == nil {
				lines := []string{}
				if arg == "/" || arg == s.cwd {
					for path := range s.files {
						name := strings.TrimPrefix(path, "/")
						lines = append(lines, "-rw-r--r-- 1 user group 15 Jan 01 00:00 "+name)
					}
					for d := range s.dirs {
						if d == "/" {
							continue
						}
						lines = append(lines, "drwxr-xr-x 1 user group 0 Jan 01 00:00 "+strings.TrimPrefix(d, "/"))
					}
				}
				fmt.Fprintln(dc, strings.Join(lines, "\r\n"))
				dc.Close()
			}
			fmt.Fprint(conn, "226 done\r\n")
		case "MKD":
			s.dirs[arg] = true
			fmt.Fprintf(conn, "257 created\r\n")
		case "DELE", "RMD":
			if op == "DELE" {
				delete(s.files, arg)
			} else {
				delete(s.dirs, arg)
			}
			fmt.Fprint(conn, "250 ok\r\n")
		case "RNFR":
			s.rnfr = arg
			fmt.Fprint(conn, "350 ok\r\n")
		case "RNTO":
			if _, ok := s.files[s.rnfr]; ok {
				s.files[arg] = s.files[s.rnfr]
				delete(s.files, s.rnfr)
			}
			fmt.Fprint(conn, "250 ok\r\n")
		case "RETR":
			content := s.files[arg]
			fmt.Fprint(conn, "150 data\r\n")
			dc, err := s.dataLn.Accept()
			if err == nil {
				_, _ = io.Copy(dc, strings.NewReader(content))
				dc.Close()
			}
			fmt.Fprint(conn, "226 done\r\n")
		case "STOR":
			fmt.Fprint(conn, "150 data\r\n")
			dc, err := s.dataLn.Accept()
			if err == nil {
				b, _ := io.ReadAll(dc)
				s.files[arg] = string(b)
				dc.Close()
			}
			fmt.Fprint(conn, "226 done\r\n")
		case "QUIT":
			fmt.Fprint(conn, "221 bye\r\n")
			return
		default:
			fmt.Fprint(conn, "502 unknown\r\n")
		}
	}
}

func TestFtpLifecycle(t *testing.T) {
	srv := newFakeServer(t, map[string]string{"/readme.txt": "hello ftp"}, []string{"/docs"})
	defer srv.close()

	m := NewManager()
	connID := "pane-1"
	host, port, _ := net.SplitHostPort(srv.addr())
	p, _ := strconv.Atoi(port)
	if err := m.Connect(connID, ConnectRequest{Host: host, Port: p, Username: "u", Password: "p"}); err != nil {
		t.Fatal(err)
	}
	defer m.Disconnect(connID)

	c, err := m.get(connID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Pwd() != "/" {
		t.Fatalf("cwd=%q", c.Pwd())
	}
	list, err := c.List("/")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list len=%d want 2: %+v", len(list), list)
	}
	if !list[0].IsDir && !list[1].IsDir {
		t.Fatalf("应含一个目录: %+v", list)
	}
	if err := c.Mkdir("/newdir"); err != nil {
		t.Fatal(err)
	}
	if err := c.Cwd("/docs"); err != nil {
		t.Fatal(err)
	}
	if c.Pwd() != "/docs" {
		t.Fatalf("cwd=%q", c.Pwd())
	}
	if err := c.Cwd("/"); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename("/readme.txt", "/renamed.txt"); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove("/newdir", true); err != nil {
		t.Fatal(err)
	}

	// 下载
	dir := t.TempDir()
	dl := filepath.Join(dir, "out.txt")
	if err := c.Download("/renamed.txt", dl); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dl); string(b) != "hello ftp" {
		t.Fatalf("download=%q", b)
	}

	// 上传
	up := filepath.Join(dir, "up.bin")
	_ = os.WriteFile(up, []byte("upload content"), 0o644)
	if err := c.Upload(up, "/uploaded.bin"); err != nil {
		t.Fatal(err)
	}
	if srv.files["/uploaded.bin"] != "upload content" {
		t.Fatalf("server file=%q", srv.files["/uploaded.bin"])
	}
}
