package app

import (
	"termlink/backend/model"
)

// CredentialList 返回凭据列表(解锁时解密 Value/Passphrase 为明文)。
// 前端凭据管理展示与会话连接解析均走此绑定, 不暴露密文到界面。
func (a *App) CredentialList() ([]model.Credential, error) {
	list := a.store.Credentials()
	if a.crypto.IsUnlocked() {
		for i := range list {
			if err := a.decryptCredential(&list[i]); err != nil {
				return nil, err
			}
		}
	}
	return list, nil
}

// CredentialAdd 新增凭据(解锁时加密敏感值)。
func (a *App) CredentialAdd(item model.Credential) error {
	if err := a.encryptCredential(&item); err != nil {
		return err
	}
	return a.store.AddCredential(item)
}

// CredentialUpdate 更新凭据(解锁时加密敏感值)。
func (a *App) CredentialUpdate(item model.Credential) error {
	if err := a.encryptCredential(&item); err != nil {
		return err
	}
	return a.store.UpdateCredential(item)
}

// CredentialDelete 删除凭据。会话中引用该凭据的 ID 会残留, 连接时回退到会话自身值。
func (a *App) CredentialDelete(id string) error {
	return a.store.DeleteCredential(id)
}

// CredentialReorder 按给定 id 顺序重排全局凭据并持久化 sortOrder。
func (a *App) CredentialReorder(ids []string) error {
	return a.store.ReorderCredentials(ids)
}

func (a *App) encryptCredential(c *model.Credential) error {
	if !a.crypto.IsUnlocked() {
		return nil
	}
	var err error
	if c.Value != "" {
		if c.Value, err = a.crypto.EncryptField(c.Value); err != nil {
			return err
		}
	}
	if c.Passphrase != "" {
		if c.Passphrase, err = a.crypto.EncryptField(c.Passphrase); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) decryptCredential(c *model.Credential) error {
	var err error
	if c.Value != "" {
		if c.Value, err = a.crypto.DecryptField(c.Value); err != nil {
			return err
		}
	}
	if c.Passphrase != "" {
		if c.Passphrase, err = a.crypto.DecryptField(c.Passphrase); err != nil {
			return err
		}
	}
	return nil
}
