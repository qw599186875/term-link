package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
	"termlink/backend/sshx"
)

const defaultSSHBanner = "SSH-2.0-TermLink_0.1"

// sshClientFingerprintPresets 与前端 utils/fingerprint.ts 保持一致。
var sshClientFingerprintPresets = map[string]string{
	"xshell":    "SSH-2.0-[Xshell 7.0]",
	"mobaxterm": "SSH-2.0-MobaXterm_0.1",
	"putty":     "SSH-2.0-PuTTY_Release_0.80",
	"openssh":   "SSH-2.0-OpenSSH_8.9",
	"securecrt": "SSH-2.0-SecureCRT_8.7",
	"termlink":  defaultSSHBanner,
}

func tunnelClientVersion(settings model.AppSettings) string {
	fp := settings.ClientFingerprint
	if fp == "" {
		fp = "xshell"
	}
	if fp == "custom" {
		if v := strings.TrimSpace(settings.CustomClientBanner); v != "" {
			return v
		}
		return defaultSSHBanner
	}
	if v, ok := sshClientFingerprintPresets[fp]; ok {
		return v
	}
	return sshClientFingerprintPresets["xshell"]
}

func findSessionByID(list []model.SessionConfig, id string) (model.SessionConfig, bool) {
	for _, s := range list {
		if s.ID == id {
			return s, true
		}
	}
	return model.SessionConfig{}, false
}

// buildTunnelConnectRequest 由保存的 SSH 会话生成后台连接请求。
// 凭据解析顺序与前端 buildSSHRequest 保持一致: 会话明文 > 会话引用凭据 > 全局默认凭据。
func (a *App) buildTunnelConnectRequest(sess model.SessionConfig) (sshx.ConnectRequest, error) {
	if a.store.HasCryptoMeta() && !a.crypto.IsUnlocked() {
		return sshx.ConnectRequest{}, errors.New("主密码尚未解锁，无法自动连接 SSH 会话")
	}
	if a.crypto.IsUnlocked() {
		if err := a.decryptSensitive(&sess); err != nil {
			return sshx.ConnectRequest{}, err
		}
	}
	settings := a.store.Settings()
	creds := a.store.Credentials()
	if a.crypto.IsUnlocked() {
		for i := range creds {
			if err := a.decryptCredential(&creds[i]); err != nil {
				return sshx.ConnectRequest{}, err
			}
		}
	}
	credByID := func(id string) *model.Credential {
		if id == "" {
			return nil
		}
		for i := range creds {
			if creds[i].ID == id {
				return &creds[i]
			}
		}
		return nil
	}

	authMethod := sess.AuthMethod
	if authMethod == "" {
		authMethod = settings.SSHDefaultAuthMethod
	}
	if authMethod == "" {
		authMethod = model.AuthPassword
	}
	var password, privateKey, passphrase, elevatePassword string
	defaultPwd := credByID(settings.SSHPasswordCredentialID)
	defaultKey := credByID(settings.SSHPrivateKeyCredentialID)
	pwdCred := credByID(sess.PasswordCredentialID)
	keyCred := credByID(sess.PrivateKeyCredentialID)
	switch authMethod {
	case model.AuthPassword:
		password = sess.Password
		if password == "" && pwdCred != nil {
			password = pwdCred.Value
		}
		if password == "" && defaultPwd != nil {
			password = defaultPwd.Value
		}
	case model.AuthPublicKey:
		privateKey = sess.PrivateKey
		if privateKey == "" && keyCred != nil {
			privateKey = keyCred.Value
		}
		if privateKey == "" && defaultKey != nil {
			privateKey = defaultKey.Value
		}
		passphrase = sess.Passphrase
		if passphrase == "" && keyCred != nil {
			passphrase = keyCred.Passphrase
		}
		if passphrase == "" && defaultKey != nil {
			passphrase = defaultKey.Passphrase
		}
	}
	if sess.ElevateEnabled {
		elevCred := credByID(sess.ElevatePasswordCredentialID)
		elevatePassword = sess.ElevatePassword
		if elevatePassword == "" && elevCred != nil {
			elevatePassword = elevCred.Value
		}
		if elevatePassword == "" && defaultPwd != nil {
			elevatePassword = defaultPwd.Value
		}
	}

	// 保活参数: 与前端 resolveKeepAlive 对齐。
	keepMethod := sess.KeepAliveMethod
	if keepMethod == "" {
		keepMethod = settings.KeepAliveMethod
	}
	if keepMethod == "" {
		keepMethod = model.KeepAliveTransport
	}
	globalSecs := settings.KeepAliveSecs
	if globalSecs == 0 {
		globalSecs = 30
	}
	var keepSecs int
	switch sess.KeepAliveMode {
	case model.KeepAliveOff:
		keepSecs = 0
	case model.KeepAliveCustom:
		keepSecs = int(sess.KeepAliveInterval)
		if keepSecs <= 0 {
			keepSecs = 30
		}
	default:
		// 跟随全局设置: keepAliveEnabled 默认 true, 显式关闭时为 false。
		if settings.KeepAliveEnabled {
			keepSecs = int(globalSecs)
		}
	}

	port := int(sess.Port)
	if port <= 0 {
		port = 22
	}
	elevEnabled := sess.ElevateEnabled
	return sshx.ConnectRequest{
		Host:            sess.Host,
		Port:            port,
		Username:        sess.Username,
		AuthMethod:      authMethod,
		Password:        password,
		PrivateKey:      privateKey,
		Passphrase:      passphrase,
		TimeoutSecs:     15,
		KeepAliveSecs:   keepSecs,
		KeepAliveMethod: keepMethod,
		VerifyHostKey:   settings.VerifySSHHostKey,
		ProxySessionID:  sess.ProxySessionID,
		ProxyChain:      sess.ProxyChain,
		ClientVersion:   tunnelClientVersion(settings),
		ElevateEnabled:  elevEnabled,
		ElevateMode:     sess.ElevateMode,
		ElevateUser:     sess.ElevateUser,
		ElevatePassword: elevatePassword,
		ElevateTerminal: elevEnabled && sess.ElevateTerminal,
		ElevateMonitor:  elevEnabled && sess.ElevateMonitor,
		ElevateSftp:     elevEnabled && sess.ElevateSftp,
	}, nil
}

