// Package store 提供 TermLink 数据存储: 内存集合 + JSON 原子落盘 + 数据目录管理。
// 兼容旧版 ~/.termlink 目录布局(dataDir 可切换; 旧 favorites.json 自动迁移)。
package store

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"termlink/backend/crypto"
	"termlink/backend/model"
)

// 业务数据文件名。
const (
	SessionsFile        = "sessions.json"
	FoldersFile         = "folders.json"
	SettingsFile        = "settings.json"
	CommandsFile        = "commands.json"
	CommandFoldersFile  = "command_folders.json"
	MacrosFile          = "macros.json"
	MacroFoldersFile    = "macro_folders.json"
	NotesFile           = "notes.json"
	NoteFoldersFile     = "note_folders.json"
	StarredFile         = "starred.json"
	TrashFile           = "trash.json"
	CredentialsFile     = "credentials.json"
	TunnelsFile         = "tunnels.json"
	ServersFile         = "servers.json"
	TransferHistoryFile = "transfer_history.json"
	CryptoFile          = "crypto.json"
	AIProvidersFile     = "ai_providers.json"

	// ConfigFileName 固定目录中的全局配置文件。
	ConfigFileName = "config.json"
	// 旧版命令库文件名(迁移用)。
	LegacyCommandsFile = "favorites.json"

	// TransferHistoryCap 传输历史上限。
	TransferHistoryCap = 200
)

// Store 数据存储。读路径以锁 + 副本返回, 写路径持锁更新内存并落盘。
type Store struct {
	mu        sync.RWMutex
	configDir string
	dataDir   string

	sessions         []model.SessionConfig
	folders          []model.SessionFolder
	settings         model.AppSettings
	commands         []model.Command
	commandFolders   []string
	macros           []model.MacroRecord
	macroFolders     []string
	notes            []model.NoteRecord
	noteFolders      []string
	starred          []model.Favorite
	trash            []model.TrashEntry
	credentials      []model.Credential
	tunnels          []model.TunnelConfig
	servers          []model.ServerConfig
	transferHistory  []model.TransferHistoryEntry
	transferOrderNew bool // true: transfer_history.json 内容按最新在前
	// aiProviders AI Provider 配置(API Key 在解锁主密码时为密文)。
	aiProviders []model.AIProvider
	// aiSSHMu 串行化 AI 对话落盘(任务文件与索引独立于业务集合, 避免与 s.mu 长时间耦合)。
	aiSSHMu sync.Mutex
}

// Options Open 可选参数。
type Options struct {
	// ConfigDir 配置目录(缺省 ~/.termlink)。config.json 固定存放于此。
	ConfigDir string
}

// Open 打开存储: 解析配置目录与数据目录, 装载全部业务数据。
func Open(opts Options) (*Store, error) {
	configDir := opts.ConfigDir
	if configDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("store: 无法定位用户目录: %w", err)
		}
		configDir = filepath.Join(home, ".termlink")
	}
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return nil, err
	}

	s := &Store{configDir: configDir}
	dataDir, err := s.resolveDataDir()
	if err != nil {
		return nil, err
	}
	s.dataDir = dataDir
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	s.loadAll()
	if err := s.migrateV1(); err != nil {
		slog.Warn("store: V1 迁移失败", "err", err)
	}
	return s, nil
}

// ConfigDir 返回固定配置目录。
func (s *Store) ConfigDir() string { return s.configDir }

// DataDir 返回当前数据目录。
func (s *Store) DataDir() string { return s.dataDir }

// --- JSON 读写基础设施 ---

func (s *Store) filePath(name string) string {
	if name == ConfigFileName {
		return filepath.Join(s.configDir, name)
	}
	return filepath.Join(s.dataDir, name)
}

// saveJSON 原子写入: 写 <name>.tmp 后 rename 覆盖。
func saveJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// saveNamed 保存到当前数据目录。
func (s *Store) saveNamed(name string, v any) error {
	return saveJSON(s.filePath(name), v)
}

