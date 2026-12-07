package store

import (
	"errors"

	"termlink/backend/model"
)

var errCredentialNotFound = errors.New("store: 凭据不存在")

// Credentials 返回凭据列表副本。
func (s *Store) Credentials() []model.Credential {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]model.Credential(nil), s.credentials...)
}

// CredentialByID 按 id 返回凭据副本。
func (s *Store) CredentialByID(id string) (model.Credential, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.credentials {
		if c.ID == id {
			return c, true
		}
	}
	return model.Credential{}, false
}

// SaveCredentials 整体保存凭据(用于主密码换密钥时重加密)。
func (s *Store) SaveCredentials(list []model.Credential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.credentials = append([]model.Credential(nil), list...)
	return s.saveNamed(CredentialsFile, s.credentials)
}

// AddCredential 新增凭据。
func (s *Store) AddCredential(c model.Credential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.credentials = append(s.credentials, c)
	return s.saveNamed(CredentialsFile, s.credentials)
}

// UpdateCredential 按 id 更新凭据。
func (s *Store) UpdateCredential(c model.Credential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.credentials {
		if s.credentials[i].ID == c.ID {
			s.credentials[i] = c
			return s.saveNamed(CredentialsFile, s.credentials)
		}
	}
	return errCredentialNotFound
}

// DeleteCredential 按 id 删除凭据。
func (s *Store) DeleteCredential(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.Credential, 0, len(s.credentials))
	for _, c := range s.credentials {
		if c.ID != id {
			out = append(out, c)
		}
	}
	s.credentials = out
	return s.saveNamed(CredentialsFile, s.credentials)
}
