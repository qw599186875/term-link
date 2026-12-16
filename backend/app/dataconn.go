package app

import (
	"errors"
	"strings"

	"termlink/backend/model"
)

// sessionConn 解析后的会话连接参数(敏感字段已解密, 仅用于建立后端连接, 禁止写入日志)。
type sessionConn struct {
	SessionID string
	Protocol  string
	Host      string
	Port      uint16
	Username  string
	Password  string
	Extra     map[string]string
	Secrets   map[string]string
}

// cloneStringMap 复制字符串映射, 避免连接解析过程修改原配置。
func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// resolveSessionConn 按会话 id 读取并解密连接参数。
// 主密码已设置但未解锁时拒绝连接; 凭据优先级: 会话明文 > 会话引用的全局密码凭据 > 无。
func (a *App) resolveSessionConn(sessionID string) (sessionConn, error) {
	if strings.TrimSpace(sessionID) == "" {
		return sessionConn{}, errors.New("会话 id 为空")
	}
	if a.store.HasCryptoMeta() && !a.crypto.IsUnlocked() {
		return sessionConn{}, errors.New("主密码尚未解锁，无法连接会话")
	}
	sess, ok := findSessionByID(a.store.Sessions(), sessionID)
	if !ok {
		return sessionConn{}, errors.New("会话不存在，可能已被删除")
	}
	if a.crypto.IsUnlocked() {
		if err := a.decryptSensitive(&sess); err != nil {
			return sessionConn{}, err
		}
	}
	return a.buildSessionConn(sess)
}

// buildSessionConn 由会话配置解析连接参数(不含 SSH 专属跳板/提权逻辑)。
func (a *App) buildSessionConn(sess model.SessionConfig) (sessionConn, error) {
	password := sess.Password
	if password == "" && sess.PasswordCredentialID != "" {
		creds := a.store.Credentials()
		for i := range creds {
			if creds[i].ID != sess.PasswordCredentialID {
				continue
			}
			if a.crypto.IsUnlocked() {
				if err := a.decryptCredential(&creds[i]); err != nil {
					return sessionConn{}, err
				}
			}
			password = creds[i].Value
			break
		}
	}
	return sessionConn{
		SessionID: sess.ID,
		Protocol:  strings.ToLower(strings.TrimSpace(sess.Protocol)),
		Host:      strings.TrimSpace(sess.Host),
		Port:      sess.Port,
		Username:  strings.TrimSpace(sess.Username),
		Password:  password,
		Extra:     cloneStringMap(sess.Extra),
		Secrets:   cloneStringMap(sess.ExtraSecrets),
	}, nil
}
