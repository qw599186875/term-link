package app

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"termlink/backend/events"
	"termlink/backend/model"
)

const (
	// sftpEditPollInterval 本地副本变更检测间隔。
	sftpEditPollInterval = 800 * time.Millisecond
	// sftpEditDebounce 本地连续修改的防抖时间(停止修改后才同步)。
	sftpEditDebounce = 1200 * time.Millisecond
	// sftpEditRetention 临时副本保留时间, 启动时清理更早的目录。
	sftpEditRetention = 7 * 24 * time.Hour
)

// editSession 单个外部编辑会话的运行态。
type editSession struct {
	mu           sync.Mutex
	info         model.SftpEditSession
	observedMod  time.Time
	observedSize int64
	changedAt    time.Time
	// paused 冲突后暂停自动同步, 等待用户选择覆盖/重新加载。
	paused  bool
	syncing bool
	closed  bool
	stopCh  chan struct{}
	doneCh  chan struct{}
}

// sftpEditManager 本机编辑器编辑会话管理:
// 远端文件落地为本地临时副本, 轮询副本变更并防抖同步回远端。
type sftpEditManager struct {
	mu       sync.Mutex
	sessions map[string]*editSession
	emit     events.Emitter
	dataDir  string
	settings func() model.AppSettings
	readText func(connID, remotePath string, maxBytes int64) (model.SftpTextFile, error)
	saveText func(req model.SftpSaveRequest) (model.SftpSaveResult, error)
	// open 唤起编辑器(默认按设置选择外部编辑器/系统默认; 单测可替换)。
	open     func(localPath string) error
	poll     time.Duration
	debounce time.Duration
}

func newSftpEditManager(
	emit events.Emitter,
	dataDir string,
	settings func() model.AppSettings,
	readText func(string, string, int64) (model.SftpTextFile, error),
	saveText func(model.SftpSaveRequest) (model.SftpSaveResult, error),
) *sftpEditManager {
	if emit == nil {
		emit = events.NopEmitter
	}
	m := &sftpEditManager{
		sessions: make(map[string]*editSession),
		emit:     emit,
		dataDir:  dataDir,
		settings: settings,
		readText: readText,
		saveText: saveText,
		poll:     sftpEditPollInterval,
		debounce: sftpEditDebounce,
	}
	m.open = m.openExternal
	return m
}

/** ---------- 对外方法(绑定在 App 上) ---------- */

// SftpEditBegin 开始用本机编辑器编辑远端文件: 下载到本地临时副本并启动编辑器。
// 同一连接 + 同一远端路径已有会话时直接返回该会话。
func (a *App) SftpEditBegin(connectionID, sessionID, remotePath string) (model.SftpEditSession, error) {
	if a.sftpEdits == nil {
		return model.SftpEditSession{}, errNoService
	}
	return a.sftpEdits.Begin(connectionID, sessionID, remotePath)
}

// SftpEditList 当前全部外部编辑会话。
func (a *App) SftpEditList() []model.SftpEditSession {
	if a.sftpEdits == nil {
		return nil
	}
	return a.sftpEdits.List()
}

// SftpEditSync 立即同步本地副本到远端; force=true 时跳过冲突检测覆盖远端。
func (a *App) SftpEditSync(id string, force bool) (model.SftpEditSession, error) {
	if a.sftpEdits == nil {
		return model.SftpEditSession{}, errNoService
	}
	return a.sftpEdits.Sync(id, force)
}

// SftpEditReload 用远端内容覆盖本地副本(冲突时放弃本地修改)。
func (a *App) SftpEditReload(id string) (model.SftpEditSession, error) {
	if a.sftpEdits == nil {
		return model.SftpEditSession{}, errNoService
	}
	return a.sftpEdits.Reload(id)
}

// SftpEditReopen 再次用本机编辑器打开本地副本(编辑器被关掉后使用)。
func (a *App) SftpEditReopen(id string) error {
	if a.sftpEdits == nil {
		return errNoService
	}
	return a.sftpEdits.Reopen(id)
}

// SftpEditClose 结束编辑: 停止轮询并删除本地临时副本。
func (a *App) SftpEditClose(id string) error {
	if a.sftpEdits == nil {
		return errNoService
	}
	return a.sftpEdits.Close(id)
}

// ShutdownExternalEdits 应用退出: 停止所有轮询但保留临时文件(编辑器可能仍打开)。
func (a *App) ShutdownExternalEdits() {
	if a.sftpEdits != nil {
		a.sftpEdits.Shutdown()
	}
}

/** ---------- 管理器实现 ---------- */

