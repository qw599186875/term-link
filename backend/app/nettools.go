package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

// decodeCmdOutput 将系统命令输出统一解码为 UTF-8。
// Windows 控制台程序(ping/tracert/nslookup 等)在中文系统默认输出 GBK/CP936,
// 直接按 UTF-8 返回前端会显示乱码; 这里兼容 UTF-8、UTF-16(BOM) 与 GB18030(GBK 超集)。
func decodeCmdOutput(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	// UTF-16 BOM(部分 Windows 命令或重定向输出)
	if len(b) >= 2 {
		if (b[0] == 0xFF && b[1] == 0xFE) || (b[0] == 0xFE && b[1] == 0xFF) {
			order := unicode.LittleEndian
			if b[0] == 0xFE {
				order = unicode.BigEndian
			}
			if out, err := unicode.UTF16(order, unicode.UseBOM).NewDecoder().Bytes(b); err == nil {
				return string(out)
			}
		}
	}
	if utf8.Valid(b) {
		return string(b)
	}
	// 非合法 UTF-8 且以双字节中文为主: 按 GB18030 解码(兼容 GBK/GB2312)。
	if out, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b); err == nil {
		return string(out)
	}
	return strings.ToValidUTF8(string(b), "\uFFFD")
}

func runLocalCmd(bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	start := time.Now()
	cmd := exec.CommandContext(ctx, bin, args...)
	out, err := cmd.CombinedOutput()
	text := decodeCmdOutput(out)
	if err != nil {
		msg := strings.TrimSpace(err.Error())
		if ctx.Err() == context.DeadlineExceeded {
			msg = "命令执行超时(45 秒)，已终止"
		}
		slog.Info("nettools: 本机命令结束(异常)", "bin", bin, "args", args,
			"elapsed", time.Since(start).String(), "err", msg)
		// 命令失败但已有输出(如 ping 不可达、域名不存在): 保留完整输出, 附退出提示。
		if strings.TrimSpace(text) != "" {
			return strings.TrimRight(text, "\r\n") + "\n\n[提示] " + msg, nil
		}
		return "", errors.New(msg)
	}
	slog.Info("nettools: 本机命令结束", "bin", bin, "args", args, "elapsed", time.Since(start).String())
	return text, nil
}

// NetPing 对主机执行 ping(系统自带命令)。
func (a *App) NetPing(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errNoHost
	}
	if runtime.GOOS == "windows" {
		return runLocalCmd("ping", "-n", "4", host)
	}
	return runLocalCmd("ping", "-c", "4", host)
}

// NetTraceroute 追踪到主机的路由。
func (a *App) NetTraceroute(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errNoHost
	}
	if runtime.GOOS == "windows" {
		return runLocalCmd("tracert", "-d", host)
	}
	return runLocalCmd("traceroute", "-n", host)
}

// NetNslookup 查询域名解析(系统 nslookup)。
func (a *App) NetNslookup(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errNoHost
	}
	return runLocalCmd("nslookup", host)
}

// dnsResultSection 单一记录类型的查询结果。
type dnsResultSection struct {
	Record string
	Lines  []string
	Err    error
}

