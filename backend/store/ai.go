package store

import (
	"errors"

	"termlink/backend/model"
)

var errAIProviderNotFound = errors.New("store: AI Provider 不存在")

// AIProviders 返回 AI Provider 配置列表副本(API Key 保持存储形态, 由 app 层解密/脱敏)。
func (s *Store) AIProviders() []model.AIProvider {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]model.AIProvider(nil), s.aiProviders...)
}

// AIProviderByID 按 id 返回 AI Provider 配置副本。
func (s *Store) AIProviderByID(id string) (model.AIProvider, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.aiProviders {
		if p.ID == id {
			return p, true
		}
	}
	return model.AIProvider{}, false
}

// SaveAIProviders 整体保存 AI Provider 列表(用于批量更新默认标记等)。
func (s *Store) SaveAIProviders(list []model.AIProvider) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aiProviders = append([]model.AIProvider(nil), list...)
	return s.saveNamed(AIProvidersFile, s.aiProviders)
}

// AddAIProvider 新增 AI Provider。若 IsDefault 为 true, 会把其它条目的 IsDefault 置为 false。
func (s *Store) AddAIProvider(p model.AIProvider) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.IsDefault {
		for i := range s.aiProviders {
			s.aiProviders[i].IsDefault = false
		}
	}
	s.aiProviders = append(s.aiProviders, p)
	return s.saveNamed(AIProvidersFile, s.aiProviders)
}

// UpdateAIProvider 按 id 更新 AI Provider。若 IsDefault 为 true, 会把其它条目的 IsDefault 置为 false。
func (s *Store) UpdateAIProvider(p model.AIProvider) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.aiProviders {
		if s.aiProviders[i].ID == p.ID {
			if p.IsDefault {
				for j := range s.aiProviders {
					if j != i {
						s.aiProviders[j].IsDefault = false
					}
				}
			}
			s.aiProviders[i] = p
			return s.saveNamed(AIProvidersFile, s.aiProviders)
		}
	}
	return errAIProviderNotFound
}

// DeleteAIProvider 按 id 删除 AI Provider。
func (s *Store) DeleteAIProvider(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.AIProvider, 0, len(s.aiProviders))
	for _, p := range s.aiProviders {
		if p.ID != id {
			out = append(out, p)
		}
	}
	s.aiProviders = out
	return s.saveNamed(AIProvidersFile, s.aiProviders)
}
