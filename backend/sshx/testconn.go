package sshx

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
)

// TestConnection 同步执行一次“仅验证连通性”的 SSH 探测:
// 依次完成 TCP/跳板拨号、SSH 握手与认证、主机密钥记录、执行一条测试命令。
// 不注册连接、不打开交互 shell、不发 ssh-status 事件, 返回逐步报告供界面展示。
func (m *ConnManager) TestConnection(req ConnectRequest) (*model.TestConnReport, error) {
	rep := &model.TestConnReport{}
	addr := net.JoinHostPort(req.Host, strconv.Itoa(req.Port))
	timeout := reqTimeout(req)

	// 1) TCP 连接(有跳板时经最内层跳板会话拨号; 多级链由 resolver 逐级自动连接)
	start := time.Now()
	var raw net.Conn
	var err error
	if proxyID := innermostProxy(req); proxyID != "" {
		proxy, resolveErr := m.resolveProxyClient(proxyID)
		if resolveErr != nil {
			rep.Steps = append(rep.Steps, testStep("跳板会话", false, fmt.Sprintf("代理会话 %s 不可用: %v", proxyID, resolveErr), time.Since(start)))
			return rep, nil
		}
		raw, err = proxy.Dial("tcp", addr)
		if err != nil {
			rep.Steps = append(rep.Steps, testStep("经跳板连接 "+addr, false, err.Error(), time.Since(start)))
			return rep, nil
		}
		detail := "已建立 TCP 通道"
		if chain := ProxyChainOf(req); len(chain) > 1 {
			detail = fmt.Sprintf("经 %d 级代理(%s)已建立 TCP 通道", len(chain), strings.Join(chain, " → "))
		}
		rep.Steps = append(rep.Steps, testStep("经跳板连接 "+addr, true, detail, time.Since(start)))
	} else {
		raw, err = net.DialTimeout("tcp", addr, timeout)
		if err != nil {
			rep.Steps = append(rep.Steps, testStep("TCP 连接 "+addr, false, err.Error(), time.Since(start)))
			return rep, nil
		}
		rep.Steps = append(rep.Steps, testStep("TCP 连接 "+addr, true, raw.RemoteAddr().String(), time.Since(start)))
	}
	defer raw.Close()

	// 2) SSH 握手 + 认证(捕获主机密钥供展示)
	start = time.Now()
	clientVersion := req.ClientVersion
	if clientVersion == "" {
		clientVersion = "SSH-2.0-TermLink_0.1"
	}
	var hostKey ssh.PublicKey
	auth, err := m.authMethodsWith(req, func(_, _ string, _ []string, _ []bool) ([]string, error) {
		return nil, errors.New("测试模式不支持交互式认证, 请直接连接完成认证")
	})
	if err != nil {
		rep.Steps = append(rep.Steps, testStep("认证配置", false, err.Error(), time.Since(start)))
		return rep, nil
	}
	cfg := &ssh.ClientConfig{
		User:          req.Username,
		Auth:          auth,
		Timeout:       timeout,
		ClientVersion: clientVersion,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			hostKey = key
			return nil
		},
	}
	_ = raw.SetDeadline(time.Now().Add(timeout))
	conn, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
	if err != nil {
		rep.Steps = append(rep.Steps, testStep("SSH 握手与认证", false, err.Error(), time.Since(start)))
		fillHostKey(rep, hostKey)
		return rep, nil
	}
	_ = raw.SetDeadline(time.Time{})
	client := ssh.NewClient(conn, chans, reqs)
	defer client.Close()

	rep.ServerVersion = string(conn.ServerVersion())
	rep.ClientVersion = clientVersion
	fillHostKey(rep, hostKey)
	rep.Steps = append(rep.Steps, testStep("SSH 握手与认证",
		true, "服务端: "+rep.ServerVersion+" / 客户端: "+clientVersion, time.Since(start)))
	rep.Steps = append(rep.Steps, testStep("主机密钥", true,
		rep.HostKeyType+" "+rep.HostKeyFingerprint+" (测试模式不写入 known_hosts)", 0))

	// 3) 执行一条无副作用命令, 验证会话通道与服务端 shell 可用
	start = time.Now()
	sess, err := client.NewSession()
	if err != nil {
		rep.Steps = append(rep.Steps, testStep("执行测试命令", false, err.Error(), time.Since(start)))
		return rep, nil
	}
	defer sess.Close()
	out, err := sess.CombinedOutput("echo termlink-ok")
	if err != nil {
		rep.Steps = append(rep.Steps, testStep("执行测试命令", false, err.Error(), time.Since(start)))
		return rep, nil
	}
	ok := strings.Contains(string(out), "termlink-ok")
	detail := strings.TrimSpace(string(out))
	if !ok && detail == "" {
		detail = "命令无输出"
	}
	rep.Steps = append(rep.Steps, testStep("执行测试命令", ok, detail, time.Since(start)))

	rep.OK = true
	for _, s := range rep.Steps {
		if !s.OK {
			rep.OK = false
			break
		}
	}
	return rep, nil
}

func fillHostKey(r *model.TestConnReport, key ssh.PublicKey) {
	if key == nil {
		return
	}
	r.HostKeyType = key.Type()
	r.HostKeyFingerprint = ssh.FingerprintSHA256(key)
}

func testStep(name string, ok bool, detail string, d time.Duration) model.TestConnStep {
	return model.TestConnStep{Name: name, OK: ok, Detail: detail, DurationMs: d.Milliseconds()}
}
