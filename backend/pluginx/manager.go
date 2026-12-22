package pluginx

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"termlink/backend/events"
	"termlink/backend/model"
)

// Options 插件管理器初始化选项。
type Options struct {
	// DataDir 应用数据目录; 插件安装目录/数据目录/日志都位于其下。
	DataDir string
	// Emit 事件推送(与 App 的 emit 一致, 可为 nil 用于单测)。
	Emit func(name string, data any)
	// Sessions 提供已保存会话摘要(用于 sessions 只读能力, 必须已脱敏)。
	Sessions func() []model.PluginSessionInfo
	// ClipboardSet / ClipboardGet 系统剪贴板读写(由 App 注入 Wails 运行时实现)。
	ClipboardSet func(text string) error
	ClipboardGet func() (string, error)
	// PythonPath 返回用户配置的 Python 可执行文件路径(留空自动探测; 仅 Python 脚本后端使用, JS 后端走内嵌 goja)。
	PythonPath func() string
	// NativeHandlers 原生插件处理器表: key 为清单 backend.entry 标识(如 crypto)。
	// 由宿主注入编译在主程序内的 Go 处理器, 原生插件调用时按 entry 查找。
	NativeHandlers map[string]NativeHandler
}

// pluginState 单个插件的持久化授权/启用状态。
type pluginState struct {
	Enabled     bool     `json:"enabled"`
	Approved    bool     `json:"approved"`
	Granted     []string `json:"granted,omitempty"`
	InstalledAt string   `json:"installedAt,omitempty"`
	// OpenLocations 用户对面板打开位置的覆盖设置: key 为 "插件id:面板id", value 为 tab 或 window。
	// 缺失或键不存在表示跟随插件清单声明(旧状态文件无此字段时自动为空, 完全兼容)。
	OpenLocations map[string]string `json:"openLocations,omitempty"`
}

// pluginStateFile plugins-state.json 结构。
type pluginStateFile struct {
	Plugins map[string]pluginState `json:"plugins"`
}

// pluginRecord 已安装插件的磁盘记录。
type pluginRecord struct {
	manifest    *manifest
	dir         string
	dataDir     string
	builtin     bool
	installedAt string
}

// stagingEntry 导入暂存(等待用户确认权限)。
type stagingEntry struct {
	dir      string // 暂存目录(已解压的插件内容)
	manifest *manifest
}

// Manager 插件管理器: 负责扫描/安装/授权/启停/调用/卸载与日志。
type Manager struct {
	opts Options

	pluginsDir string // <dataDir>/plugins
	dataRoot   string // <dataDir>/plugin-data
	stagingDir string // <dataDir>/plugins-staging
	workRoot   string // <dataDir>/plugin-work
	logDir     string // <dataDir>/logs/plugins
	statePath  string // <dataDir>/plugins-state.json

	mu      sync.Mutex
	initErr error
	closed  bool
	state   pluginStateFile
	records map[string]*pluginRecord
	procs   map[string]*pluginProcess
	lastErr map[string]string
	staging map[string]*stagingEntry
	// builtinIDs 内嵌内置示例插件的 id 集合(用于标记不可卸载)。
	builtinIDs map[string]bool
	seq        int
	// nativeHandlers 原生插件处理器表(key 为 backend.entry)。
	nativeHandlers map[string]NativeHandler

	// webMu 保护网页面板本地静态服务(127.0.0.1 随机端口, 按需启动)。
	webMu     sync.Mutex
	web       *pluginWebServer
	webClosed bool
}

