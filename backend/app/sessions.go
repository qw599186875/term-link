package app

import (
	"log/slog"
	"strings"

	"termlink/backend/model"
	"termlink/backend/rdpx"
	"termlink/backend/sshx"
)

// --- Sessions ---

// GetSessions 返回会话列表(解锁时解密敏感字段)。
func (a *App) GetSessions() ([]model.SessionConfig, error) {
	list := a.store.Sessions()
	if a.crypto.IsUnlocked() {
		for i := range list {
			if err := a.decryptSensitive(&list[i]); err != nil {
				return nil, err
			}
		}
	}
	return list, nil
}

// SaveSessions 整体保存会话(解锁时加密敏感字段)。
func (a *App) SaveSessions(list []model.SessionConfig) error {
	for i := range list {
		if err := a.encryptSensitive(&list[i]); err != nil {
			return err
		}
	}
	if err := a.store.SaveSessions(list); err != nil {
		slog.Error("app: 保存会话失败", "count", len(list), "err", err)
		return err
	}
	return nil
}

// AddSession 新增会话。
func (a *App) AddSession(item model.SessionConfig) error {
	if err := a.validateSessionProxyChain(item); err != nil {
		slog.Warn("app: 拒绝保存存在冲突的代理链", "sessionID", item.ID, "name", item.Name, "err", err)
		return err
	}
	if err := a.encryptSensitive(&item); err != nil {
		return err
	}
	return a.store.AddSession(item)
}

// UpdateSession 更新会话。
func (a *App) UpdateSession(item model.SessionConfig) error {
	if err := a.validateSessionProxyChain(item); err != nil {
		slog.Warn("app: 拒绝保存存在冲突的代理链", "sessionID", item.ID, "name", item.Name, "err", err)
		return err
	}
	if err := a.encryptSensitive(&item); err != nil {
		return err
	}
	return a.store.UpdateSession(item)
}

// validateSessionProxyChain 保存前校验代理链: 禁止自身/重复项/循环引用。
// 旧单代理字段 ProxySessionID 自动视为单元素链参与校验, 不破坏旧数据。
func (a *App) validateSessionProxyChain(item model.SessionConfig) error {
	if a.store == nil {
		return nil
	}
	chain := item.ProxyChain
	if len(chain) == 0 && item.ProxySessionID != "" {
		chain = []string{item.ProxySessionID}
	}
	if len(chain) == 0 {
		return nil
	}
	upstream := make(map[string][]string)
	for _, s := range a.store.Sessions() {
		if s.ID == item.ID {
			continue
		}
		if len(s.ProxyChain) > 0 {
			upstream[s.ID] = s.ProxyChain
		} else if s.ProxySessionID != "" {
			upstream[s.ID] = []string{s.ProxySessionID}
		}
	}
	return sshx.ValidateProxyChain(item.ID, chain, func(id string) []string { return upstream[id] })
}

// UpdateSessionQuick 仅保存快速处理面板数据, 不改动凭据等敏感字段。
func (a *App) UpdateSessionQuick(id string, folders []string, items []model.QuickItem) error {
	return a.store.UpdateSessionQuick(id, folders, items)
}

// UpdateSessionLocalMappings 仅保存「文件映射」面板条目, 不改动凭据等敏感字段。
func (a *App) UpdateSessionLocalMappings(id string, mappings []model.LocalMapping) error {
	return a.store.UpdateSessionLocalMappings(id, mappings)
}

// UpdateSessionMonitorPrefs 仅保存监控详情页的置顶项(进程名/服务名), 不改动凭据等字段。
func (a *App) UpdateSessionMonitorPrefs(id string, processes, services []string) error {
	return a.store.UpdateSessionMonitorPrefs(id, processes, services)
}

