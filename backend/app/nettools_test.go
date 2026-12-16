package app

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"

	"termlink/backend/crypto"
	"termlink/backend/model"
	"termlink/backend/store"
)

func TestDecodeCmdOutput(t *testing.T) {
	// 纯 UTF-8 原样返回。
	if got := decodeCmdOutput([]byte("正在 Ping 10.0.0.1")); got != "正在 Ping 10.0.0.1" {
		t.Fatalf("UTF-8 解码错误: %q", got)
	}
	// GBK/CP936 输出(Windows 中文控制台)应还原为正确中文。
	sample := "正在 Ping 10.0.0.1 具有 32 字节的数据:\r\n来自 10.0.0.1 的回复: 字节=32 时间<1ms TTL=63\r\n"
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeCmdOutput(gbk); got != sample {
		t.Fatalf("GBK 解码错误: got %q want %q", got, sample)
	}
	// UTF-16LE(BOM) 输出。
	u16, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte("DNS 请求超时"))
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeCmdOutput(u16); got != "DNS 请求超时" {
		t.Fatalf("UTF-16LE 解码错误: %q", got)
	}
	if decodeCmdOutput(nil) != "" {
		t.Fatal("空输出应返回空串")
	}
}

func TestWhoisServerSelection(t *testing.T) {
	cases := map[string]string{
		"example.com": "whois.verisign-grs.com",
		"EXAMPLE.CN.": "whois.cnnic.cn",
		"8.8.8.8":     "whois.arin.net",
		"foo.unknown": "whois.iana.org",
	}
	for target, want := range cases {
		norm := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(target)), ".")
		if got := whoisServerFor(norm); got != want {
			t.Fatalf("whoisServerFor(%q)=%q want %q", target, got, want)
		}
	}
}

func TestParseWhoisReferral(t *testing.T) {
	if got := parseWhoisReferral("domain: example\nrefer:        whois.verisign-grs.com\n"); got != "whois.verisign-grs.com" {
		t.Fatalf("refer 解析错误: %q", got)
	}
	if got := parseWhoisReferral("ReferralServer: whois://whois.ripe.net:43\n"); got != "whois.ripe.net" {
		t.Fatalf("ReferralServer 解析错误: %q", got)
	}
	if got := parseWhoisReferral("no referral here"); got != "" {
		t.Fatalf("无推荐服务器应返回空: %q", got)
	}
	if got := parseWhoisReferral("whois:        whois.iana.org\nrefer:        whois.verisign-grs.com\n"); got != "whois.verisign-grs.com" {
		t.Fatalf("应优先选择非 IANA 推荐服务器: %q", got)
	}
}

