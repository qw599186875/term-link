package app

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"

	"termlink/backend/events"
	"termlink/backend/vncx"
)

// vncSession 单个内置 VNC 会话(按标签级 connectionId 唯一)。
type vncSession struct {
	connID    string
	sessionID string
	client    *vncx.Client
	closed    atomic.Bool
}

// vncManager 管理全部内置 VNC(RFB) 连接; 事件经 Wails 广播给前端。
type vncManager struct {
	mu      sync.Mutex
	items   map[string]*vncSession
	emitter events.Emitter
}

func newVncManager(emitter events.Emitter) *vncManager {
	return &vncManager{items: make(map[string]*vncSession), emitter: emitter}
}

func (m *vncManager) emit(name string, payload any) {
	if m.emitter != nil {
		m.emitter.Emit(name, payload)
	}
}

func (m *vncManager) get(connID string) *vncSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.items[connID]
}

// removeIf 仅当映射仍指向 s 时移除, 避免重连时旧会话收尾误删新会话。
func (m *vncManager) removeIf(s *vncSession) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.items[s.connID] != s {
		return false
	}
	delete(m.items, s.connID)
	return true
}

// CloseAll 关闭全部 VNC 连接(应用退出时调用)。
func (m *vncManager) CloseAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	list := make([]*vncSession, 0, len(m.items))
	for _, s := range m.items {
		list = append(list, s)
	}
	m.items = make(map[string]*vncSession)
	m.mu.Unlock()
	for _, s := range list {
		s.closed.Store(true)
		s.client.Close()
	}
}