// loadNamed 读取数据文件; 文件不存在返回 false,nil; 解析失败仅告警。
func (s *Store) loadNamed(name string, v any) (bool, error) {
	raw, err := os.ReadFile(s.filePath(name))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		slog.Warn("store: JSON 解析失败", "file", name, "err", err)
		return true, err
	}
	return true, nil
}

// loadAll 装载全部业务数据并应用默认值。
func (s *Store) loadAll() {
	// sessions / folders
	if _, err := s.loadNamed(SessionsFile, &s.sessions); err != nil {
		s.sessions = nil
	}
	if _, err := s.loadNamed(FoldersFile, &s.folders); err != nil {
		s.folders = nil
	}
	// settings: 以默认值为底, 缺失字段保持默认。
	s.settings = model.DefaultAppSettings()
	if _, err := s.loadNamed(SettingsFile, &s.settings); err != nil {
		s.settings = model.DefaultAppSettings()
	}
	// 旧版本默认采集间隔为 5s, 升级后默认 10s(仅用户未主动改过时上调, 且只迁移一次)。
	if !s.settings.MonitorIntervalMigrated {
		if s.settings.MonitorInterval == 0 || s.settings.MonitorInterval == 5 {
			s.settings.MonitorInterval = 10
		}
		s.settings.MonitorIntervalMigrated = true
		_ = s.saveNamed(SettingsFile, s.settings)
	}
	// 终端高亮内置规则平滑升级: 补齐新增类别, 未被改动过的旧默认模式换成新版。
	if migrateTerminalHighlights(&s.settings) {
		_ = s.saveNamed(SettingsFile, s.settings)
	}
	// commands(命令库)
	cmds := s.loadCommands()
	if cmds == nil {
		cmds = demoCommands()
		_ = s.saveNamed(CommandsFile, cmds)
	}
	s.commands = cmds
	_, _ = s.loadNamed(CommandFoldersFile, &s.commandFolders)

	_, _ = s.loadNamed(MacrosFile, &s.macros)
	_, _ = s.loadNamed(MacroFoldersFile, &s.macroFolders)
	_, _ = s.loadNamed(NotesFile, &s.notes)
	_, _ = s.loadNamed(NoteFoldersFile, &s.noteFolders)
	s.migrateNoteContentType()
	_, _ = s.loadNamed(StarredFile, &s.starred)
	_, _ = s.loadNamed(TrashFile, &s.trash)
	_, _ = s.loadNamed(CredentialsFile, &s.credentials)
	// 旧凭据数据无 sortOrder 时按原数组顺序补充连续序号并落盘迁移。
	if s.normalizeCredentialOrderLocked() {
		_ = s.saveNamed(CredentialsFile, s.credentials)
	}
	_, _ = s.loadNamed(TunnelsFile, &s.tunnels)

	// servers: 缺失或空数组 -> 预生成默认 9 条。
	srv := s.loadServers()
	if len(srv) == 0 {
		srv = defaultServers()
		_ = s.saveNamed(ServersFile, srv)
	}
	s.servers = srv

	s.loadTransferHistory()

	// AI Provider 配置(可选文件, 不存在视为空列表)。
	_, _ = s.loadNamed(AIProvidersFile, &s.aiProviders)
}

// legacyHighlightPatterns 旧版内置高亮模式: 命中说明该条从未被用户改过, 可安全升级为新版。
var legacyHighlightPatterns = map[string]string{
	"builtin-error": `(?i)\b(error|exception|fatal|panic|traceback|failed|failure)\b`,
	"builtin-warn":  `(?i)\bwarn(ing)?\b`,
	"builtin-info":  `(?i)\binfo\b`,
}