// NetDNS 使用系统解析器查询指定域名记录, 支持 A/AAAA/CNAME/MX/NS/TXT/SRV/PTR/ALL。
func (a *App) NetDNS(host, recordType string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errNoHost
	}
	rt := strings.ToUpper(strings.TrimSpace(recordType))
	if rt == "" {
		rt = "A"
	}
	switch rt {
	case "A", "AAAA", "CNAME", "MX", "NS", "TXT", "SRV", "PTR", "ALL":
	default:
		return "", fmt.Errorf("不支持的 DNS 记录类型: %s", rt)
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r := net.DefaultResolver

	var types []string
	if rt == "ALL" {
		types = []string{"A", "AAAA", "CNAME", "MX", "NS", "TXT"}
	} else {
		types = []string{rt}
	}
	sections := make([]dnsResultSection, 0, len(types))
	for _, typ := range types {
		sec := queryDNS(ctx, r, host, typ)
		sections = append(sections, sec)
	}
	if len(sections) == 1 && sections[0].Err != nil {
		slog.Info("nettools: DNS 查询失败", "host", host, "type", rt, "err", sections[0].Err)
		return "", fmt.Errorf("DNS %s 查询失败: %w", rt, sections[0].Err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "DNS 查询: %s  (类型 %s)\n", host, rt)
	fmt.Fprintf(&b, "耗时: %d ms\n", time.Since(start).Milliseconds())
	for _, sec := range sections {
		fmt.Fprintf(&b, "\n[%s]\n", sec.Record)
		if sec.Err != nil {
			fmt.Fprintf(&b, "  查询失败: %v\n", sec.Err)
			continue
		}
		if len(sec.Lines) == 0 {
			b.WriteString("  (无记录)\n")
			continue
		}
		for _, line := range sec.Lines {
			fmt.Fprintf(&b, "  %s\n", line)
		}
	}
	slog.Info("nettools: DNS 查询完成", "host", host, "type", rt,
		"sections", len(sections), "elapsed", time.Since(start).String())
	return strings.TrimRight(b.String(), "\n"), nil
}

func queryDNS(ctx context.Context, r *net.Resolver, host, typ string) dnsResultSection {
	sec := dnsResultSection{Record: typ}
	switch typ {
	case "A", "AAAA":
		network := "ip4"
		if typ == "AAAA" {
			network = "ip6"
		}
		ips, err := r.LookupIP(ctx, network, host)
		if err != nil {
			sec.Err = err
			return sec
		}
		sort.Slice(ips, func(i, j int) bool { return ips[i].String() < ips[j].String() })
		for _, ip := range ips {
			sec.Lines = append(sec.Lines, ip.String())
		}
	case "CNAME":
		cname, err := r.LookupCNAME(ctx, host)
		if err != nil {
			sec.Err = err
			return sec
		}
		sec.Lines = append(sec.Lines, cname)
	case "MX":
		list, err := r.LookupMX(ctx, host)
		if err != nil {
			sec.Err = err
			return sec
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Pref != list[j].Pref {
				return list[i].Pref < list[j].Pref
			}
			return list[i].Host < list[j].Host
		})
		for _, mx := range list {
			sec.Lines = append(sec.Lines, fmt.Sprintf("%d %s", mx.Pref, mx.Host))
		}
	case "NS":
		list, err := r.LookupNS(ctx, host)
		if err != nil {
			sec.Err = err
			return sec
		}
		for _, ns := range list {
			sec.Lines = append(sec.Lines, ns.Host)
		}
		sort.Strings(sec.Lines)
	case "TXT":
		list, err := r.LookupTXT(ctx, host)
		if err != nil {
			sec.Err = err
			return sec
		}
		for _, txt := range list {
			sec.Lines = append(sec.Lines, txt)
		}
	case "SRV":
		_, list, err := r.LookupSRV(ctx, "", "", host)
		if err != nil {
			sec.Err = err
			return sec
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Priority != list[j].Priority {
				return list[i].Priority < list[j].Priority
			}
			return list[i].Target < list[j].Target
		})
		for _, srv := range list {
			sec.Lines = append(sec.Lines, fmt.Sprintf("%s:%d priority=%d weight=%d",
				srv.Target, srv.Port, srv.Priority, srv.Weight))
		}
	case "PTR":
		names, err := r.LookupAddr(ctx, host)
		if err != nil {
			sec.Err = err
			return sec
		}
		sec.Lines = append(sec.Lines, names...)
	default:
		sec.Err = fmt.Errorf("不支持的记录类型 %s", typ)
	}
	return sec
}

// whoisServers 常见顶级域名的 WHOIS 服务器; 未收录的通过 whois.iana.org 推荐。
var whoisServers = map[string]string{
	"com":  "whois.verisign-grs.com",
	"net":  "whois.verisign-grs.com",
	"org":  "whois.pir.org",
	"info": "whois.afilias.net",
	"biz":  "whois.biz",
	"cn":   "whois.cnnic.cn",
	"io":   "whois.nic.io",
	"co":   "whois.nic.co",
	"me":   "whois.nic.me",
	"dev":  "whois.nic.google",
	"app":  "whois.nic.google",
	"xyz":  "whois.nic.xyz",
	"top":  "whois.nic.top",
	"cc":   "ccwhois.verisign-grs.com",
	"tv":   "whois.nic.tv",
	"jp":   "whois.jprs.jp",
	"hk":   "whois.hkirc.hk",
	"tw":   "whois.twnic.net.tw",
	"uk":   "whois.nic.uk",
	"de":   "whois.denic.de",
	"ru":   "whois.tcinet.ru",
	"edu":  "whois.educause.edu",
	"gov":  "whois.dotgov.gov",
}

// whoisServerFor 根据域名/IP 选择首选 WHOIS 服务器。
func whoisServerFor(target string) string {
	if net.ParseIP(target) != nil {
		return "whois.arin.net"
	}
	if i := strings.LastIndex(target, "."); i >= 0 && i < len(target)-1 {
		tld := strings.ToLower(target[i+1:])
		if srv, ok := whoisServers[tld]; ok {
			return srv
		}
	}
	return "whois.iana.org"
}

