package app

import (
	"errors"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"termlink/backend/model"
)

const (
	maxScanPorts = 4096
	maxScanHosts = 4096
	scanWorkers  = 128
	scanDialTO   = 450 * time.Millisecond
)

// probeTCP 尝试 TCP 连接, 成功返回耗时与 nil。
func probeTCP(addr string, timeout time.Duration) (bool, time.Duration) {
	start := time.Now()
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false, time.Since(start)
	}
	_ = conn.Close()
	return true, time.Since(start)
}

// NetPortScan 并发扫描目标主机指定端口范围(最大 4096 个端口)。
func (a *App) NetPortScan(host string, startPort, endPort int) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errNoHost
	}
	host = strings.Trim(host, "[]")
	if startPort < 1 || endPort > 65535 || startPort > endPort {
		return "", errors.New("端口范围需在 1-65535 之间且起始端口不大于结束端口")
	}
	if endPort-startPort+1 > maxScanPorts {
		return "", errors.New("单次扫描端口过多(最多 " + strconv.Itoa(maxScanPorts) + " 个)")
	}
	start := time.Now()
	sem := make(chan struct{}, scanWorkers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	open := []int{}
	for p := startPort; p <= endPort; p++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(port int) {
			defer wg.Done()
			defer func() { <-sem }()
			addr := net.JoinHostPort(host, strconv.Itoa(port))
			if ok, _ := probeTCP(addr, scanDialTO); ok {
				mu.Lock()
				open = append(open, port)
				mu.Unlock()
			}
		}(p)
	}
	wg.Wait()
	sort.Ints(open)
	var b strings.Builder
	b.WriteString("端口扫描: " + host + "\n")
	b.WriteString("范围: " + strconv.Itoa(startPort) + "-" + strconv.Itoa(endPort) + " (" + strconv.Itoa(endPort-startPort+1) + " 个)\n")
	b.WriteString("耗时: " + strconv.FormatInt(time.Since(start).Milliseconds(), 10) + " ms\n\n")
	if len(open) == 0 {
		b.WriteString("未发现开放端口")
	} else {
		b.WriteString("开放端口 (" + strconv.Itoa(len(open)) + "):\n")
		for _, p := range open {
			b.WriteString("  " + strconv.Itoa(p) + "/tcp\n")
		}
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// parseIPScanTarget 解析单个 IP、CIDR 或 a.b.c.d-e.f.g.h 范围, 返回 IP 列表(按数值排序)。
func parseIPScanTarget(target string) ([]net.IP, error) {
	t := strings.TrimSpace(target)
	if t == "" {
		return nil, errors.New("请输入要扫描的 IP / CIDR / 范围(如 192.168.1.0/24)")
	}
	if strings.Contains(t, "/") {
		ip, ipNet, err := net.ParseCIDR(t)
		if err != nil || ip.To4() == nil {
			return nil, errors.New("CIDR 格式不正确(仅支持 IPv4, 如 192.168.1.0/24)")
		}
		if ones, bits := ipNet.Mask.Size(); bits-ones > 12 { // 超过 /20 限制: 主机数 > 4096
			return nil, errors.New("网段过大(最多支持 /20, 即 4096 个地址)")
		}
		var out []net.IP
		for ip := ip.Mask(ipNet.Mask); ipNet.Contains(ip); incIP(ip) {
			out = append(out, append(net.IP(nil), ip...))
			if len(out) > maxScanHosts {
				return nil, errors.New("地址数量超过上限 " + strconv.Itoa(maxScanHosts))
			}
		}
		return out, nil
	}
	if strings.Contains(t, "-") {
		parts := strings.SplitN(t, "-", 2)
		startIP := net.ParseIP(strings.TrimSpace(parts[0])).To4()
		endRaw := strings.TrimSpace(parts[1])
		var endIP net.IP
		if strings.Contains(endRaw, ".") {
			endIP = net.ParseIP(endRaw).To4()
		} else {
			// 支持 192.168.1.10-20 简写末段
			v, err := strconv.Atoi(endRaw)
			if err != nil || startIP == nil || v < 0 || v > 255 {
				return nil, errors.New("IP 范围格式不正确(示例 192.168.1.10-192.168.1.20 或 192.168.1.10-20)")
			}
			endIP = net.IPv4(startIP[0], startIP[1], startIP[2], byte(v)).To4()
		}
		if startIP == nil || endIP == nil {
			return nil, errors.New("IP 范围格式不正确")
		}
		s := ipToUint(startIP)
		e := ipToUint(endIP)
		if e < s {
			return nil, errors.New("范围结束 IP 不能小于起始 IP")
		}
		if int(e-s)+1 > maxScanHosts {
			return nil, errors.New("地址数量超过上限 " + strconv.Itoa(maxScanHosts))
		}
		out := make([]net.IP, 0, e-s+1)
		for v := s; v <= e; v++ {
			out = append(out, uintToIP(v))
		}
		return out, nil
	}
	ip := net.ParseIP(t).To4()
	if ip == nil {
		return nil, errors.New("IP 地址格式不正确")
	}
	return []net.IP{ip}, nil
}

func incIP(ip net.IP) {
	for j := len(ip) - 1; j >= 0; j-- {
		ip[j]++
		if ip[j] > 0 {
			break
		}
	}
}
func ipToUint(ip net.IP) uint32 {
	return uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3])
}
func uintToIP(v uint32) net.IP {
	return net.IPv4(byte(v>>24), byte(v>>16), byte(v>>8), byte(v)).To4()
}