// DeleteSession 删除会话 = 移入回收站(可从回收站还原或彻底删除)。
// 收藏引用保留, 彻底删除回收站条目时才清理。
func (a *App) DeleteSession(id string) error {
	// RDP 会话删除时同步清理该主机的 cmdkey 凭据, 避免凭据残留
	if sess, ok := findSessionByID(a.store.Sessions(), id); ok &&
		strings.EqualFold(sess.Protocol, "rdp") && strings.TrimSpace(sess.Host) != "" {
		_ = rdpx.ClearCredential(strings.TrimSpace(sess.Host))
	}
	return a.store.MoveSessionToTrash(id)
}

// UpdateSessionMonitorTablePins 保存监控中心单个表格(端口/磁盘/网卡/防火墙)的置顶项。
func (a *App) UpdateSessionMonitorTablePins(id, table string, pins []string) error {
	return a.store.UpdateSessionMonitorTablePins(id, table, pins)
}

// --- Folders ---

func (a *App) GetFolders() ([]model.SessionFolder, error) {
	return a.store.Folders(), nil
}

func (a *App) SaveFolders(list []model.SessionFolder) error {
	if err := a.store.SaveFolders(list); err != nil {
		slog.Error("app: 保存会话文件夹失败", "count", len(list), "err", err)
		return err
	}
	return nil
}

func (a *App) AddFolder(item model.SessionFolder) error {
	return a.store.AddFolder(item)
}

func (a *App) UpdateFolder(item model.SessionFolder) error {
	return a.store.UpdateFolder(item)
}

// DeleteFolder 删除会话文件夹 = 整棵移入回收站。
func (a *App) DeleteFolder(id string) error {
	return a.store.MoveSessionFolderToTrash(id)
}

// RenameFolder 重命名会话文件夹。
func (a *App) RenameFolder(id string, newName string) error {
	return a.store.RenameFolder(id, newName)
}

// --- Settings / DataDir ---

func (a *App) GetSettings() (model.AppSettings, error) {
	return a.store.Settings(), nil
}

func (a *App) SaveSettings(v model.AppSettings) error {
	return a.store.SaveSettings(v)
}

func (a *App) GetDataDir() (string, error) {
	return a.store.DataDir(), nil
}

// SetDataDir 迁移数据目录。
func (a *App) SetDataDir(newDir string) (model.SetDataDirResult, error) {
	migrated, already, err := a.store.SetDataDir(newDir)
	if err != nil {
		return model.SetDataDirResult{}, err
	}
	return model.SetDataDirResult{OK: true, Migrated: migrated, AlreadyHasData: already}, nil
}

// --- 加密字段辅助 ---

// encryptAccount 加密单个 SSH/SFTP 账号的敏感字段(密码/私钥/口令)。
func (a *App) encryptAccount(acc *model.SessionAccount) error {
	var err error
	if acc.Password != "" {
		if acc.Password, err = a.crypto.EncryptField(acc.Password); err != nil {
			return err
		}
	}
	if acc.PrivateKey != "" {
		if acc.PrivateKey, err = a.crypto.EncryptField(acc.PrivateKey); err != nil {
			return err
		}
	}
	if acc.Passphrase != "" {
		if acc.Passphrase, err = a.crypto.EncryptField(acc.Passphrase); err != nil {
			return err
		}
	}
	return nil
}

// decryptAccount 解密单个账号的敏感字段。
func (a *App) decryptAccount(acc *model.SessionAccount) error {
	var err error
	if acc.Password != "" {
		if acc.Password, err = a.crypto.DecryptField(acc.Password); err != nil {
			return err
		}
	}
	if acc.PrivateKey != "" {
		if acc.PrivateKey, err = a.crypto.DecryptField(acc.PrivateKey); err != nil {
			return err
		}
	}
	if acc.Passphrase != "" {
		if acc.Passphrase, err = a.crypto.DecryptField(acc.Passphrase); err != nil {
			return err
		}
	}
	return nil
}