// Begin 下载远端文件到本地临时副本并唤起编辑器。
func (m *sftpEditManager) Begin(connID, sessionID, remotePath string) (model.SftpEditSession, error) {
	if connID == "" || remotePath == "" {
		return model.SftpEditSession{}, errors.New("编辑参数不完整")
	}
	m.mu.Lock()
	for _, s := range m.sessions {
		s.mu.Lock()
		same := !s.closed && s.info.ConnID == connID && s.info.RemotePath == remotePath
		info := s.info
		s.mu.Unlock()
		if same {
			m.mu.Unlock()
			return info, nil
		}
	}
	m.mu.Unlock()

	file, err := m.readText(connID, remotePath, m.maxBytes())
	if err != nil {
		return model.SftpEditSession{}, err
	}
	id := fmt.Sprintf("edit-%d", time.Now().UnixNano())
	dir := filepath.Join(m.dataDir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return model.SftpEditSession{}, fmt.Errorf("创建编辑临时目录失败: %w", err)
	}
	localPath := filepath.Join(dir, safeLocalName(remotePath))
	if err := os.WriteFile(localPath, []byte(file.Content), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return model.SftpEditSession{}, fmt.Errorf("写入本地副本失败: %w", err)
	}

	s := &editSession{
		info: model.SftpEditSession{
			ID:             id,
			ConnID:         connID,
			SessionID:      sessionID,
			RemotePath:     remotePath,
			LocalPath:      localPath,
			Status:         model.SftpEditEditing,
			RemoteModified: file.Modified,
			Size:           file.Size,
			Bom:            file.Bom,
			Crlf:           file.Crlf,
		},
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	if fi, err := os.Stat(localPath); err == nil {
		s.observedMod = fi.ModTime()
		s.observedSize = fi.Size()
		s.info.LocalModified = fi.ModTime().Format(time.RFC3339)
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	go m.pollLoop(s)

	slog.Info("sftp-edit: 开始编辑", "path", remotePath, "local", localPath, "size", file.Size)
	if err := m.open(localPath); err != nil {
		info, _ := m.failStatus(s, "启动编辑器失败: "+err.Error())
		return info, nil
	}
	return m.snapshot(s), nil
}

// List 返回全部会话快照(按远端路径排序)。
func (m *sftpEditManager) List() []model.SftpEditSession {
	m.mu.Lock()
	list := make([]*editSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.Unlock()
	out := make([]model.SftpEditSession, 0, len(list))
	for _, s := range list {
		out = append(out, m.snapshot(s))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RemotePath < out[j].RemotePath })
	return out
}

// Sync 立即把本地副本同步回远端。
func (m *sftpEditManager) Sync(id string, force bool) (model.SftpEditSession, error) {
	s, err := m.get(id)
	if err != nil {
		return model.SftpEditSession{}, err
	}
	return m.syncSession(s, force)
}

// Reload 用远端内容覆盖本地副本(冲突时放弃本地修改)。
func (m *sftpEditManager) Reload(id string) (model.SftpEditSession, error) {
	s, err := m.get(id)
	if err != nil {
		return model.SftpEditSession{}, err
	}
	s.mu.Lock()
	if s.closed {
		info := s.info
		s.mu.Unlock()
		return info, errors.New("编辑会话已结束")
	}
	if s.syncing {
		info := s.info
		s.mu.Unlock()
		return info, errors.New("正在同步, 请稍后重试")
	}
	localPath := s.info.LocalPath
	connID, remotePath := s.info.ConnID, s.info.RemotePath
	s.mu.Unlock()

	file, err := m.readText(connID, remotePath, m.maxBytes())
	if err != nil {
		info, _ := m.failStatus(s, "重新加载失败: "+err.Error())
		return info, nil
	}
	if err := os.WriteFile(localPath, []byte(file.Content), 0o600); err != nil {
		info, _ := m.failStatus(s, "写入本地副本失败: "+err.Error())
		return info, nil
	}
	s.mu.Lock()
	s.info.RemoteModified = file.Modified
	s.info.Size = file.Size
	s.info.Bom = file.Bom
	s.info.Crlf = file.Crlf
	s.info.Status = model.SftpEditEditing
	s.info.Error = ""
	s.info.LastSync = time.Now().Format(time.RFC3339)
	if fi, err := os.Stat(localPath); err == nil {
		s.observedMod = fi.ModTime()
		s.observedSize = fi.Size()
		s.info.LocalModified = fi.ModTime().Format(time.RFC3339)
	}
	s.changedAt = time.Time{}
	s.paused = false
	info := s.info
	s.mu.Unlock()
	m.emitStatus(info)
	slog.Info("sftp-edit: 已重新加载远端内容", "path", remotePath)
	return info, nil
}

// Reopen 再次打开本地副本。
func (m *sftpEditManager) Reopen(id string) error {
	s, err := m.get(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("编辑会话已结束")
	}
	localPath := s.info.LocalPath
	s.mu.Unlock()
	if _, err := os.Stat(localPath); err != nil {
		return errors.New("本地副本已丢失, 请结束编辑后重新打开")
	}
	if err := m.open(localPath); err != nil {
		return fmt.Errorf("启动编辑器失败: %w", err)
	}
	s.mu.Lock()
	s.info.Status = model.SftpEditEditing
	s.info.Error = ""
	info := s.info
	s.mu.Unlock()
	m.emitStatus(info)
	return nil
}

// Close 结束会话: 停止轮询并删除本地临时目录。
func (m *sftpEditManager) Close(id string) error {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.stopCh)
	}
	localPath := s.info.LocalPath
	s.mu.Unlock()
	// 等轮询退出后再删目录, 避免正在读取本地副本时被删除。
	select {
	case <-s.doneCh:
	case <-time.After(3 * time.Second):
	}
	if err := os.RemoveAll(filepath.Dir(localPath)); err != nil {
		slog.Warn("sftp-edit: 删除临时目录失败", "dir", filepath.Dir(localPath), "err", err)
	}
	return nil
}

