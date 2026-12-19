package store

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
)

type globalConfig struct {
	DataDir string `json:"dataDir"`
}

// ResolveDataDir 仅解析数据目录(不装载业务数据), 供辅助进程(如独立编辑窗口)定位日志目录。
func ResolveDataDir(opts Options) (string, error) {
	configDir := opts.ConfigDir
	if configDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("store: 无法定位用户目录: %w", err)
		}
		configDir = filepath.Join(home, ".termlink")
	}
	s := &Store{configDir: configDir}
	return s.resolveDataDir()
}

// resolveDataDir 读取 config.json 的 dataDir; 空则回退配置目录。
func (s *Store) resolveDataDir() (string, error) {
	path := filepath.Join(s.configDir, ConfigFileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s.configDir, nil
		}
		return "", err
	}
	var cfg globalConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		slog.Warn("store: config.json 解析失败", "err", err)
		return s.configDir, nil
	}
	if cfg.DataDir == "" {
		return s.configDir, nil
	}
	return cfg.DataDir, nil
}

// saveGlobalConfig 写入固定 config.json。
func (s *Store) saveGlobalConfig() error {
	cfg := globalConfig{DataDir: s.dataDir}
	return saveJSON(filepath.Join(s.configDir, ConfigFileName), cfg)
}

// dataFiles 白名单(随数据目录迁移的业务文件)。
func dataFiles() []string {
	return []string{
		SessionsFile, FoldersFile, SettingsFile,
		CommandsFile, CommandFoldersFile,
		MacrosFile, MacroFoldersFile,
		NotesFile, NoteFoldersFile,
		StarredFile, TrashFile, CredentialsFile, TunnelsFile, ServersFile,
		TransferHistoryFile, CryptoFile, AIProvidersFile, "known_hosts",
	}
}

// SetDataDir 切换数据目录: 迁移白名单文件后持久化 config.json。
// 返回 (migrated 数, 目标目录是否已存在数据)。
func (s *Store) SetDataDir(newDir string) (int, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if newDir == "" {
		return 0, false, fmt.Errorf("数据目录不能为空")
	}
	abs, err := filepath.Abs(newDir)
	if err != nil {
		return 0, false, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return 0, false, err
	}

	already := false
	if entries, e := os.ReadDir(abs); e == nil {
		for _, en := range entries {
			if en.Type().IsRegular() {
				already = true
				break
			}
		}
	}

	migrated := 0
	for _, name := range dataFiles() {
		src := filepath.Join(s.dataDir, name)
		dst := filepath.Join(abs, name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if _, err := os.Stat(dst); err == nil {
			continue // 目标已有则不覆盖
		}
		data, err := os.ReadFile(src)
		if err != nil {
			continue
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			slog.Warn("store: 迁移文件失败", "file", name, "err", err)
			continue
		}
		migrated++
	}

	s.dataDir = abs
	if err := s.saveGlobalConfig(); err != nil {
		return migrated, already, err
	}
	// 重载新目录数据。
	s.loadAll()
	sort.Slice(s.servers, func(i, j int) bool { return s.servers[i].ID < s.servers[j].ID })
	return migrated, already, nil
}
