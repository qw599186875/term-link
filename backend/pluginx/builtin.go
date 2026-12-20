package pluginx

import (
	"embed"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// builtinFS 内嵌示例插件(加解密工具), 首次启动/升级时同步到数据目录 plugins/<id>/。
//
//go:embed all:builtin
var builtinFS embed.FS

// seedBuiltinLocked 将内嵌示例插件写入插件安装目录并初始化默认授权状态。
// 每次启动都会用内嵌内容覆盖示例插件代码文件(插件私有数据在 plugin-data 目录, 不受影响),
// 这样随应用升级的示例修复无需用户重新安装。调用方需持有 m.mu; 返回状态是否有变更。
func (m *Manager) seedBuiltinLocked() bool {
	entries, err := fs.ReadDir(builtinFS, "builtin")
	if err != nil {
		slog.Warn("pluginx: 读取内置插件失败", "err", err)
		return false
	}
	changed := false
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		srcRoot := path.Join("builtin", e.Name())
		raw, err := fs.ReadFile(builtinFS, path.Join(srcRoot, ManifestFile))
		if err != nil {
			slog.Warn("pluginx: 内置插件缺少清单", "dir", e.Name(), "err", err)
			continue
		}
		mf, err := parseManifest(raw)
		if err != nil {
			slog.Warn("pluginx: 内置插件清单解析失败", "dir", e.Name(), "err", err)
			continue
		}
		_, err = validateManifest(mf, func(rel string) (bool, error) {
			info, err := fs.Stat(builtinFS, path.Join(srcRoot, rel))
			if err != nil {
				if os.IsNotExist(err) {
					return false, nil
				}
				return false, err
			}
			return !info.IsDir(), nil
		})
		if err != nil {
			slog.Warn("pluginx: 内置插件清单校验失败", "dir", e.Name(), "err", err)
			continue
		}
		if m.builtinIDs == nil {
			m.builtinIDs = make(map[string]bool)
		}
		m.builtinIDs[mf.ID] = true
		target := filepath.Join(m.pluginsDir, mf.ID)
		err = fs.WalkDir(builtinFS, srcRoot, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			rel := strings.TrimPrefix(p, srcRoot+"/")
			if rel == p || rel == "" {
				return nil
			}
			data, err := fs.ReadFile(builtinFS, p)
			if err != nil {
				return err
			}
			dst := filepath.Join(target, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			return os.WriteFile(dst, data, 0o644)
		})
		if err != nil {
			slog.Warn("pluginx: 写入内置插件失败", "id", mf.ID, "err", err)
			continue
		}
		dataDir := filepath.Join(m.dataRoot, mf.ID)
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			slog.Warn("pluginx: 创建内置插件数据目录失败", "id", mf.ID, "err", err)
		}
		if _, ok := m.state.Plugins[mf.ID]; !ok {
			m.state.Plugins[mf.ID] = pluginState{
				Enabled:     true,
				Approved:    true,
				Granted:     append([]string(nil), mf.Permissions...),
				InstalledAt: time.Now().Format(time.RFC3339),
			}
			changed = true
		}
	}
	return changed
}
