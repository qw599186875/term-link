package app

import (
	"errors"

	"termlink/backend/crypto"
)

// CryptoStatusResult crypto_status 返回。
type CryptoStatusResult struct {
	HasMaster  bool `json:"hasMaster"`
	IsUnlocked bool `json:"isUnlocked"`
}

var errNoMaster = errors.New("尚未设置主密码")

// CryptoStatus 查询主密码状态。
func (a *App) CryptoStatus() (CryptoStatusResult, error) {
	return CryptoStatusResult{
		HasMaster:  a.store.HasCryptoMeta(),
		IsUnlocked: a.crypto.IsUnlocked(),
	}, nil
}

// CryptoSetup 设置主密码。
func (a *App) CryptoSetup(password string) error {
	if a.store.HasCryptoMeta() {
		return errors.New("主密码已设置, 请使用解锁")
	}
	meta, err := a.crypto.SetupMasterPassword(password)
	if err != nil {
		return err
	}
	return a.store.SaveCryptoMeta(meta)
}

// CryptoUnlock 解锁。
func (a *App) CryptoUnlock(password string) error {
	meta, err := a.store.LoadCryptoMeta()
	if err != nil {
		return err
	}
	if meta == nil {
		return errNoMaster
	}
	if err := a.crypto.Unlock(password, meta); err != nil {
		return err
	}
	if err := a.maybeApplyRememberPreference(); err != nil {
		return err
	}
	// 解锁后可解密会话凭据: 尝试启动此前因锁定未能自动连接的隧道。
	if a.tunnels != nil {
		a.tunnels.StartAuto(a.store.Tunnels())
	}
	return nil
}

// CryptoLock 锁定。
func (a *App) CryptoLock() error {
	a.crypto.Lock()
	return nil
}

// CryptoChangePassword 修改主密码(重加密全部会话敏感字段)。
func (a *App) CryptoChangePassword(oldPassword, newPassword string) error {
	meta, err := a.store.LoadCryptoMeta()
	if err != nil {
		return err
	}
	if meta == nil {
		return errNoMaster
	}
	if err := a.crypto.Unlock(oldPassword, meta); err != nil {
		return err
	}
	// 用旧密钥解密全部敏感字段为明文(会话 + 全局凭据)。
	sessions := a.store.Sessions()
	for i := range sessions {
		if err := a.decryptSensitive(&sessions[i]); err != nil {
			return err
		}
	}
	credentials := a.store.Credentials()
	for i := range credentials {
		if err := a.decryptCredential(&credentials[i]); err != nil {
			return err
		}
	}
	// AI Provider 的 API Key 也随主密码换密钥重新加密(解密失败视为明文, 容错手工写入的数据)。
	aiProviders := a.store.AIProviders()
	for i := range aiProviders {
		aiProviders[i] = a.decryptProviderKeyPlain(aiProviders[i])
	}
	// 设置新主密码(内存密钥切换为新密钥)。
	newMeta, err := a.crypto.SetupMasterPassword(newPassword)
	if err != nil {
		return err
	}
	// 重新加密并保存。
	for i := range sessions {
		if err := a.encryptSensitive(&sessions[i]); err != nil {
			return err
		}
	}
	for i := range credentials {
		if err := a.encryptCredential(&credentials[i]); err != nil {
			return err
		}
	}
	for i := range aiProviders {
		if aiProviders[i].APIKey == "" {
			continue
		}
		enc, err := a.crypto.EncryptField(aiProviders[i].APIKey)
		if err != nil {
			return err
		}
		aiProviders[i].APIKey = enc
	}
	if err := a.store.SaveSessions(sessions); err != nil {
		return err
	}
	if err := a.store.SaveCredentials(credentials); err != nil {
		return err
	}
	if err := a.store.SaveAIProviders(aiProviders); err != nil {
		return err
	}
	// 记住的旧 token 失效。
	a.crypto.ForgetPassword(newMeta)
	return a.store.SaveCryptoMeta(newMeta)
}