// migrateTerminalHighlights 升级终端高亮内置规则:
//   - 缺失的内置类别(如 success/credential/url)追加到列表末尾;
//   - 内容仍是旧默认模式的内置规则替换为新默认, 用户改过的规则与自定义规则保持原样。
//
// 返回是否有改动(由调用方决定是否落盘)。
func migrateTerminalHighlights(st *model.AppSettings) bool {
	defs := model.DefaultTerminalHighlights()
	index := make(map[string]int, len(st.TerminalHighlights))
	for i, r := range st.TerminalHighlights {
		index[r.ID] = i
	}
	changed := false
	for _, d := range defs {
		if i, ok := index[d.ID]; ok {
			old, isLegacy := legacyHighlightPatterns[d.ID]
			if isLegacy && st.TerminalHighlights[i].Pattern == old {
				st.TerminalHighlights[i] = d
				changed = true
			}
			continue
		}
		st.TerminalHighlights = append(st.TerminalHighlights, d)
		index[d.ID] = len(st.TerminalHighlights) - 1
		changed = true
	}
	return changed
}

// persist 供测试确认内存同步落盘。
func (s *Store) persist() {
	_ = s.saveNamed(SessionsFile, s.sessions)
	_ = s.saveNamed(FoldersFile, s.folders)
	_ = s.saveNamed(SettingsFile, s.settings)
	_ = s.saveNamed(CommandsFile, s.commands)
	_ = s.saveNamed(CommandFoldersFile, s.commandFolders)
	_ = s.saveNamed(MacrosFile, s.macros)
	_ = s.saveNamed(MacroFoldersFile, s.macroFolders)
	_ = s.saveNamed(NotesFile, s.notes)
	_ = s.saveNamed(NoteFoldersFile, s.noteFolders)
	_ = s.saveNamed(StarredFile, s.starred)
	_ = s.saveNamed(TrashFile, s.trash)
	_ = s.saveNamed(CredentialsFile, s.credentials)
	_ = s.saveNamed(TunnelsFile, s.tunnels)
	_ = s.saveNamed(ServersFile, s.servers)
	_ = s.saveNamed(TransferHistoryFile, s.transferHistory)
	_ = s.saveNamed(AIProvidersFile, s.aiProviders)
}

// loadServers 读取服务器配置。
func (s *Store) loadServers() []model.ServerConfig {
	out := []model.ServerConfig{}
	if _, err := s.loadNamed(ServersFile, &out); err != nil {
		return nil
	}
	return out
}

// loadCommands 读取命令库; 文件不存在返回 nil 以便注入示例。
func (s *Store) loadCommands() []model.Command {
	out := []model.Command{}
	ok, err := s.loadNamed(CommandsFile, &out)
	if err != nil || !ok {
		return nil
	}
	return out
}

// loadTransferHistory 读取传输历史。
func (s *Store) loadTransferHistory() {
	out := []model.TransferHistoryEntry{}
	ok, err := s.loadNamed(TransferHistoryFile, &out)
	if err != nil {
		return
	}
	if !ok {
		s.transferOrderNew = false
		return
	}
	// 保留现有语义: 若文件尾部比头部新, 视为旧版"最新在前"。
	s.transferHistory = out
	s.transferOrderNew = false
}

// --- crypto.json ---

// LoadCryptoMeta 读取主密码元数据; 不存在返回 nil,nil。
func (s *Store) LoadCryptoMeta() (*crypto.Meta, error) {
	meta := crypto.NewMeta()
	ok, err := s.loadNamed(CryptoFile, meta)
	if err != nil || !ok {
		return nil, err
	}
	return meta, nil
}

// SaveCryptoMeta 保存主密码元数据。
func (s *Store) SaveCryptoMeta(meta *crypto.Meta) error {
	return s.saveNamed(CryptoFile, meta)
}

// DeleteCryptoMeta 删除主密码元数据。
func (s *Store) DeleteCryptoMeta() error {
	err := os.Remove(s.filePath(CryptoFile))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// HasCryptoMeta crypto.json 是否存在。
func (s *Store) HasCryptoMeta() bool {
	_, err := os.Stat(s.filePath(CryptoFile))
	return err == nil
}
