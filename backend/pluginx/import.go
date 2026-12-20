package pluginx

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"termlink/backend/events"
	"termlink/backend/model"
)

const (
	// maxZipEntries 导入包内文件数量上限。
	maxZipEntries = 300
	// maxZipTotalBytes 导入包解压后总大小上限。
	maxZipTotalBytes = 20 << 20
	// maxZipFileBytes 导入包单个文件大小上限。
	maxZipFileBytes = 8 << 20
)

// zipCandidate zip 内的 plugin.json 候选位置。
type zipCandidate struct {
	prefix string // 插件根目录前缀(空串表示 zip 根目录)
	depth  int    // 目录层级
}

// PrepareImportZip 校验插件 zip 并解压到暂存目录, 返回待用户确认权限的预览。
// 此阶段不会安装或启用插件; 用户确认后调用 ConfirmImport, 取消调用 CancelImport。
func (m *Manager) PrepareImportZip(zipPath string) (model.PluginImportPreview, error) {
	if m.initErr != nil {
		return model.PluginImportPreview{}, m.initErr
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return model.PluginImportPreview{}, fmt.Errorf("打开插件包失败: %w", err)
	}
	defer zr.Close()

	// 第一遍: 规范化路径并定位 plugin.json 根目录。
	type zipEntry struct {
		file *zip.File
		rel  string // 相对插件根目录的路径(仅根目录内的文件保留)
	}
	cleanNames := make([]string, len(zr.File))
	var candidates []zipCandidate
	for i, f := range zr.File {
		name, err := normalizeZipName(f.Name)
		if err != nil {
			return model.PluginImportPreview{}, err
		}
		cleanNames[i] = name
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") || strings.HasSuffix(f.Name, "\\") {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return model.PluginImportPreview{}, fmt.Errorf("插件包不允许包含符号链接: %s", f.Name)
		}
		if path.Base(name) == ManifestFile {
			dir := path.Dir(name)
			if dir == "." {
				dir = ""
			}
			depth := 0
			if dir != "" {
				depth = strings.Count(dir, "/") + 1
			}
			if depth <= 1 {
				candidates = append(candidates, zipCandidate{prefix: dir, depth: depth})
			}
		}
	}
	if len(candidates) == 0 {
		return model.PluginImportPreview{}, errors.New("插件包中未找到 plugin.json（应位于 zip 根目录或单层插件目录内）")
	}
	best := candidates[0]
	minDepth := best.depth
	for _, c := range candidates[1:] {
		if c.depth < minDepth {
			minDepth = c.depth
		}
	}
	roots := make(map[string]bool)
	for _, c := range candidates {
		if c.depth == minDepth {
			roots[c.prefix] = true
		}
	}
	if len(roots) > 1 {
		return model.PluginImportPreview{}, errors.New("插件包中存在多个 plugin.json，无法确定插件根目录")
	}
	for _, c := range candidates {
		if c.depth == minDepth {
			best = c
			break
		}
	}

	// 第二遍: 解压插件根目录内文件到暂存目录(限制数量/大小, 防 zip 炸弹与路径穿越)。
	entries := make([]zipEntry, 0, len(zr.File))
	prefixSlash := ""
	if best.prefix != "" {
		prefixSlash = best.prefix + "/"
	}
	count := 0
	for i, f := range zr.File {
		name := cleanNames[i]
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") || strings.HasSuffix(f.Name, "\\") {
			continue
		}
		if prefixSlash != "" && !strings.HasPrefix(name, prefixSlash) {
			continue
		}
		rel := strings.TrimPrefix(name, prefixSlash)
		if rel == "" {
			continue
		}
		// 跳过不应随包分发的内容: 插件私有数据目录与 .git。
		if rel == "data" || strings.HasPrefix(rel, "data/") || rel == ".git" || strings.HasPrefix(rel, ".git/") {
			continue
		}
		safe, err := safeRelPath(rel)
		if err != nil {
			return model.PluginImportPreview{}, fmt.Errorf("插件包包含非法路径 %q: %w", f.Name, err)
		}
		count++
		if count > maxZipEntries {
			return model.PluginImportPreview{}, fmt.Errorf("插件包文件数量过多（上限 %d）", maxZipEntries)
		}
		entries = append(entries, zipEntry{file: f, rel: safe})
	}

	token := newStagingID()
	stageDir := filepath.Join(m.stagingDir, token)
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(stageDir)
		}
	}()
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return model.PluginImportPreview{}, fmt.Errorf("创建暂存目录失败: %w", err)
	}
	var total int64
	for _, e := range entries {
		if e.file.UncompressedSize64 > maxZipFileBytes {
			return model.PluginImportPreview{}, fmt.Errorf("插件包文件过大: %s（单文件上限 8MB）", e.rel)
		}
		rc, err := e.file.Open()
		if err != nil {
			return model.PluginImportPreview{}, fmt.Errorf("读取 %s 失败: %w", e.rel, err)
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxZipFileBytes+1))
		_ = rc.Close()
		if err != nil {
			return model.PluginImportPreview{}, fmt.Errorf("解压 %s 失败: %w", e.rel, err)
		}
		if len(data) > maxZipFileBytes {
			return model.PluginImportPreview{}, fmt.Errorf("插件包文件过大: %s（单文件上限 8MB）", e.rel)
		}
		total += int64(len(data))
		if total > maxZipTotalBytes {
			return model.PluginImportPreview{}, fmt.Errorf("插件包解压后总大小超过 %dMB 上限", maxZipTotalBytes>>20)
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(e.rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return model.PluginImportPreview{}, fmt.Errorf("创建目录失败: %w", err)
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return model.PluginImportPreview{}, fmt.Errorf("写入 %s 失败: %w", e.rel, err)
		}
	}

	mf, err := readManifest(stageDir)
	if err != nil {
		return model.PluginImportPreview{}, err
	}
	if _, err := validateManifest(mf, diskEntryExists(stageDir)); err != nil {
		return model.PluginImportPreview{}, fmt.Errorf("插件清单校验失败: %w", err)
	}

	m.mu.Lock()
	if _, exists := m.records[mf.ID]; exists {
		m.mu.Unlock()
		return model.PluginImportPreview{}, fmt.Errorf("插件已安装（id=%s），请先卸载旧版本或修改插件 id", mf.ID)
	}
	m.staging[token] = &stagingEntry{dir: stageDir, manifest: mf}
	m.mu.Unlock()

	info := manifestToInfo(mf)
	info.Approved = false
	info.Enabled = false
	info.Status = model.PluginStatusPending
	success = true
	return model.PluginImportPreview{StagingID: token, Plugin: info}, nil
}