// New 创建插件管理器: 创建目录、装载状态、同步内置示例插件并扫描已安装插件。
// 该方法不启动任何插件进程, 进程按首次调用/重启时按需启动。
func New(opts Options) *Manager {
	m := &Manager{
		opts:       opts,
		records:    make(map[string]*pluginRecord),
		procs:      make(map[string]*pluginProcess),
		lastErr:    make(map[string]string),
		staging:    make(map[string]*stagingEntry),
		builtinIDs: make(map[string]bool),
		state:      pluginStateFile{Plugins: make(map[string]pluginState)},
	}
	if len(opts.NativeHandlers) > 0 {
		m.nativeHandlers = make(map[string]NativeHandler, len(opts.NativeHandlers))
		for k, h := range opts.NativeHandlers {
			if h != nil {
				m.nativeHandlers[strings.TrimSpace(k)] = h
			}
		}
	}
	m.pluginsDir = filepath.Join(opts.DataDir, "plugins")
	m.dataRoot = filepath.Join(opts.DataDir, "plugin-data")
	m.stagingDir = filepath.Join(opts.DataDir, "plugins-staging")
	m.workRoot = filepath.Join(opts.DataDir, "plugin-work")
	m.logDir = filepath.Join(opts.DataDir, "logs", "plugins")
	m.statePath = filepath.Join(opts.DataDir, "plugins-state.json")

	if err := m.initDirs(); err != nil {
		m.initErr = err
		slog.Error("pluginx: 初始化目录失败", "err", err)
		return m
	}
	m.loadState()
	m.mu.Lock()
	changed := m.seedBuiltinLocked()
	m.scanLocked()
	if changed {
		if err := m.saveStateLocked(); err != nil {
			slog.Warn("pluginx: 保存初始状态失败", "err", err)
		}
	}
	m.mu.Unlock()
	// 清理上次异常退出遗留的导入暂存目录。
	m.cleanupStaging()
	return m
}

// initDirs 创建插件相关目录。
func (m *Manager) initDirs() error {
	if strings.TrimSpace(m.opts.DataDir) == "" {
		return errors.New("数据目录为空")
	}
	for _, d := range []string{m.pluginsDir, m.dataRoot, m.stagingDir, m.workRoot, m.logDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("创建目录 %s 失败: %w", d, err)
		}
	}
	return nil
}

// cleanupStaging 清空导入暂存目录(仅清理临时解压内容)。
func (m *Manager) cleanupStaging() {
	entries, err := os.ReadDir(m.stagingDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(m.stagingDir, e.Name()))
	}
}

// loadState 读取 plugins-state.json(文件不存在或损坏时使用空状态)。
func (m *Manager) loadState() {
	raw, err := os.ReadFile(m.statePath)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("pluginx: 读取插件状态失败", "err", err)
		}
		return
	}
	var sf pluginStateFile
	if err := json.Unmarshal(raw, &sf); err != nil {
		slog.Warn("pluginx: 插件状态文件解析失败, 按空状态处理", "err", err)
		return
	}
	if sf.Plugins == nil {
		sf.Plugins = make(map[string]pluginState)
	}
	m.state = sf
}

// saveStateLocked 原子写入 plugins-state.json(调用方需持有 m.mu)。
func (m *Manager) saveStateLocked() error {
	data, err := json.MarshalIndent(m.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.statePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, m.statePath)
}

// scanLocked 扫描插件安装目录, 重新构建已安装插件记录(调用方需持有 m.mu)。
func (m *Manager) scanLocked() {
	records := make(map[string]*pluginRecord)
	entries, err := os.ReadDir(m.pluginsDir)
	if err != nil {
		slog.Error("pluginx: 读取插件目录失败", "err", err)
		return
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(m.pluginsDir, e.Name())
		mf, err := readManifest(dir)
		if err != nil {
			slog.Warn("pluginx: 跳过无效插件目录", "dir", e.Name(), "err", err)
			continue
		}
		_, err = validateManifest(mf, diskEntryExists(dir))
		if err != nil {
			slog.Warn("pluginx: 插件清单校验失败, 已跳过", "dir", e.Name(), "err", err)
			continue
		}
		if _, dup := records[mf.ID]; dup {
			slog.Warn("pluginx: 插件 id 重复, 已跳过", "id", mf.ID, "dir", e.Name())
			continue
		}
		dataDir := filepath.Join(m.dataRoot, mf.ID)
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			slog.Warn("pluginx: 创建插件数据目录失败", "id", mf.ID, "err", err)
			continue
		}
		st := m.state.Plugins[mf.ID]
		records[mf.ID] = &pluginRecord{
			manifest:    mf,
			dir:         dir,
			dataDir:     dataDir,
			builtin:     m.builtinIDs[mf.ID],
			installedAt: st.InstalledAt,
		}
	}
	m.records = records
}

// diskEntryExists 返回校验插件入口是否存在于指定安装目录的检查函数。
func diskEntryExists(dir string) func(rel string) (bool, error) {
	return func(rel string) (bool, error) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		// 再次确保拼接结果仍位于插件目录内。
		relCheck, err := filepath.Rel(dir, full)
		if err != nil || strings.HasPrefix(relCheck, "..") {
			return false, errors.New("入口路径越界")
		}
		info, err := os.Stat(full)
		if err != nil {
			if os.IsNotExist(err) {
				return false, nil
			}
			return false, err
		}
		return !info.IsDir(), nil
	}
}