// parseWhoisReferral 从 WHOIS 响应中提取推荐服务器(refer:/whois:/ReferralServer:)。
// 同时存在 refer 与 whois: whois.iana.org 时优先返回非 IANA 的推荐服务器。
func parseWhoisReferral(text string) string {
	fallback := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		low := strings.ToLower(line)
		var val string
		switch {
		case strings.HasPrefix(low, "refer:"):
			val = strings.TrimSpace(line[len("refer:"):])
		case strings.HasPrefix(low, "whois:"):
			val = strings.TrimSpace(line[len("whois:"):])
		case strings.HasPrefix(low, "referralserver:"):
			val = strings.TrimSpace(line[len("referralserver:"):])
		default:
			continue
		}
		if val == "" {
			continue
		}
		if i := strings.Index(val, "://"); i >= 0 {
			val = val[i+3:]
		}
		if i := strings.IndexAny(val, "/ \t\r"); i >= 0 {
			val = val[:i]
		}
		host, _, err := net.SplitHostPort(val)
		if err == nil {
			val = host
		}
		val = strings.TrimSpace(val)
		if val == "" {
			continue
		}
		// 只接受形如 host 或 host:port 的服务名, 避免把说明文字当成服务器。
		if strings.ContainsAny(val, "@!") || strings.Count(val, ".") == 0 && !strings.EqualFold(val, "localhost") {
			continue
		}
		if strings.EqualFold(val, "whois.iana.org") {
			if fallback == "" {
				fallback = val
			}
			continue
		}
		return val
	}
	return fallback
}

func queryWhois(ctx context.Context, server, query string) (string, error) {
	d := net.Dialer{Timeout: 8 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(server, "43"))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := fmt.Fprintf(conn, "%s\r\n", query); err != nil {
		return "", err
	}
	// 读取上限 1MB, 防止异常服务器返回无限内容。
	out, err := io.ReadAll(io.LimitReader(conn, 1<<20))
	if err != nil && len(out) == 0 {
		return "", err
	}
	return strings.TrimRight(decodeCmdOutput(out), "\r\n"), nil
}

// NetWhois 查询域名或 IP 的 WHOIS 信息(TCP 43, 自动跟随 IANA 推荐服务器)。
func (a *App) NetWhois(target string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", errors.New("请输入要查询的域名或 IP")
	}
	// 允许直接粘贴 URL, 提取主机名。
	if strings.Contains(target, "://") {
		u, err := url.Parse(target)
		if err != nil || u.Hostname() == "" {
			return "", errors.New("WHOIS 目标格式不正确")
		}
		target = u.Hostname()
	}
	target = strings.TrimSuffix(strings.ToLower(target), ".")
	if target == "" || strings.ContainsAny(target, " \t\r\n/\\") {
		return "", errors.New("WHOIS 目标格式不正确")
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	server := whoisServerFor(target)
	first, err := queryWhois(ctx, server, target)
	if err != nil {
		slog.Warn("nettools: WHOIS 查询失败", "target", target, "server", server, "err", err)
		return "", fmt.Errorf("WHOIS 查询 %s 失败(%s): %w", target, server, err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "WHOIS 查询: %s\n服务器: %s\n耗时: %d ms\n\n", target, server, time.Since(start).Milliseconds())
	b.WriteString(first)
	// IANA / ARIN 等返回 refer 时跟随一次, 获取注册局明细。
	if next := parseWhoisReferral(first); next != "" && !strings.EqualFold(next, server) {
		second, err2 := queryWhois(ctx, next, target)
		if err2 != nil {
			fmt.Fprintf(&b, "\n\n=== 推荐服务器 %s 查询失败: %v ===", next, err2)
		} else {
			fmt.Fprintf(&b, "\n\n=== 推荐服务器: %s ===\n%s", next, second)
		}
	}
	slog.Info("nettools: WHOIS 查询完成", "target", target, "server", server, "elapsed", time.Since(start).String())
	return strings.TrimRight(b.String(), "\n"), nil
}

// NetPortCheck TCP 连接测试目标主机的指定端口。
func (a *App) NetPortCheck(host string, port int) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errNoHost
	}
	if port < 1 || port > 65535 {
		return "", errors.New("端口需在 1-65535 之间")
	}
	host = strings.Trim(host, "[]")
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	start := time.Now()
	var d net.Dialer
	d.Timeout = 5 * time.Second
	conn, err := d.DialContext(ctx, "tcp", addr)
	elapsed := time.Since(start)
	if err != nil {
		slog.Info("nettools: 端口检测失败", "addr", addr, "err", err, "elapsed", elapsed.String())
		return fmt.Sprintf("端口检测: %s\n结果: 连接失败\n耗时: %d ms\n原因: %v",
			addr, elapsed.Milliseconds(), err), nil
	}
	remote := conn.RemoteAddr().String()
	_ = conn.Close()
	slog.Info("nettools: 端口检测成功", "addr", addr, "remote", remote, "elapsed", elapsed.String())
	return fmt.Sprintf("端口检测: %s\n结果: 可连通\n耗时: %d ms\n远端地址: %s",
		addr, elapsed.Milliseconds(), remote), nil
}