// VncConnect 建立内置 VNC 连接并开始接收帧更新。
// connID 为标签级连接 id(事件按该 id 过滤); sessionID 非空时会话配置补齐缺失的主机/端口/密码。
// 连接/握手同步完成: 成功返回 nil 并通过 vnc-status(connected) 通知; 失败返回错误原因。
func (a *App) VncConnect(connID, sessionID string, req vncx.ConnectRequest) error {
	if a.vnc == nil {
		return errNoService
	}
	connID = strings.TrimSpace(connID)
	if connID == "" {
		return errors.New("VNC 连接 id 为空")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID != "" {
		if conn, err := a.resolveSessionConn(sessionID); err == nil {
			if strings.TrimSpace(req.Host) == "" {
				req.Host = conn.Host
			}
			if req.Port == 0 {
				req.Port = int(conn.Port)
			}
			if strings.TrimSpace(req.Username) == "" {
				req.Username = conn.Username
			}
			if req.Password == "" {
				req.Password = conn.Password
			}
			// 调用方未显式给出任何选项时回退到会话 extra["vnc"]
			if req.Options == (vncx.Options{}) {
				if raw := conn.Extra["vnc"]; strings.TrimSpace(raw) != "" {
					var opt vncx.Options
					if json.Unmarshal([]byte(raw), &opt) == nil {
						req.Options = opt
					}
				}
			}
		}
	}

	m := a.vnc
	// 同一 connID 重连: 先关闭旧连接并从映射移除, 旧读协程收尾时不会误发事件
	if old := m.get(connID); old != nil {
		old.closed.Store(true)
		m.removeIf(old)
		old.client.Close()
	}

	s := &vncSession{connID: connID, sessionID: sessionID}
	m.emit(events.VncStatus, events.VncStatusPayload{
		ConnectionID: connID, SessionID: sessionID, Status: vncx.StatusConnecting,
	})
	cbs := vncx.Callbacks{
		OnFrame: func(w, h int, rects []vncx.RectUpdate) {
			payload := events.VncFramePayload{
				ConnectionID: s.connID, SessionID: s.sessionID, Width: w, Height: h,
			}
			if len(rects) > 0 {
				payload.Rects = make([]events.VncRect, len(rects))
				for i, r := range rects {
					payload.Rects[i] = events.VncRect{X: r.X, Y: r.Y, W: r.W, H: r.H, Data: r.RGBA}
				}
			}
			m.emit(events.VncFrame, payload)
		},
		OnClipboard: func(text string) {
			m.emit(events.VncClipboard, events.VncClipboardPayload{
				ConnectionID: s.connID, SessionID: s.sessionID, Text: text,
			})
		},
		OnBell: func() {
			m.emit(events.VncBell, events.VncBellPayload{ConnectionID: s.connID, SessionID: s.sessionID})
		},
	}
	client, err := vncx.Dial(req, cbs)
	if err != nil {
		m.emit(events.VncStatus, events.VncStatusPayload{
			ConnectionID: connID, SessionID: sessionID, Status: vncx.StatusError, Message: err.Error(),
		})
		return err
	}
	s.client = client
	m.mu.Lock()
	m.items[connID] = s
	m.mu.Unlock()
	m.emit(events.VncStatus, events.VncStatusPayload{
		ConnectionID: connID, SessionID: sessionID, Status: vncx.StatusConnected, DesktopName: client.DesktopName(),
	})
	go a.runVncSession(s)
	slog.Info("vnc connect", "conn", connID, "session", sessionID, "host", req.Host, "port", req.Port)
	return nil
}

// runVncSession 读循环: 连接异常/远端关闭时通过 vnc-status 通知前端。
func (a *App) runVncSession(s *vncSession) {
	err := s.client.Run()
	if !a.vnc.removeIf(s) {
		return // 已被主动断开或新连接替换
	}
	status := vncx.StatusDisconnected
	msg := "连接已断开"
	if err != nil {
		status = vncx.StatusError
		msg = err.Error()
	}
	a.vnc.emit(events.VncStatus, events.VncStatusPayload{
		ConnectionID: s.connID, SessionID: s.sessionID, Status: status, Message: msg,
	})
	slog.Info("vnc closed", "conn", s.connID, "status", status)
}

// vncClient 取指定 connID 的 VNC 客户端。
func (a *App) vncClient(connID string) (*vncx.Client, error) {
	if a.vnc == nil {
		return nil, errNoService
	}
	s := a.vnc.get(connID)
	if s == nil || s.client == nil {
		return nil, errors.New("VNC 连接不存在或已断开")
	}
	return s.client, nil
}

// VncDisconnect 主动断开指定 VNC 连接(幂等); 关闭标签时调用。
func (a *App) VncDisconnect(connID string) error {
	if a.vnc == nil {
		return nil
	}
	s := a.vnc.get(connID)
	if s == nil {
		return nil
	}
	s.closed.Store(true)
	a.vnc.removeIf(s)
	s.client.Close()
	return nil
}

// VncPointer 发送鼠标输入; mask: bit0 左键, bit1 中键, bit2 右键, bit3 滚轮下, bit4 滚轮上。
func (a *App) VncPointer(connID string, mask int, x, y int) error {
	c, err := a.vncClient(connID)
	if err != nil {
		return err
	}
	if mask < 0 || mask > 255 {
		mask = 0
	}
	return c.SendPointer(uint8(mask), x, y)
}

// VncKey 发送键盘输入(keysym 为 X11 keysym; down=true 按下, false 抬起)。
func (a *App) VncKey(connID string, keysym uint32, down bool) error {
	c, err := a.vncClient(connID)
	if err != nil {
		return err
	}
	return c.SendKey(keysym, down)
}

// VncSetReadOnly 运行时切换指定连接的只读模式(只读时后端拒绝鼠标/键盘/剪贴板发送)。
func (a *App) VncSetReadOnly(connID string, readOnly bool) error {
	c, err := a.vncClient(connID)
	if err != nil {
		return err
	}
	c.SetReadOnly(readOnly)
	return nil
}

// VncClipboard 发送本地剪贴板文本到远端(ClientCutText)。
func (a *App) VncClipboard(connID string, text string) error {
	c, err := a.vncClient(connID)
	if err != nil {
		return err
	}
	return c.SendClientCutText(text)
}

// VncRefresh 请求一次整屏刷新(非增量)。
func (a *App) VncRefresh(connID string) error {
	c, err := a.vncClient(connID)
	if err != nil {
		return err
	}
	return c.RequestUpdate(false)
}

// VncSetEncodings 运行时调整 Tight 画质/压缩等级(1-9; 0=服务端默认)并请求整屏刷新。
func (a *App) VncSetEncodings(connID string, quality, compression int) error {
	c, err := a.vncClient(connID)
	if err != nil {
		return err
	}
	return c.UpdateEncodings(quality, compression)
}

// VncSaveOptions 将 VNC 会话选项写回会话 extra["vnc"](不触碰凭据等其他字段)。
func (a *App) VncSaveOptions(sessionID string, options vncx.Options) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	raw, err := json.Marshal(options)
	if err != nil {
		return err
	}
	return a.store.UpdateSessionExtraKey(sessionID, "vnc", string(raw))
}