// mirrorDefaultAccount 把默认账号(Accounts[0])的账号与凭据字段镜像到顶层旧字段。
// 加密阶段镜像密文、解密阶段镜像明文, 保证顶层字段始终与默认账号一致,
// 旧读取方(隧道/代理链/数据连接等)无需感知多账号模型。
func mirrorDefaultAccount(s *model.SessionConfig) {
	if len(s.Accounts) == 0 {
		return
	}
	acc := s.Accounts[0]
	s.Username = acc.Username
	s.AuthMethod = acc.AuthMethod
	s.Password = acc.Password
	s.PrivateKey = acc.PrivateKey
	s.Passphrase = acc.Passphrase
	s.PasswordCredentialID = acc.PasswordCredentialID
	s.PrivateKeyCredentialID = acc.PrivateKeyCredentialID
}

func (a *App) encryptSensitive(s *model.SessionConfig) error {
	if !a.crypto.IsUnlocked() {
		return nil
	}
	var err error
	if len(s.Accounts) > 0 {
		// 多账号: 逐个加密后把默认账号镜像到顶层, 避免顶层字段明文残留或重复加密。
		for i := range s.Accounts {
			if err := a.encryptAccount(&s.Accounts[i]); err != nil {
				return err
			}
		}
		mirrorDefaultAccount(s)
	} else {
		if s.Password != "" {
			if s.Password, err = a.crypto.EncryptField(s.Password); err != nil {
				return err
			}
		}
		if s.PrivateKey != "" {
			if s.PrivateKey, err = a.crypto.EncryptField(s.PrivateKey); err != nil {
				return err
			}
		}
		if s.Passphrase != "" {
			if s.Passphrase, err = a.crypto.EncryptField(s.Passphrase); err != nil {
				return err
			}
		}
	}
	if s.ElevatePassword != "" {
		if s.ElevatePassword, err = a.crypto.EncryptField(s.ElevatePassword); err != nil {
			return err
		}
	}
	// ExtraSecrets 逐值加密并生成新 map, 避免修改 store 内部共享的 map。
	if len(s.ExtraSecrets) > 0 {
		out := make(map[string]string, len(s.ExtraSecrets))
		for k, v := range s.ExtraSecrets {
			if v == "" {
				out[k] = ""
				continue
			}
			enc, err := a.crypto.EncryptField(v)
			if err != nil {
				return err
			}
			out[k] = enc
		}
		s.ExtraSecrets = out
	}
	return nil
}

func (a *App) decryptSensitive(s *model.SessionConfig) error {
	var err error
	if len(s.Accounts) > 0 {
		// 多账号: 逐账号解密后镜像默认账号到顶层, 密码与私钥两套数据都保留。
		for i := range s.Accounts {
			if err := a.decryptAccount(&s.Accounts[i]); err != nil {
				return err
			}
		}
		mirrorDefaultAccount(s)
	} else {
		if s.Password != "" {
			if s.Password, err = a.crypto.DecryptField(s.Password); err != nil {
				return err
			}
		}
		if s.PrivateKey != "" {
			if s.PrivateKey, err = a.crypto.DecryptField(s.PrivateKey); err != nil {
				return err
			}
		}
		if s.Passphrase != "" {
			if s.Passphrase, err = a.crypto.DecryptField(s.Passphrase); err != nil {
				return err
			}
		}
	}
	if s.ElevatePassword != "" {
		if s.ElevatePassword, err = a.crypto.DecryptField(s.ElevatePassword); err != nil {
			return err
		}
	}
	// ExtraSecrets 逐值解密并生成新 map, 避免把明文写回 store 内部共享的 map。
	if len(s.ExtraSecrets) > 0 {
		out := make(map[string]string, len(s.ExtraSecrets))
		for k, v := range s.ExtraSecrets {
			if v == "" {
				out[k] = ""
				continue
			}
			plain, err := a.crypto.DecryptField(v)
			if err != nil {
				return err
			}
			out[k] = plain
		}
		s.ExtraSecrets = out
	}
	return nil
}
