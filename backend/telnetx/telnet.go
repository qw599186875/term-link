// Package telnetx 提供最小 Telnet(RFC854) 客户端。
package telnetx

import (
	"bufio"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"termlink/backend/events"
)

// Terminal 单个 telnet 会话。
type Terminal struct {
	mu     sync.Mutex
	id     string
	conn   net.Conn
	closed bool
}

// Manager 管理 telnet 会话。
type Manager struct {
	mu       sync.RWMutex
	sessions map[string]*Terminal
	emitter  events.Emitter
}

func NewManager(e events.Emitter) *Manager {
	return &Manager{sessions: make(map[string]*Terminal), emitter: e}
}

func (m *Manager) emitStatus(id, status, msg string) {
	if m.emitter == nil {
		return
	}
	m.emitter.Emit(events.TelnetStatus, events.TelnetStatusPayload{SessionID: id, Status: status, Message: msg})
}

// Connect 异步连接并开始数据泵。
func (m *Manager) Connect(id, host string, port int) error {
	if port <= 0 {
		port = 23
	}
	m.mu.Lock()
	if _, ok := m.sessions[id]; ok {
		m.mu.Unlock()
		return errors.New("telnetx: 会话已存在")
	}
	m.sessions[id] = &Terminal{id: id}
	m.mu.Unlock()

	go func() {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, itoa(port)), 10*time.Second)
		if err != nil {
			m.emitStatus(id, "error", err.Error())
			m.remove(id)
			return
		}
		m.mu.RLock()
		t := m.sessions[id]
		m.mu.RUnlock()
		if t == nil {
			_ = conn.Close()
			return
		}
		t.mu.Lock()
		t.conn = conn
		t.mu.Unlock()
		m.emitStatus(id, "connected", "")
		m.readLoop(t, conn)
		m.emitStatus(id, "disconnected", "")
		m.remove(id)
	}()
	return nil
}

// 最小协商: 对服务器 DO/WILL 统一回 WONT/DONT, 避免双方开启不回显等歧义。
func (m *Manager) readLoop(t *Terminal, conn net.Conn) {
	reader := bufio.NewReader(conn)
	buf := make([]byte, 0, 8192)
	for {
		b, err := reader.ReadByte()
		if err != nil {
			if err != io.EOF && !strings.Contains(err.Error(), "closed") {
				m.emitStatus(t.id, "error", err.Error())
			}
			return
		}
		if b == 255 { // IAC
			cmd, err := reader.ReadByte()
			if err != nil {
				return
			}
			option, err := reader.ReadByte()
			if err != nil {
				return
			}
			switch cmd {
			case 251, 252, 253, 254: // WILL/WONT/DO/DONT
				var reply byte
				if cmd == 251 || cmd == 252 {
					reply = 254 // DONT
				} else {
					reply = 252 // WONT
				}
				_, _ = conn.Write([]byte{255, reply, option})
			default:
				// 忽略其他命令
			}
			continue
		}
		buf = append(buf, b)
		if len(buf) >= 8192 {
			m.push(t.id, buf)
			buf = buf[:0]
		}
	}
}

func (m *Manager) push(id string, data []byte) {
	if m.emitter == nil {
		return
	}
	payload := append([]byte(nil), data...)
	m.emitter.Emit(events.TelnetData, events.TelnetDataPayload{SessionID: id, Data: payload})
}

// Write 发送原始字节。
func (m *Manager) Write(id string, data []byte) error {
	m.mu.RLock()
	t := m.sessions[id]
	m.mu.RUnlock()
	if t == nil {
		return errors.New("telnetx: 会话不存在")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn == nil {
		return errors.New("telnetx: 尚未连接")
	}
	_, err := t.conn.Write(data)
	return err
}

// Close 断开。
func (m *Manager) Close(id string) {
	m.mu.RLock()
	t := m.sessions[id]
	m.mu.RUnlock()
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.conn != nil {
		_ = t.conn.Close()
		t.conn = nil
	}
	t.closed = true
	t.mu.Unlock()
	m.remove(id)
	m.emitStatus(id, "disconnected", "")
}

func (m *Manager) remove(id string) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var digits [12]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		digits[i] = '-'
	}
	return string(digits[i:])
}