// ConfirmImport 用户确认权限后正式安装暂存的插件: 移动到插件目录并授权启用。
func (m *Manager) ConfirmImport(stagingID string) (model.PluginInfo, error) {
	if m.initErr != nil {
		return model.PluginInfo{}, m.initErr
	}
	m.mu.Lock()
	entry, ok := m.staging[stagingID]
	if !ok || entry == nil {
		m.mu.Unlock()
		return model.PluginInfo{}, errors.New("导入会话已失效，请重新选择插件包")
	}
	mf := entry.manifest
	if _, exists := m.records[mf.ID]; exists {
		delete(m.staging, stagingID)
		m.mu.Unlock()
		_ = os.RemoveAll(entry.dir)
		return model.PluginInfo{}, fmt.Errorf("插件已安装（id=%s），请先卸载旧版本", mf.ID)
	}
	target := filepath.Join(m.pluginsDir, mf.ID)
	if _, err := os.Stat(target); err == nil {
		delete(m.staging, stagingID)
		m.mu.Unlock()
		_ = os.RemoveAll(entry.dir)
		return model.PluginInfo{}, fmt.Errorf("插件目录已存在: %s", target)
	}
	if err := os.Rename(entry.dir, target); err != nil {
		m.mu.Unlock()
		return model.PluginInfo{}, fmt.Errorf("安装插件失败: %w", err)
	}
	dataDir := filepath.Join(m.dataRoot, mf.ID)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		_ = os.RemoveAll(target)
		m.mu.Unlock()
		return model.PluginInfo{}, fmt.Errorf("创建插件数据目录失败: %w", err)
	}
	delete(m.staging, stagingID)
	now := time.Now().Format(time.RFC3339)
	m.state.Plugins[mf.ID] = pluginState{
		Enabled:     true,
		Approved:    true,
		Granted:     append([]string(nil), mf.Permissions...),
		InstalledAt: now,
	}
	if err := m.saveStateLocked(); err != nil {
		delete(m.state.Plugins, mf.ID)
		m.mu.Unlock()
		_ = os.RemoveAll(target)
		return model.PluginInfo{}, fmt.Errorf("保存插件状态失败: %w", err)
	}
	rec := &pluginRecord{manifest: mf, dir: target, dataDir: dataDir, installedAt: now}
	m.records[mf.ID] = rec
	delete(m.lastErr, mf.ID)
	info := m.infoLocked(rec)
	m.mu.Unlock()
	if m.opts.Emit != nil {
		m.opts.Emit(events.PluginStatus, model.PluginStatusPayload{ID: info.ID, Status: info.Status})
	}
	return info, nil
}

// CancelImport 取消导入并清理暂存目录。
func (m *Manager) CancelImport(stagingID string) {
	if stagingID == "" {
		return
	}
	m.mu.Lock()
	entry, ok := m.staging[stagingID]
	if ok {
		delete(m.staging, stagingID)
	}
	m.mu.Unlock()
	if ok && entry != nil {
		_ = os.RemoveAll(entry.dir)
	}
}

// normalizeZipName 规范化 zip 条目名并拒绝路径穿越/绝对路径。
func normalizeZipName(raw string) (string, error) {
	name := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(name, "/") || strings.Contains(name, ":") {
		return "", fmt.Errorf("插件包包含非法绝对路径: %s", raw)
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", fmt.Errorf("插件包包含路径穿越条目: %s", raw)
		}
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("插件包包含非法路径: %s", raw)
	}
	return clean, nil
}
