// Package serialx 串口终端连接管理。
package serialx

import (
	"errors"
	"sync"

	"go.bug.st/serial"

	"termlink/backend/events"
)

// PortOption 连接参数。
type PortOption struct {
	Port        string `json:"port"`
	BaudRate    uint32 `json:"baudRate"`
	DataBits    uint8  `json:"dataBits"`
	Parity      string `json:"parity"`      // none|odd|even|mark|space
	StopBits    string `json:"stopBits"`    // 1|1.5|2
	FlowControl string `json:"flowControl"` // none|hardware|software
}

// ListItem 可用端口。
type ListItem struct {
	Name string `json:"name"`
}

type sess struct {
	mu   sync.Mutex
	id   string
	port serial.Port
}

// Manager 串口管理器。
type Manager struct {
	mu       sync.RWMutex
	sessions map[string]*sess
	emitter  events.Emitter
}

func NewManager(e events.Emitter) *Manager {
	return &Manager{sessions: make(map[string]*sess), emitter: e}
}

func (m *Manager) emitStatus(id, status, msg string) {
	if m.emitter == nil {
		return
	}
	m.emitter.Emit(events.SerialStatus, events.SerialStatusPayload{SessionID: id, Status: status, Message: msg})
}

func mapParity(p string) serial.Parity {
	switch p {
	case "odd":
		return serial.OddParity
	case "even":
		return serial.EvenParity
	case "mark":
		return serial.MarkParity
	case "space":
		return serial.SpaceParity
	default:
		return serial.NoParity
	}
}

func mapStopBits(s string) serial.StopBits {
	switch s {
	case "1.5":
		return serial.OnePointFiveStopBits
	case "2":
		return serial.TwoStopBits
	default:
		return serial.OneStopBit
	}
}

// ListPorts 枚举串口。
func (m *Manager) ListPorts() ([]ListItem, error) {
	list, err := serial.GetPortsList()
	if err != nil {
		return nil, err
	}
	out := make([]ListItem, 0, len(list))
	for _, name := range list {
		out = append(out, ListItem{Name: name})
	}
	return out, nil
}

// Connect 打开串口并开始读循环。
func (m *Manager) Connect(id string, opt PortOption) error {
	if opt.Port == "" {
		return errors.New("serialx: 未指定串口号")
	}
	mode := &serial.Mode{
		BaudRate: int(opt.BaudRate),
		DataBits: int(opt.DataBits),
		Parity:   mapParity(opt.Parity),
		StopBits: mapStopBits(opt.StopBits),
	}
	if opt.BaudRate == 0 {
		mode.BaudRate = 115200
	}
	if opt.DataBits == 0 {
		mode.DataBits = 8
	}
	port, err := serial.Open(opt.Port, mode)
	if err != nil {
		m.emitStatus(id, "error", err.Error())
		return err
	}
	m.mu.Lock()
	m.sessions[id] = &sess{id: id, port: port}
	m.mu.Unlock()
	m.emitStatus(id, "connected", "")

	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := port.Read(buf)
			if n > 0 && m.emitter != nil {
				data := append([]byte(nil), buf[:n]...)
				m.emitter.Emit(events.SerialData, events.SerialDataPayload{SessionID: id, Data: data})
			}
			if rerr != nil {
				m.emitStatus(id, "disconnected", rerr.Error())
				m.remove(id)
				return
			}
		}
	}()
	return nil
}

// Write 发送字节。
func (m *Manager) Write(id string, data []byte) error {
	m.mu.RLock()
	s := m.sessions[id]
	m.mu.RUnlock()
	if s == nil {
		return errors.New("serialx: 会话不存在")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.port.Write(data)
	return err
}

// Close 关闭。
func (m *Manager) Close(id string) {
	m.mu.RLock()
	s := m.sessions[id]
	m.mu.RUnlock()
	if s == nil {
		return
	}
	s.mu.Lock()
	_ = s.port.Close()
	s.mu.Unlock()
	m.remove(id)
	m.emitStatus(id, "disconnected", "")
}

func (m *Manager) remove(id string) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}