func newTunnelTestStore(t *testing.T) *store.Store {
	t.Helper()
	dir := t.TempDir()
	// store.Open 把数据目录放在 configDir 下; 允许临时目录作为配置目录。
	st, err := store.Open(store.Options{ConfigDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestTunnelDuplicateAndReorder(t *testing.T) {
	st := newTunnelTestStore(t)
	rules := []model.ProxyRule{{ID: "r1", Name: "r", Scope: "10.0.0.1", Action: "proxy"}}
	if err := st.SaveTunnels([]model.TunnelConfig{
		{ID: "a", Name: "内网隧道", TunnelType: model.TunnelLocal, SSHSessionID: "s1",
			LocalHost: "127.0.0.1", LocalPort: 9000, RemoteHost: "10.0.0.2", RemotePort: 80,
			AutoStart: true, ProxyRules: rules, SortOrder: 0},
		{ID: "b", Name: "SOCKS", TunnelType: model.TunnelDynamic, SSHSessionID: "s1",
			LocalHost: "127.0.0.1", LocalPort: 1080, ProxyRules: rules, SortOrder: 1},
	}); err != nil {
		t.Fatal(err)
	}
	a := &App{store: st}
	cp, err := a.TunnelDuplicate("a")
	if err != nil {
		t.Fatal(err)
	}
	if cp.ID == "a" || cp.Name != "内网隧道 (副本)" {
		t.Fatalf("复制结果异常: %+v", cp)
	}
	if cp.LocalPort != 9000 || cp.RemoteHost != "10.0.0.2" || cp.RemotePort != 80 || !cp.AutoStart {
		t.Fatalf("复制应保留配置: %+v", cp)
	}
	if len(cp.ProxyRules) != 1 || cp.ProxyRules[0].ID == "r1" || cp.ProxyRules[0].Scope != "10.0.0.1" {
		t.Fatalf("复制应深拷贝规则并生成新规则 ID: %+v", cp.ProxyRules)
	}
	if cp.Active || cp.SortOrder <= 1 {
		t.Fatalf("复制应未激活且排在末尾: %+v", cp)
	}
	cp2, err := a.TunnelDuplicate("a")
	if err != nil {
		t.Fatal(err)
	}
	if cp2.Name != "内网隧道 (副本 2)" {
		t.Fatalf("重名副本命名错误: %q", cp2.Name)
	}
	if _, err := a.TunnelDuplicate("missing"); err == nil {
		t.Fatal("复制不存在的隧道应报错")
	}
	// 重排顺序并同步 SortOrder。
	if err := a.TunnelReorder([]string{cp2.ID, "b", "a", cp.ID}); err != nil {
		t.Fatal(err)
	}
	got := st.Tunnels()
	want := []string{cp2.ID, "b", "a", cp.ID}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("第 %d 位应为 %s, got %s", i, id, got[i].ID)
		}
		if got[i].SortOrder != uint32(i) {
			t.Fatalf("SortOrder 未同步: idx=%d got=%d", i, got[i].SortOrder)
		}
	}
}

func TestBuildTunnelConnectRequestCredentialResolution(t *testing.T) {
	st := newTunnelTestStore(t)
	cryptoMgr := crypto.NewManager()
	a := &App{store: st, crypto: cryptoMgr}
	settings := st.Settings()
	settings.SSHDefaultAuthMethod = model.AuthPassword
	settings.SSHPasswordCredentialID = "cred-default"
	settings.KeepAliveEnabled = true
	settings.KeepAliveSecs = 20
	if err := st.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := st.AddCredential(model.Credential{ID: "cred-default", Name: "默认", Type: model.CredentialPassword, Value: "default-pass"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddCredential(model.Credential{ID: "cred-session", Name: "会话", Type: model.CredentialPassword, Value: "session-pass"}); err != nil {
		t.Fatal(err)
	}

	// 会话引用凭据优先于全局默认凭据。
	sess := model.SessionConfig{
		ID: "s1", Name: "test", Protocol: model.ProtoSSH, Host: "10.0.0.10",
		Port: 2222, Username: "root", AuthMethod: model.AuthPassword,
		PasswordCredentialID: "cred-session",
	}
	req, err := a.buildTunnelConnectRequest(sess)
	if err != nil {
		t.Fatal(err)
	}
	if req.Password != "session-pass" {
		t.Fatalf("应使用会话引用凭据, got %q", req.Password)
	}
	if req.Host != "10.0.0.10" || req.Port != 2222 || req.Username != "root" || req.TimeoutSecs != 15 {
		t.Fatalf("连接参数异常: %+v", req)
	}
	if req.KeepAliveSecs != 20 || req.KeepAliveMethod != model.KeepAliveTransport {
		t.Fatalf("保活参数异常: %+v", req)
	}

	// 会话自身明文密码优先于凭据。
	sess.Password = "plain-pass"
	req, _ = a.buildTunnelConnectRequest(sess)
	if req.Password != "plain-pass" {
		t.Fatalf("会话明文应优先, got %q", req.Password)
	}

	// 未引用凭据时使用全局默认凭据。
	sess.Password = ""
	sess.PasswordCredentialID = ""
	req, _ = a.buildTunnelConnectRequest(sess)
	if req.Password != "default-pass" {
		t.Fatalf("应回退全局默认凭据, got %q", req.Password)
	}

	// 会话关闭保活。
	sess.KeepAliveMode = model.KeepAliveOff
	req, _ = a.buildTunnelConnectRequest(sess)
	if req.KeepAliveSecs != 0 {
		t.Fatalf("关闭保活时应为 0, got %d", req.KeepAliveSecs)
	}
}

func TestBuildTunnelConnectRequestLockedMaster(t *testing.T) {
	st := newTunnelTestStore(t)
	cfgDir := st.ConfigDir()
	// 写入一个伪造的 crypto.json 使 HasCryptoMeta 为 true, 未解锁时应明确报错。
	if err := os.WriteFile(cfgDir+"/crypto.json", []byte(`{"salt":"x","verifyToken":"y","version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{store: st, crypto: crypto.NewManager()}
	_, err := a.buildTunnelConnectRequest(model.SessionConfig{ID: "s1", Host: "10.0.0.1"})
	if err == nil || !strings.Contains(err.Error(), "解锁") {
		t.Fatalf("主密码锁定时应提示解锁, got %v", err)
	}
}