// Shutdown 应用退出: 停轮询但不删除临时文件。
func (m *sftpEditManager) Shutdown() {
	m.mu.Lock()
	list := make([]*editSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.Unlock()
	for _, s := range list {
		s.mu.Lock()
		if !s.closed {
			s.closed = true
			close(s.stopCh)
		}
		s.mu.Unlock()
	}
}

// CleanupOld 启动时清理超过保留期的临时副本目录。
func (m *sftpEditManager) CleanupOld() {
	entries, err := os.ReadDir(m.dataDir)
	if err != nil {
		return
	}
	cut := time.Now().Add(-sftpEditRetention)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(cut) {
			continue
		}
		dir := filepath.Join(m.dataDir, e.Name())
		if err := os.RemoveAll(dir); err != nil {
			slog.Warn("sftp-edit: 清理过期临时目录失败", "dir", dir, "err", err)
			continue
		}
		slog.Info("sftp-edit: 已清理过期临时目录", "dir", dir)
	}
}

/** ---------- 内部实现 ---------- */

func (m *sftpEditManager) get(id string) (*editSession, error) {
	m.mu.Lock()
	s := m.sessions[id]
	m.mu.Unlock()
	if s == nil {
		return nil, errors.New("编辑会话不存在")
	}
	return s, nil
}

func (m *sftpEditManager) snapshot(s *editSession) model.SftpEditSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info
}

func (m *sftpEditManager) emitStatus(info model.SftpEditSession) {
	m.emit.Emit(events.SftpEditStatus, info)
}

// pollLoop 周期检测本地副本变更, 防抖后自动同步。
func (m *sftpEditManager) pollLoop(s *editSession) {
	defer close(s.doneCh)
	t := time.NewTicker(m.poll)
	defer t.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case now := <-t.C:
			m.tick(s, now)
		}
	}
}

// tick 单次轮询: 记录变更时间, 停止修改超过防抖时间后触发同步。
func (m *sftpEditManager) tick(s *editSession, now time.Time) {
	s.mu.Lock()
	if s.closed || s.paused || s.syncing {
		s.mu.Unlock()
		return
	}
	fi, err := os.Stat(s.info.LocalPath)
	if err != nil {
		s.mu.Unlock()
		return
	}
	if !fi.ModTime().Equal(s.observedMod) || fi.Size() != s.observedSize {
		s.observedMod = fi.ModTime()
		s.observedSize = fi.Size()
		s.info.LocalModified = fi.ModTime().Format(time.RFC3339)
		s.changedAt = now
		s.mu.Unlock()
		return
	}
	if s.changedAt.IsZero() || now.Sub(s.changedAt) < m.debounce {
		s.mu.Unlock()
		return
	}
	s.changedAt = time.Time{}
	s.mu.Unlock()
	_, _ = m.syncSession(s, false)
}

// syncSession 同步一次: 读取本地副本 → 按原 BOM/CRLF 还原 → 冲突检测后写远端。
func (m *sftpEditManager) syncSession(s *editSession, force bool) (model.SftpEditSession, error) {
	s.mu.Lock()
	if s.closed {
		info := s.info
		s.mu.Unlock()
		return info, errors.New("编辑会话已结束")
	}
	if s.syncing {
		info := s.info
		s.mu.Unlock()
		return info, nil
	}
	s.syncing = true
	s.paused = false
	s.info.Status = model.SftpEditSyncing
	pre := s.info
	s.mu.Unlock()
	m.emitStatus(pre)

	info, err := m.doSync(s, force)

	s.mu.Lock()
	s.syncing = false
	s.mu.Unlock()
	return info, err
}