// stateForLocked 返回插件状态副本(调用方需持有 m.mu)。
func (m *Manager) stateLocked(id string) pluginState {
	st := m.state.Plugins[id]
	st.Granted = filterGranted(m.recordsPermissions(id), st.Granted)
	return st
}

// recordsPermissions 返回指定插件声明的权限(找不到时返回 nil)。
func (m *Manager) recordsPermissions(id string) []string {
	if rec, ok := m.records[id]; ok && rec != nil {
		return rec.manifest.Permissions
	}
	return nil
}

// effectiveApproved 判断插件是否已授权且覆盖当前清单声明的全部权限。
func effectiveApproved(st pluginState, declared []string) (bool, []string) {
	granted := filterGranted(declared, st.Granted)
	return st.Approved && coversPermissions(granted, declared), granted
}

// infoLocked 构建插件对外信息(调用方需持有 m.mu)。
func (m *Manager) infoLocked(rec *pluginRecord) model.PluginInfo {
	mf := rec.manifest
	info := manifestToInfo(mf)
	st := m.state.Plugins[mf.ID]
	approved, granted := effectiveApproved(st, mf.Permissions)
	info.GrantedPermissions = granted
	info.Approved = approved
	info.Enabled = st.Enabled && approved
	info.Builtin = rec.builtin
	info.Dir = rec.dir
	info.DataDir = rec.dataDir
	info.InstalledAt = st.InstalledAt
	if info.InstalledAt == "" {
		info.InstalledAt = rec.installedAt
	}
	// 为每个面板填充用户覆盖值与最终生效的打开位置(覆盖 > 清单声明 > tab)。
	for i := range info.Panels {
		p := &info.Panels[i]
		override := st.OpenLocations[openLocationStateKey(mf.ID, p.ID)]
		effective, clean := resolveOpenLocation(p.OpenLocation, override)
		p.OpenLocationOverride = clean
		p.EffectiveOpenLocation = effective
	}
	if proc, ok := m.procs[mf.ID]; ok && proc != nil && proc.alive() {
		info.Status = model.PluginStatusRunning
		info.PID = proc.pid()
		return info
	}
	switch {
	case !approved:
		info.Status = model.PluginStatusPending
	case !st.Enabled:
		info.Status = model.PluginStatusStopped
	case m.lastErr[mf.ID] != "":
		info.Status = model.PluginStatusError
		info.LastError = m.lastErr[mf.ID]
	default:
		info.Status = model.PluginStatusStopped
	}
	return info
}