// CryptoRemove 移除主密码(全部敏感字段解密为明文存储)。
func (a *App) CryptoRemove() error {
	if !a.store.HasCryptoMeta() {
		return nil
	}
	if !a.crypto.IsUnlocked() {
		return crypto.ErrLocked
	}
	sessions := a.store.Sessions()
	for i := range sessions {
		if err := a.decryptSensitive(&sessions[i]); err != nil {
			return err
		}
	}
	credentials := a.store.Credentials()
	for i := range credentials {
		if err := a.decryptCredential(&credentials[i]); err != nil {
			return err
		}
	}
	aiProviders := a.store.AIProviders()
	for i := range aiProviders {
		aiProviders[i] = a.decryptProviderKeyPlain(aiProviders[i])
	}
	if err := a.store.SaveSessions(sessions); err != nil {
		return err
	}
	if err := a.store.SaveCredentials(credentials); err != nil {
		return err
	}
	if err := a.store.SaveAIProviders(aiProviders); err != nil {
		return err
	}
	if err := a.store.DeleteCryptoMeta(); err != nil {
		return err
	}
	a.crypto.Lock()
	return nil
}

// CryptoResetForget 忘记主密码恢复: 删除主密码元数据并解除锁定。
// 注意: 已用主密码加密的字段将无法解密, 需删除重建。
func (a *App) CryptoResetForget() error {
	if err := a.store.DeleteCryptoMeta(); err != nil {
		return err
	}
	a.crypto.Lock()
	st := a.store.Settings()
	st.MasterPasswordEnabled = false
	st.RememberMasterPassword = false
	return a.store.SaveSettings(st)
}

// CryptoVerify 校验密码。
func (a *App) CryptoVerify(password string) (bool, error) {
	meta, err := a.store.LoadCryptoMeta()
	if err != nil || meta == nil {
		return false, errNoMaster
	}
	return a.crypto.VerifyPassword(password, meta)
}

// CryptoRemember 记住主密码。policy: ''/'every-launch' 每次启动自动解锁; 'every-boot' 仅本次开机内自动解锁。
func (a *App) CryptoRemember(password, policy string) error {
	meta, err := a.store.LoadCryptoMeta()
	if err != nil {
		return err
	}
	if meta == nil {
		return errNoMaster
	}
	if policy != crypto.PolicyEveryBoot {
		policy = crypto.PolicyEveryLaunch
	}
	if err := a.crypto.RememberPassword(password, meta, policy); err != nil {
		return err
	}
	if err := a.store.SaveCryptoMeta(meta); err != nil {
		return err
	}
	// 同步持久化策略到 settings.json, 下次启动读取生效
	st := a.store.Settings()
	st.PasswordPolicy = policy
	st.RememberMasterPassword = true
	return a.store.SaveSettings(st)
}

// CryptoSetPolicy 设置/清空主密码提示策略(不要求当前已记住主密码)。
func (a *App) CryptoSetPolicy(policy string) error {
	if policy != crypto.PolicyEveryBoot {
		policy = crypto.PolicyEveryLaunch
	}
	st := a.store.Settings()
	st.PasswordPolicy = policy
	if err := a.store.SaveSettings(st); err != nil {
		return err
	}
	return nil
}

// CryptoForget 清除记住状态。
func (a *App) CryptoForget() error {
	meta, err := a.store.LoadCryptoMeta()
	if err != nil {
		return err
	}
	if meta == nil {
		return nil
	}
	a.crypto.ForgetPassword(meta)
	return a.store.SaveCryptoMeta(meta)
}

// CryptoAutoUnlock 启动时自动解锁(按 settings.passwordPolicy 校验「每次开机首次」策略)。
func (a *App) CryptoAutoUnlock() error {
	meta, err := a.store.LoadCryptoMeta()
	if err != nil {
		return err
	}
	if meta == nil {
		return nil
	}
	policy := a.store.Settings().PasswordPolicy
	if policy == "" {
		policy = crypto.PolicyEveryLaunch
	}
	if err := a.crypto.AutoUnlock(meta, policy); err != nil {
		// 失败时(如 boot 策略下系统已重启)同步 remember 标志到 settings
		_ = a.maybeApplyRememberPreference()
		return err
	}
	if err := a.maybeApplyRememberPreference(); err != nil {
		return err
	}
	if a.tunnels != nil {
		a.tunnels.StartAuto(a.store.Tunnels())
	}
	return nil
}

// maybeApplyRememberPreference 使 settings.rememberMasterPassword 与后端一致。
func (a *App) maybeApplyRememberPreference() error {
	meta, err := a.store.LoadCryptoMeta()
	if err != nil {
		return err
	}
	remembered := meta != nil && a.crypto.IsRemembered(meta)
	st := a.store.Settings()
	st.MasterPasswordEnabled = a.store.HasCryptoMeta()
	st.RememberMasterPassword = remembered
	return a.store.SaveSettings(st)
}