// dialTunnelSession 为隧道建立(或重连)专用 SSH 连接; 连接生命周期由隧道管理器持有。
func (a *App) dialTunnelSession(ctx context.Context, sessionID string) (*ssh.Client, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	sess, ok := findSessionByID(a.store.Sessions(), sessionID)
	if !ok {
		return nil, errors.New("承载隧道引用的 SSH 会话不存在，请重新选择会话")
	}
	if sess.Protocol != "" && sess.Protocol != model.ProtoSSH {
		return nil, errors.New("承载隧道的会话不是 SSH 会话")
	}
	if strings.TrimSpace(sess.Host) == "" {
		return nil, errors.New("承载隧道的 SSH 会话未配置主机地址")
	}
	req, err := a.buildTunnelConnectRequest(sess)
	if err != nil {
		return nil, err
	}
	port := int(sess.Port)
	if port <= 0 {
		port = 22
	}
	slog.Info("tunnel carrier: 正在连接承载 SSH 会话", "session", sessionID, "name", sess.Name,
		"user", sess.Username, "addr", net.JoinHostPort(sess.Host, strconv.Itoa(port)))
	client, err := a.ssh.DialBackground(ctx, req)
	if err != nil {
		slog.Warn("tunnel carrier: 连接承载 SSH 会话失败", "session", sessionID, "name", sess.Name, "err", err)
		return nil, err
	}
	slog.Info("tunnel carrier: 承载 SSH 会话已连接", "session", sessionID, "name", sess.Name)
	return client, nil
}