// doSync 实际执行同步; 冲突时暂停自动同步并保留基线, 等待用户决策。
func (m *sftpEditManager) doSync(s *editSession, force bool) (model.SftpEditSession, error) {
	info := m.snapshot(s)
	fi, statErr := os.Stat(info.LocalPath)
	data, err := os.ReadFile(info.LocalPath)
	if err != nil {
		return m.failStatus(s, "读取本地副本失败: "+err.Error())
	}
	limit := m.maxBytes()
	if int64(len(data)) > limit {
		return m.failStatus(s, fmt.Sprintf("文件过大(%s), 超过同步上限 %s", textSize(int64(len(data))), textSize(limit)))
	}
	content, _, _, err := decodeText(data)
	if err != nil {
		return m.failStatus(s, err.Error())
	}
	// 会话可能在读取本地副本期间被关闭: 不再写远端。
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return info, errors.New("编辑会话已结束")
	}
	res, err := m.saveText(model.SftpSaveRequest{
		ConnID:           info.ConnID,
		RemotePath:       info.RemotePath,
		Content:          content,
		ExpectedModified: info.RemoteModified,
		ExpectedSize:     info.Size,
		Bom:              info.Bom,
		Crlf:             info.Crlf,
		Force:            force,
	})
	if err != nil {
		return m.failStatus(s, "同步失败: "+err.Error())
	}
	if res.Conflict {
		s.mu.Lock()
		s.paused = true
		s.changedAt = time.Time{}
		s.info.Status = model.SftpEditConflict
		s.info.Error = res.Message
		info = s.info
		s.mu.Unlock()
		m.emitStatus(info)
		slog.Warn("sftp-edit: 同步冲突", "path", info.RemotePath)
		return info, nil
	}
	s.mu.Lock()
	s.info.Status = model.SftpEditSynced
	s.info.Error = ""
	s.info.RemoteModified = res.Modified
	s.info.Size = res.Size
	s.info.LastSync = time.Now().Format(time.RFC3339)
	s.changedAt = time.Time{}
	if statErr == nil && fi != nil {
		s.observedMod = fi.ModTime()
		s.observedSize = fi.Size()
		s.info.LocalModified = fi.ModTime().Format(time.RFC3339)
	}
	info = s.info
	s.mu.Unlock()
	m.emitStatus(info)
	slog.Info("sftp-edit: 已同步", "path", info.RemotePath, "size", info.Size)
	return info, nil
}

// failStatus 标记失败并推送状态; 清空待同步时间, 等用户再次修改或手动重试。
func (m *sftpEditManager) failStatus(s *editSession, msg string) (model.SftpEditSession, error) {
	s.mu.Lock()
	s.info.Status = model.SftpEditFailed
	s.info.Error = msg
	s.changedAt = time.Time{}
	info := s.info
	s.mu.Unlock()
	m.emitStatus(info)
	slog.Error("sftp-edit: 操作失败", "path", info.RemotePath, "err", msg)
	return info, errors.New(msg)
}

// openExternal 用配置的外部编辑器或系统默认程序打开本地副本。
func (m *sftpEditManager) openExternal(localPath string) error {
	editor := strings.TrimSpace(m.settings().EditorPath)
	var cmd *exec.Cmd
	if editor != "" {
		cmd = exec.Command(editor, localPath)
	} else {
		cmd = exec.Command("cmd", "/c", "start", "", localPath)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// maxBytes 当前允许在线编辑的文件大小上限(1MB-20MB)。
func (m *sftpEditManager) maxBytes() int64 {
	n := int64(m.settings().SftpEditorMaxBytes)
	if n <= 0 {
		n = sftpTextDefaultMaxBytes
	}
	if n < 1<<20 {
		n = 1 << 20
	}
	if n > 20<<20 {
		n = 20 << 20
	}
	return n
}

// safeLocalName 远端文件名 → 本地合法文件名(保留扩展名, 替换 Windows 非法字符, 限长)。
func safeLocalName(remotePath string) string {
	base := path.Base(strings.TrimSuffix(remotePath, "/"))
	if base == "." || base == "/" || base == "" {
		base = "file.txt"
	}
	clean := strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, base)
	clean = strings.TrimRight(clean, ". ")
	if clean == "" {
		clean = "file.txt"
	}
	name, ext := clean, path.Ext(clean)
	if ext != "" {
		name = strings.TrimSuffix(clean, ext)
	}
	if utf8.RuneCountInString(ext) > 16 {
		name, ext = clean, ""
	}
	if rs := []rune(name); len(rs) > 64 {
		name = string(rs[:64])
	}
	out := name + ext
	if out == "" {
		out = "file.txt"
	}
	return out
}
