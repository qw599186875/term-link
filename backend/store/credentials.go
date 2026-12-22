package store

import (
	"errors"
	"log/slog"
	"slices"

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
	s.normalizeCredentialOrderLocked()
	return s.saveNamed(CredentialsFile, s.credentials)
}

// normalizeCredentialOrderLocked 迁移旧数据并保证顺序连续:
// 已带 sortOrder 的条目按字段升序在前, 缺失(0)的旧条目保持原数组顺序排在后面, 统一写为 1..N。
// 返回是否有改动(调用方决定是否落盘)。
func (s *Store) normalizeCredentialOrderLocked() bool {
	if len(s.credentials) == 0 {
		return false
	}
	valid := true
	for i := range s.credentials {
		if s.credentials[i].SortOrder != uint32(i+1) {
			valid = false
			break
		}
	}
	if valid {
		return false
	}
	slices.SortStableFunc(s.credentials, func(a, b model.Credential) int {
		switch {
		case a.SortOrder == 0 && b.SortOrder == 0:
			return 0
		case a.SortOrder == 0:
			return 1
		case b.SortOrder == 0:
			return -1
		default:
			return int(a.SortOrder) - int(b.SortOrder)
		}
	})
	for i := range s.credentials {
		s.credentials[i].SortOrder = uint32(i + 1)
	}
	return true
}

// AddCredential 新增凭据(排在列表末尾)。
func (s *Store) AddCredential(c model.Credential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.SortOrder == 0 {
		var max uint32
		for _, x := range s.credentials {
			if x.SortOrder > max {
				max = x.SortOrder
			}
		}
		c.SortOrder = max + 1
	}
	s.credentials = append(s.credentials, c)
	return s.saveNamed(CredentialsFile, s.credentials)
}

// UpdateCredential 按 id 更新凭据(未传 sortOrder 时保留原顺序)。
func (s *Store) UpdateCredential(c model.Credential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.credentials {
		if s.credentials[i].ID == c.ID {
			if c.SortOrder == 0 {
				c.SortOrder = s.credentials[i].SortOrder
			}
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
	for i := range s.credentials {
		s.credentials[i].SortOrder = uint32(i + 1)
	}
	return s.saveNamed(CredentialsFile, s.credentials)
}

// ReorderCredentials 按 id 顺序重排凭据并写入连续的 sortOrder(1..N)。
// 未出现在 ids 中的条目保持原相对顺序排在末尾; 未知 id 与重复 id 忽略。
func (s *Store) ReorderCredentials(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	order := make(map[string]int, len(ids))
	for i, id := range ids {
		if _, exists := order[id]; !exists {
			order[id] = i
		}
	}
	slices.SortStableFunc(s.credentials, func(a, b model.Credential) int {
		ia, oka := order[a.ID]
		ib, okb := order[b.ID]
		switch {
		case oka && okb:
			return ia - ib
		case oka:
			return -1
		case okb:
			return 1
		default:
			return 0
		}
	})
	for i := range s.credentials {
		s.credentials[i].SortOrder = uint32(i + 1)
	}
	if err := s.saveNamed(CredentialsFile, s.credentials); err != nil {
		slog.Error("store: 保存凭据顺序失败", "err", err)
		return err
	}
	slog.Info("store: 凭据顺序已保存", "count", len(s.credentials))
	return nil
}