// NetIpScan 对目标 CIDR/范围并发探测指定端口(默认 80), 输出活跃主机列表。
func (a *App) NetIpScan(target string, port int) (string, error) {
	ips, err := parseIPScanTarget(target)
	if err != nil {
		return "", err
	}
	if port <= 0 {
		port = 80
	}
	if port < 1 || port > 65535 {
		return "", errors.New("端口需在 1-65535 之间")
	}
	start := time.Now()
	sem := make(chan struct{}, scanWorkers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	active := []string{}
	for _, ip := range ips {
		wg.Add(1)
		sem <- struct{}{}
		go func(addrIP net.IP) {
			defer wg.Done()
			defer func() { <-sem }()
			host := addrIP.String()
			ok, _ := probeTCP(net.JoinHostPort(host, strconv.Itoa(port)), scanDialTO)
			if ok {
				mu.Lock()
				active = append(active, host)
				mu.Unlock()
			}
		}(ip)
	}
	wg.Wait()
	sort.Slice(active, func(i, j int) bool {
		a, b := net.ParseIP(active[i]).To4(), net.ParseIP(active[j]).To4()
		return ipToUint(a) < ipToUint(b)
	})
	var b strings.Builder
	b.WriteString("IP 扫描: " + strings.TrimSpace(target) + " (端口 " + strconv.Itoa(port) + ")\n")
	b.WriteString("扫描地址: " + strconv.Itoa(len(ips)) + " 个, 耗时: " + strconv.FormatInt(time.Since(start).Milliseconds(), 10) + " ms\n\n")
	if len(active) == 0 {
		b.WriteString("未发现活跃主机")
	} else {
		b.WriteString("活跃主机 (" + strconv.Itoa(len(active)) + "):\n")
		for _, ip := range active {
			b.WriteString("  " + ip + ":" + strconv.Itoa(port) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// ---- 本机端口转发 ----

type forwardEntry struct {
	id      string
	local   string
	target  string
	ln      net.Listener
	conns   int64
	mu      sync.Mutex
	clients map[net.Conn]struct{}
	err     string
	closed  bool
}

func (e *forwardEntry) close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	_ = e.ln.Close()
	for c := range e.clients {
		_ = c.Close()
	}
	e.mu.Unlock()
}

type netForwardManager struct {
	mu    sync.Mutex
	items map[string]*forwardEntry
	seq   int
}

func newNetForwardManager() *netForwardManager {
	return &netForwardManager{items: map[string]*forwardEntry{}}
}

// NetPortForwardStart 启动本机 TCP 端口转发(监听本地地址并转发到目标地址)。
func (a *App) NetPortForwardStart(localHost string, localPort int, targetHost string, targetPort int) (model.NetPortForwardStatus, error) {
	if localPort < 1 || localPort > 65535 || targetPort < 1 || targetPort > 65535 {
		return model.NetPortForwardStatus{}, errors.New("端口需在 1-65535 之间")
	}
	targetHost = strings.TrimSpace(targetHost)
	if targetHost == "" {
		return model.NetPortForwardStatus{}, errNoHost
	}
	localHost = strings.TrimSpace(localHost)
	if localHost == "" {
		localHost = "127.0.0.1"
	}
	if a.forwards == nil {
		a.forwards = newNetForwardManager()
	}
	localAddr := net.JoinHostPort(localHost, strconv.Itoa(localPort))
	targetAddr := net.JoinHostPort(targetHost, strconv.Itoa(targetPort))
	ln, err := net.Listen("tcp", localAddr)
	if err != nil {
		return model.NetPortForwardStatus{}, err
	}
	m := a.forwards
	m.mu.Lock()
	m.seq++
	e := &forwardEntry{
		id: "fwd-" + strconv.Itoa(m.seq), local: localAddr, target: targetAddr,
		ln: ln, clients: map[net.Conn]struct{}{},
	}
	m.items[e.id] = e
	m.mu.Unlock()
	go a.acceptForward(e)
	return forwardStatus(e), nil
}

func forwardStatus(e *forwardEntry) model.NetPortForwardStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return model.NetPortForwardStatus{
		ID: e.id, LocalAddr: e.local, TargetAddr: e.target,
		Running: !e.closed, Conns: int(atomic.LoadInt64(&e.conns)), Error: e.err,
	}
}

func (a *App) acceptForward(e *forwardEntry) {
	for {
		c, err := e.ln.Accept()
		if err != nil {
			return
		}
		go a.handleForwardConn(e, c)
	}
}

func (a *App) handleForwardConn(e *forwardEntry, client net.Conn) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		_ = client.Close()
		return
	}
	e.clients[client] = struct{}{}
	e.mu.Unlock()
	atomic.AddInt64(&e.conns, 1)
	defer func() {
		atomic.AddInt64(&e.conns, -1)
		e.mu.Lock()
		delete(e.clients, client)
		e.mu.Unlock()
		_ = client.Close()
	}()
	upstream, err := net.DialTimeout("tcp", e.target, 5*time.Second)
	if err != nil {
		e.mu.Lock()
		e.err = err.Error()
		e.mu.Unlock()
		return
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		_ = upstream.Close()
		return
	}
	e.clients[upstream] = struct{}{}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.clients, upstream)
		e.mu.Unlock()
		_ = upstream.Close()
	}()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, client); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, upstream); done <- struct{}{} }()
	<-done
}

// NetPortForwardStop 停止指定转发。
func (a *App) NetPortForwardStop(id string) error {
	if a.forwards == nil {
		return errors.New("转发不存在: " + id)
	}
	a.forwards.mu.Lock()
	e, ok := a.forwards.items[id]
	if ok {
		delete(a.forwards.items, id)
	}
	a.forwards.mu.Unlock()
	if !ok {
		return errors.New("转发不存在: " + id)
	}
	e.close()
	return nil
}

// NetPortForwardList 当前运行中的转发列表。
func (a *App) NetPortForwardList() []model.NetPortForwardStatus {
	if a.forwards == nil {
		return []model.NetPortForwardStatus{}
	}
	a.forwards.mu.Lock()
	defer a.forwards.mu.Unlock()
	out := make([]model.NetPortForwardStatus, 0, len(a.forwards.items))
	for _, e := range a.forwards.items {
		out = append(out, forwardStatus(e))
	}
	return out
}
