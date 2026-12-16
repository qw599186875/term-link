package app

import (
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseIPScanTarget(t *testing.T) {
	ips, err := parseIPScanTarget("192.168.1.10")
	if err != nil || len(ips) != 1 || ips[0].String() != "192.168.1.10" {
		t.Fatalf("单 IP 解析错误: %v %v", ips, err)
	}
	ips, err = parseIPScanTarget("192.168.1.0/30")
	if err != nil || len(ips) != 4 || ips[0].String() != "192.168.1.0" || ips[3].String() != "192.168.1.3" {
		t.Fatalf("CIDR /30 解析错误: %v %v", ips, err)
	}
	ips, err = parseIPScanTarget("192.168.1.10-12")
	if err != nil || len(ips) != 3 || ips[0].String() != "192.168.1.10" || ips[2].String() != "192.168.1.12" {
		t.Fatalf("简写范围解析错误: %v %v", ips, err)
	}
	ips, err = parseIPScanTarget("10.0.0.1-10.0.0.3")
	if err != nil || len(ips) != 3 || ips[2].String() != "10.0.0.3" {
		t.Fatalf("完整范围解析错误: %v %v", ips, err)
	}
	if _, err := parseIPScanTarget(""); err == nil {
		t.Fatal("空目标应报错")
	}
	if _, err := parseIPScanTarget("192.168.1.0/8"); err == nil {
		t.Fatal("过大网段应报错")
	}
	if _, err := parseIPScanTarget("192.168.1.10-5"); err == nil {
		t.Fatal("倒序范围应报错")
	}
	if _, err := parseIPScanTarget("bad-target"); err == nil {
		t.Fatal("非法目标应报错")
	}
	if _, err := parseIPScanTarget("2001:db8::/32"); err == nil {
		t.Fatal("IPv6 CIDR 当前不支持应报错")
	}
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestNetPortScanAndIPScan(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	a := &App{}
	out, err := a.NetPortScan("127.0.0.1", port, port)
	if err != nil {
		t.Fatalf("端口扫描失败: %v", err)
	}
	if !strings.Contains(out, strconv.Itoa(port)+"/tcp") {
		t.Fatalf("端口扫描未发现监听端口 %d: %s", port, out)
	}

	out, err = a.NetIpScan("127.0.0.1/32", port)
	if err != nil {
		t.Fatalf("IP 扫描失败: %v", err)
	}
	if !strings.Contains(out, "127.0.0.1:"+strconv.Itoa(port)) {
		t.Fatalf("IP 扫描未发现活跃主机: %s", out)
	}

	if _, err := a.NetPortScan("", 1, 10); err == nil {
		t.Fatal("空主机应报错")
	}
	if _, err := a.NetPortScan("127.0.0.1", 100, 50); err == nil {
		t.Fatal("非法端口范围应报错")
	}
	if _, err := a.NetPortScan("127.0.0.1", 1, 5000); err == nil {
		t.Fatal("超过最大端口数应报错")
	}
	if _, err := a.NetIpScan("127.0.0.1", 70000); err == nil {
		t.Fatal("非法端口应报错")
	}
}

func TestNetPortForward(t *testing.T) {
	// 目标回显服务
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	targetPort := echoLn.Addr().(*net.TCPAddr).Port
	localPort := freeTCPPort(t)

	a := &App{}
	if _, err := a.NetPortForwardStart("127.0.0.1", 0, "127.0.0.1", targetPort); err == nil {
		t.Fatal("非法本地端口应报错")
	}
	if _, err := a.NetPortForwardStart("127.0.0.1", localPort, "", targetPort); err == nil {
		t.Fatal("空目标主机应报错")
	}
	st, err := a.NetPortForwardStart("127.0.0.1", localPort, "127.0.0.1", targetPort)
	if err != nil {
		t.Fatalf("启动转发失败: %v", err)
	}
	if !st.Running || st.ID == "" {
		t.Fatalf("转发状态异常: %+v", st)
	}
	list := a.NetPortForwardList()
	if len(list) != 1 {
		t.Fatalf("转发列表数量错误: %+v", list)
	}
	// 通过转发收发数据
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(localPort), 2*time.Second)
	if err != nil {
		t.Fatalf("连接转发端口失败: %v", err)
	}
	msg := []byte("hello-forward")
	if _, err := conn.Write(msg); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != string(msg) {
		t.Fatalf("转发回显失败: %q err=%v", buf, err)
	}
	_ = conn.Close()

	if err := a.NetPortForwardStop(st.ID); err != nil {
		t.Fatalf("停止转发失败: %v", err)
	}
	if got := a.NetPortForwardList(); len(got) != 0 {
		t.Fatalf("停止后列表应为空: %+v", got)
	}
	if err := a.NetPortForwardStop(st.ID); err == nil {
		t.Fatal("重复停止应报错")
	}
	// 停止后端口应释放, 可再次监听
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(localPort))
	if err != nil {
		t.Fatalf("停止后本地端口未释放: %v", err)
	}
	_ = ln.Close()
}