// List 返回全部已安装插件信息(按内置优先、名称排序)。
func (m *Manager) List() ([]model.PluginInfo, error) {
	if m.initErr != nil {
		return nil, m.initErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.PluginInfo, 0, len(m.records))
	for _, rec := range m.records {
		out = append(out, m.infoLocked(rec))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Builtin != out[j].Builtin {
			return out[i].Builtin
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// PanelGet 返回指定插件面板的完整定义(要求插件已授权启用)。
func (m *Manager) PanelGet(pluginID, panelID string) (model.PluginPanelInfo, error) {
	if m.initErr != nil {
		return model.PluginPanelInfo{}, m.initErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.records[pluginID]
	if !ok {
		return model.PluginPanelInfo{}, fmt.Errorf("插件不存在: %s", pluginID)
	}
	info := m.infoLocked(rec)
	if !info.Approved || !info.Enabled {
		return model.PluginPanelInfo{}, errors.New("插件未启用，请先在插件管理中授权并启用")
	}
	st := m.state.Plugins[pluginID]
	for _, p := range rec.manifest.Contributes.Panels {
		if p.ID == panelID {
			// 面板上下文同样附带覆盖值与生效位置, 前端据此展示/切换打开方式。
			effective, clean := resolveOpenLocation(p.OpenLocation, st.OpenLocations[openLocationStateKey(pluginID, p.ID)])
			p.OpenLocationOverride = clean
			p.EffectiveOpenLocation = effective
			return model.PluginPanelInfo{
				PluginID:      pluginID,
				PluginName:    rec.manifest.Name,
				PluginVersion: rec.manifest.Version,
				Panel:         p,
			}, nil
		}
	}
	return model.PluginPanelInfo{}, fmt.Errorf("插件面板不存在: %s/%s", pluginID, panelID)
}

// openLocationStateKey 面板打开位置覆盖在插件状态中的存储键(按插件+面板区分)。
func openLocationStateKey(pluginID, panelID string) string {
	return pluginID + ":" + panelID
}

// resolveOpenLocation 计算面板最终生效的打开位置(用户覆盖 > 清单声明 > tab)。
// 返回生效位置与规范化后的覆盖值(未覆盖或覆盖值非法时为空串)。
func resolveOpenLocation(declared, override string) (effective, cleanOverride string) {
	switch override {
	case model.PluginOpenLocationTab, model.PluginOpenLocationWindow:
		return override, override
	}
	if declared == model.PluginOpenLocationWindow {
		return model.PluginOpenLocationWindow, ""
	}
	return model.PluginOpenLocationTab, ""
}

// SetOpenLocation 设置插件面板的打开位置覆盖:
// location 为空串表示清除覆盖、恢复跟随清单声明; 仅支持 tab(标签页) 与 window(独立窗口)。
func (m *Manager) SetOpenLocation(pluginID, panelID, location string) error {
	if m.initErr != nil {
		return m.initErr
	}
	loc := strings.ToLower(strings.TrimSpace(location))
	switch loc {
	case "", model.PluginOpenLocationTab, model.PluginOpenLocationWindow:
	default:
		return fmt.Errorf("不支持的打开位置: %q（仅支持 tab 或 window，留空恢复跟随插件声明）", location)
	}
	m.mu.Lock()
	rec, ok := m.records[pluginID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("插件不存在: %s", pluginID)
	}
	found := false
	for _, p := range rec.manifest.Contributes.Panels {
		if p.ID == panelID {
			found = true
			break
		}
	}
	if !found {
		m.mu.Unlock()
		return fmt.Errorf("插件面板不存在: %s/%s", pluginID, panelID)
	}
	_, existed := m.state.Plugins[pluginID]
	st := m.state.Plugins[pluginID]
	key := openLocationStateKey(pluginID, panelID)
	if loc == "" {
		if !existed {
			m.mu.Unlock()
			slog.Info("pluginx: 面板打开位置已恢复跟随声明", "plugin", pluginID, "panel", panelID)
			return nil
		}
		delete(st.OpenLocations, key)
		if len(st.OpenLocations) == 0 {
			st.OpenLocations = nil
		}
	} else {
		if st.OpenLocations == nil {
			st.OpenLocations = make(map[string]string)
		}
		st.OpenLocations[key] = loc
	}
	m.state.Plugins[pluginID] = st
	err := m.saveStateLocked()
	m.mu.Unlock()
	if err != nil {
		return fmt.Errorf("保存插件状态失败: %w", err)
	}
	slog.Info("pluginx: 设置面板打开位置", "plugin", pluginID, "panel", panelID, "location", loc)
	return nil
}

// emitStatus 推送插件状态变化事件(不持有管理器锁)。
func (m *Manager) emitStatus(id, status, errMsg string) {
	if m.opts.Emit == nil {
		return
	}
	m.opts.Emit(events.PluginStatus, model.PluginStatusPayload{ID: id, Status: status, Error: errMsg})
}

// ApproveAndEnable 确认插件申请的权限并启用。v1 要求授权清单声明的全部权限。
func (m *Manager) ApproveAndEnable(id string, granted []string) (model.PluginInfo, error) {
	if m.initErr != nil {
		return model.PluginInfo{}, m.initErr
	}
	m.mu.Lock()
	rec, ok := m.records[id]
	if !ok {
		m.mu.Unlock()
		return model.PluginInfo{}, fmt.Errorf("插件不存在: %s", id)
	}
	declared := rec.manifest.Permissions
	declaredMap := declaredSet(declared)
	for _, g := range granted {
		if !declaredMap[g] {
			m.mu.Unlock()
			return model.PluginInfo{}, fmt.Errorf("授权项未在插件清单中声明: %s", g)
		}
	}
	clean := filterGranted(declared, granted)
	if !coversPermissions(clean, declared) {
		var missing []string
		cleanMap := declaredSet(clean)
		for _, d := range declared {
			if !cleanMap[d] {
				missing = append(missing, d)
			}
		}
		m.mu.Unlock()
		return model.PluginInfo{}, fmt.Errorf("需授权全部声明权限后才能启用（缺少: %s）", strings.Join(missing, "、"))
	}
	// 权限变化时先停止可能运行的旧进程, 下次调用按新权限重新启动。
	oldProc := m.procs[id]
	delete(m.procs, id)
	wasRunning := oldProc != nil && oldProc.alive()
	st := m.state.Plugins[id]
	st.Approved = true
	st.Enabled = true
	st.Granted = clean
	if st.InstalledAt == "" {
		st.InstalledAt = time.Now().Format(time.RFC3339)
	}
	m.state.Plugins[id] = st
	delete(m.lastErr, id)
	err := m.saveStateLocked()
	info := m.infoLocked(rec)
	m.mu.Unlock()
	if wasRunning && oldProc != nil {
		oldProc.terminate()
	}
	if err != nil {
		return model.PluginInfo{}, fmt.Errorf("保存插件状态失败: %w", err)
	}
	slog.Info("pluginx: 插件已授权启用", "id", id, "permissions", clean)
	m.emitStatus(id, info.Status, "")
	return info, nil
}

// SetEnabled 启用/禁用已授权插件。禁用会立即停止插件进程。
func (m *Manager) SetEnabled(id string, enabled bool) error {
	if m.initErr != nil {
		return m.initErr
	}
	m.mu.Lock()
	rec, ok := m.records[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("插件不存在: %s", id)
	}
	st := m.state.Plugins[id]
	approved, granted := effectiveApproved(st, rec.manifest.Permissions)
	if enabled && !approved {
		m.mu.Unlock()
		return errors.New("插件尚未授权，请先确认权限并启用")
	}
	st.Enabled = enabled
	if enabled && len(st.Granted) == 0 {
		st.Granted = granted
	}
	m.state.Plugins[id] = st
	if enabled {
		delete(m.lastErr, id)
	}
	var proc *pluginProcess
	if !enabled {
		proc = m.procs[id]
		delete(m.procs, id)
	}
	err := m.saveStateLocked()
	status := model.PluginStatusStopped
	if enabled {
		status = m.infoLocked(rec).Status
	}
	m.mu.Unlock()
	if proc != nil {
		proc.terminate()
	}
	if err != nil {
		return fmt.Errorf("保存插件状态失败: %w", err)
	}
	slog.Info("pluginx: 插件启停", "id", id, "enabled", enabled)
	m.emitStatus(id, status, "")
	return nil
}

// Restart 重启插件进程(立即启动, 便于发现启动错误)。
func (m *Manager) Restart(id string) error {
	if m.initErr != nil {
		return m.initErr
	}
	m.mu.Lock()
	rec, ok := m.records[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("插件不存在: %s", id)
	}
	info := m.infoLocked(rec)
	if !info.Approved || !info.Enabled {
		m.mu.Unlock()
		return errors.New("插件未启用，无法重启")
	}
	old := m.procs[id]
	delete(m.procs, id)
	m.mu.Unlock()
	if old != nil {
		old.terminate()
	}
	if _, err := m.ensureProcess(rec); err != nil {
		return err
	}
	return nil
}

// Uninstall 卸载插件。内置示例插件不允许卸载(可禁用); deleteData 为 true 时一并删除插件私有数据。
func (m *Manager) Uninstall(id string, deleteData bool) error {
	if m.initErr != nil {
		return m.initErr
	}
	m.mu.Lock()
	rec, ok := m.records[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("插件不存在: %s", id)
	}
	if rec.builtin {
		m.mu.Unlock()
		return errors.New("内置示例插件不支持卸载，如需停用请将其禁用")
	}
	proc := m.procs[id]
	delete(m.procs, id)
	m.mu.Unlock()
	if proc != nil {
		proc.terminate()
	}
	if err := os.RemoveAll(rec.dir); err != nil {
		return fmt.Errorf("删除插件目录失败: %w", err)
	}
	m.mu.Lock()
	delete(m.records, id)
	delete(m.state.Plugins, id)
	delete(m.lastErr, id)
	err := m.saveStateLocked()
	m.mu.Unlock()
	var dataErr error
	if deleteData {
		if e := os.RemoveAll(rec.dataDir); e != nil {
			dataErr = fmt.Errorf("删除插件数据目录失败: %w", e)
		}
	}
	if err != nil {
		return fmt.Errorf("保存插件状态失败: %w", err)
	}
	slog.Info("pluginx: 插件已卸载", "id", id, "deleteData", deleteData)
	m.emitStatus(id, "removed", "")
	return dataErr
}

// Logs 读取插件日志尾部(最多 limit 行, 默认 300, 最大 1000)。
func (m *Manager) Logs(id string, lines int) (string, error) {
	if m.initErr != nil {
		return "", m.initErr
	}
	m.mu.Lock()
	_, ok := m.records[id]
	m.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("插件不存在: %s", id)
	}
	if lines <= 0 {
		lines = 300
	}
	if lines > 1000 {
		lines = 1000
	}
	return readLogTail(m.logPath(id), lines), nil
}

// Shutdown 停止全部插件进程(应用退出时调用)。
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.closed = true
	procs := make([]*pluginProcess, 0, len(m.procs))
	for _, p := range m.procs {
		if p != nil {
			procs = append(procs, p)
		}
	}
	m.procs = make(map[string]*pluginProcess)
	m.mu.Unlock()
	for _, p := range procs {
		p.terminate()
	}
	for _, p := range procs {
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
		}
	}
	// 关闭网页面板本地静态服务(应用退出后不再提供任何插件网页资源)。
	m.shutdownWebServer()
}

// ensureProcess 获取或启动插件进程(调用前不持锁)。
func (m *Manager) ensureProcess(rec *pluginRecord) (*pluginProcess, error) {
	id := rec.manifest.ID
	m.mu.Lock()
	if m.initErr != nil {
		err := m.initErr
		m.mu.Unlock()
		return nil, err
	}
	if m.closed {
		m.mu.Unlock()
		return nil, errors.New("应用正在退出，插件不可用")
	}
	if cur, ok := m.records[id]; !ok || cur != rec {
		m.mu.Unlock()
		return nil, fmt.Errorf("插件不存在: %s", id)
	}
	st := m.state.Plugins[id]
	approved, granted := effectiveApproved(st, rec.manifest.Permissions)
	if !approved {
		m.mu.Unlock()
		return nil, errors.New("插件尚未授权，请先确认权限并启用")
	}
	if !st.Enabled {
		m.mu.Unlock()
		return nil, errors.New("插件已禁用，请先启用")
	}
	if p, ok := m.procs[id]; ok && p != nil && p.alive() {
		m.mu.Unlock()
		return p, nil
	}
	p, err := m.startProcessLocked(rec, granted)
	if err != nil {
		m.lastErr[id] = err.Error()
		m.mu.Unlock()
		slog.Warn("pluginx: 启动插件失败", "id", id, "err", err)
		m.emitStatus(id, model.PluginStatusError, err.Error())
		return nil, fmt.Errorf("启动插件失败: %w", err)
	}
	m.procs[id] = p
	delete(m.lastErr, id)
	m.mu.Unlock()
	if p.js != nil {
		slog.Info("pluginx: 插件 JS 运行时已启动", "id", id)
	} else if p.native != nil {
		slog.Info("pluginx: 原生插件运行时已启动", "id", id, "handler", rec.manifest.Backend.Entry)
	} else {
		slog.Info("pluginx: 插件进程已启动", "id", id, "pid", p.pid())
	}
	m.emitStatus(id, model.PluginStatusRunning, "")
	return p, nil
}

// handleProcessExit 进程退出回调: 清理映射与待响应请求, 记录错误并推送状态。
func (m *Manager) handleProcessExit(p *pluginProcess, err error) {
	m.mu.Lock()
	if cur, ok := m.procs[p.id]; ok && cur == p {
		delete(m.procs, p.id)
		status := model.PluginStatusStopped
		msg := ""
		if !p.stopping.Load() && err != nil {
			// 非主动停止的异常退出: 记录最近 stderr 便于排查。
			tail := p.stderrTailText()
			if tail != "" {
				msg = fmt.Sprintf("插件进程异常退出: %v（%s）", err, tail)
			} else {
				msg = fmt.Sprintf("插件进程异常退出: %v", err)
			}
			m.lastErr[p.id] = msg
			status = model.PluginStatusError
		}
		m.mu.Unlock()
		if msg != "" {
			slog.Warn("pluginx: 插件进程异常退出", "id", p.id, "err", err, "tail", p.stderrTailText())
		}
		m.emitStatus(p.id, status, msg)
		return
	}
	m.mu.Unlock()
}

// resolvePython 根据配置或 PATH 解析 Python 3 可执行文件。
func (m *Manager) resolvePython() (string, error) {
	if m.opts.PythonPath != nil {
		if custom := strings.TrimSpace(m.opts.PythonPath()); custom != "" {
			path, err := exec.LookPath(custom)
			if err != nil {
				return "", fmt.Errorf("配置的 Python 路径不可用: %s", custom)
			}
			return path, nil
		}
	}
	for _, name := range []string{"python", "python3"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("未找到 Python 3 运行环境，请安装 Python 并在 设置 → 全局设置 → 插件 中配置 Python 路径")
}

// startProcessLocked 解析命令并启动插件后端进程(调用方需持有 m.mu)。
func (m *Manager) startProcessLocked(rec *pluginRecord, granted []string) (*pluginProcess, error) {
	mf := rec.manifest
	// 内嵌 JS 后端: 不启动外部进程, 由 goja 引擎在宿主进程内解释执行脚本。
	if mf.Backend.Type == "script" && mf.Backend.Runtime == "js" {
		return m.startJSProcessLocked(rec, granted)
	}
	// 原生 Go 后端: 不启动外部进程, 由主程序内注册的处理器直接执行。
	if mf.Backend.Type == "native" {
		return m.startNativeProcessLocked(rec, granted)
	}
	entryPath := filepath.Join(rec.dir, filepath.FromSlash(mf.Backend.Entry))
	workDir := filepath.Join(m.workRoot, mf.ID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建插件工作目录失败: %w", err)
	}
	var cmd *exec.Cmd
	switch mf.Backend.Type {
	case "exec":
		args := append([]string{}, mf.Backend.Args...)
		cmd = exec.Command(entryPath, args...)
	case "script":
		py, err := m.resolvePython()
		if err != nil {
			return nil, err
		}
		args := append([]string{}, mf.Backend.Args...)
		args = append(args, entryPath)
		cmd = exec.Command(py, args...)
	default:
		return nil, fmt.Errorf("未知后端类型: %s", mf.Backend.Type)
	}
	cmd.Dir = workDir
	// 仅注入编码相关环境变量, 不注入私有数据目录(插件只能通过宿主 storage 能力访问数据)。
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUNBUFFERED=1", "PYTHONUTF8=1")
	configurePluginCmd(cmd)
	configurePluginOutput(cmd)

	// 手工创建管道并把父进程侧句柄交给 process 管理: 进程退出后读端立即 EOF,
	// 不受 cmd.Wait 关闭 StdoutPipe 时序影响, 子进程继承句柄时也能由超时强制收尾。
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("创建标准输入管道失败: %w", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		return nil, fmt.Errorf("创建标准输出管道失败: %w", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		_ = outR.Close()
		_ = outW.Close()
		return nil, fmt.Errorf("创建标准错误管道失败: %w", err)
	}
	cmd.Stdin = inR
	cmd.Stdout = outW
	cmd.Stderr = errW
	logFile, err := openPluginLog(m.logPath(mf.ID))
	if err != nil {
		closeFiles(inR, inW, outR, outW, errR, errW)
		return nil, fmt.Errorf("打开插件日志失败: %w", err)
	}
	if err := cmd.Start(); err != nil {
		closeFiles(inR, inW, outR, outW, errR, errW)
		_ = logFile.Close()
		return nil, fmt.Errorf("无法启动插件命令: %w", err)
	}
	// 启动成功后父进程关闭子进程侧句柄。
	_ = inR.Close()
	_ = outW.Close()
	_ = errW.Close()
	p := newPluginProcess(m, rec, granted, cmd, inW, outR, errR, logFile)
	p.readWG.Add(2)
	go p.readStdout()
	go p.readStderr()
	go p.wait()
	p.logf("插件进程已启动 pid=%d adapter=%s entry=%s", p.pid(), mf.Backend.Type, mf.Backend.Entry)
	return p, nil
}

// closeFiles 批量关闭文件句柄(启动失败清理用)。
func closeFiles(files ...*os.File) {
	for _, f := range files {
		if f != nil {
			_ = f.Close()
		}
	}
}

// newStagingID 生成导入暂存随机标识。
func newStagingID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
