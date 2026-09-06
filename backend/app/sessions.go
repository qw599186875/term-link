package app

import (
	"termlink/backend/model"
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
	return a.store.SaveSessions(list)
}

// AddSession 新增会话。
func (a *App) AddSession(item model.SessionConfig) error {
	if err := a.encryptSensitive(&item); err != nil {
		return err
	}
	return a.store.AddSession(item)
}

// UpdateSession 更新会话。
func (a *App) UpdateSession(item model.SessionConfig) error {
	if err := a.encryptSensitive(&item); err != nil {
		return err
	}
	return a.store.UpdateSession(item)
}

// DeleteSession 删除会话。
func (a *App) DeleteSession(id string) error {
	if err := a.store.DeleteSession(id); err != nil {
		return err
	}
	// 联动清理收藏
	return a.store.RemoveFavoriteByRef(model.FavoriteSession, id)
}

// --- Folders ---

func (a *App) GetFolders() ([]model.SessionFolder, error) {
	return a.store.Folders(), nil
}

func (a *App) SaveFolders(list []model.SessionFolder) error {
	return a.store.SaveFolders(list)
}

func (a *App) AddFolder(item model.SessionFolder) error {
	return a.store.AddFolder(item)
}

func (a *App) UpdateFolder(item model.SessionFolder) error {
	return a.store.UpdateFolder(item)
}

func (a *App) DeleteFolder(id string) error {
	return a.store.DeleteFolder(id)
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

func (a *App) encryptSensitive(s *model.SessionConfig) error {
	if !a.crypto.IsUnlocked() {
		return nil
	}
	var err error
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
	return nil
}

func (a *App) decryptSensitive(s *model.SessionConfig) error {
	var err error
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
	return nil
}