// NetHttpProbe 发起 HTTP/HTTPS GET 请求并输出状态、响应头、TLS 与耗时信息。
func (a *App) NetHttpProbe(rawURL string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", errors.New("请输入 URL, 如 https://example.com")
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("URL 格式不正确, 仅支持 http:// 或 https://")
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (TermLink NetTools)")
	var remoteAddr atomic.Value
	trace := &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			if info.Conn != nil {
				remoteAddr.Store(info.Conn.RemoteAddr().String())
			}
		},
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	elapsed := time.Since(start)
	if err != nil {
		slog.Info("nettools: HTTP 探测失败", "url", rawURL, "err", err, "elapsed", elapsed.String())
		return fmt.Sprintf("HTTP 探测: %s\n结果: 请求失败\n耗时: %d ms\n原因: %v",
			rawURL, elapsed.Milliseconds(), err), nil
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4097))
	truncated := len(body) > 4096
	if len(body) > 4096 {
		body = body[:4096]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "HTTP 探测: %s\n", rawURL)
	fmt.Fprintf(&b, "最终地址: %s\n", resp.Request.URL.String())
	fmt.Fprintf(&b, "状态: %s\n", resp.Status)
	fmt.Fprintf(&b, "协议: %s\n", resp.Proto)
	fmt.Fprintf(&b, "耗时: %d ms\n", elapsed.Milliseconds())
	if ra, ok := remoteAddr.Load().(string); ok && ra != "" {
		fmt.Fprintf(&b, "远端地址: %s\n", ra)
	}
	if resp.TLS != nil {
		fmt.Fprintf(&b, "TLS: %s / %s\n", tlsVersionName(resp.TLS.Version), tls.CipherSuiteName(resp.TLS.CipherSuite))
		if len(resp.TLS.PeerCertificates) > 0 {
			cert := resp.TLS.PeerCertificates[0]
			fmt.Fprintf(&b, "证书: CN=%s, 颁发者=%s, 有效期至=%s\n",
				cert.Subject.CommonName, cert.Issuer.CommonName, cert.NotAfter.Format("2006-01-02 15:04:05"))
		}
	}
	b.WriteString("\n[响应头]\n")
	keys := make([]string, 0, len(resp.Header))
	for k := range resp.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range resp.Header[k] {
			fmt.Fprintf(&b, "%s: %s\n", k, v)
		}
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	textLike := ct == "" || strings.HasPrefix(ct, "text/") ||
		strings.Contains(ct, "json") || strings.Contains(ct, "xml") ||
		strings.Contains(ct, "javascript") || strings.Contains(ct, "x-www-form-urlencoded")
	if len(body) > 0 {
		b.WriteString("\n[响应正文")
		if truncated {
			b.WriteString(" 前 4KB")
		}
		b.WriteString("]\n")
		if textLike {
			b.WriteString(strings.ToValidUTF8(string(body), "\uFFFD"))
			if truncated {
				b.WriteString("\n…(已截断)")
			}
		} else {
			fmt.Fprintf(&b, "(非文本内容, Content-Type: %s, 已省略)", resp.Header.Get("Content-Type"))
		}
	}
	if readErr != nil {
		fmt.Fprintf(&b, "\n[读取响应正文异常] %v", readErr)
	}
	slog.Info("nettools: HTTP 探测完成", "url", rawURL, "status", resp.Status,
		"elapsed", elapsed.String())
	return strings.TrimRight(b.String(), "\n"), nil
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS10:
		return "TLS 1.0"
	case tls.VersionTLS11:
		return "TLS 1.1"
	case tls.VersionTLS12:
		return "TLS 1.2"
	case tls.VersionTLS13:
		return "TLS 1.3"
	default:
		return fmt.Sprintf("0x%04x", v)
	}
}

var errNoHost = errors.New("请输入目标主机或地址")
