package store

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"termlink/backend/model"
)

// migrateV1 兼容旧版(~/.termlink)数据布局:
//   - sessions/folders/settings/starred/tunnels/servers/transfer_history/macros/notes
//     文件同名, 已直接兼容
//   - 旧版命令库文件名 favorites.json(内容即 Command 数组) -> 新版 commands.json
func (s *Store) migrateV1() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	legacy := filepath.Join(s.dataDir, LegacyCommandsFile)
	if _, err := os.Stat(legacy); err != nil {
		return nil // 无旧文件
	}

	legacyCmds := []model.Command{}
	if _, err := s.loadNamed(LegacyCommandsFile, &legacyCmds); err != nil {
		return renameLegacy(legacy) // 损坏则归档避免反复报错
	}

	merged := mergeCommands(s.commands, legacyCmds)
	s.commands = merged
	if err := s.saveNamed(CommandsFile, merged); err != nil {
		return err
	}
	slog.Info("store: 已合并旧命令库 favorites.json -> commands.json",
		"count", len(merged), "legacy", len(legacyCmds))
	return renameLegacy(legacy)
}

// mergeCommands 合并新/旧命令。若新文件仅含 demo 示例则整体以旧数据为准;
// 否则按 id 去重合并(旧数据优先)。
func mergeCommands(current, legacy []model.Command) []model.Command {
	isDemoOnly := len(current) > 0
	seen := make(map[string]bool, len(current)+len(legacy))
	for _, c := range current {
		if !strings.HasPrefix(c.ID, "demo-cmd-") {
			isDemoOnly = false
		}
	}
	if isDemoOnly {
		return legacy
	}
	out := make([]model.Command, 0, len(current)+len(legacy))
	for _, c := range legacy {
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		out = append(out, c)
	}
	for _, c := range current {
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		out = append(out, c)
	}
	return out
}

func renameLegacy(legacy string) error {
	archived := legacy + ".v1-imported"
	if err := os.Rename(legacy, archived); err != nil {
		slog.Warn("store: 归档旧 favorites.json 失败", "err", err)
		return err
	}
	return nil
}
