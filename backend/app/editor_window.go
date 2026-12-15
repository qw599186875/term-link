package app

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"termlink/backend/model"
)

// editorTokenHeader 编辑窗口子进程调用主进程 RPC 时的令牌请求头。
const editorTokenHeader = "X-TL-Token"

// editorWindowManager 管理"独立编辑窗口"(子进程)及其与主进程之间的本机回环 RPC。
// Wails v2 单进程只有一个窗口, 因此内置编辑器以同程序子进程方式打开独立原生窗口;
// 子进程通过仅监听 127.0.0.1、带随机令牌的 HTTP 接口复用主进程的 SFTP 连接与设置。
type editorWindowManager struct {
	mu       sync.Mutex
	server   *http.Server
	rpcURL   string
	token    string
	procs    map[string]*editorProc
	settings func() model.AppSettings
	readText func(connID, remotePath string, maxBytes int64) (model.SftpTextFile, error)
	saveText func(req model.SftpSaveRequest) (model.SftpSaveResult, error)
}

type editorProc struct {
	cmd   *exec.Cmd
	title string
}

func newEditorWindowManager(
	settings func() model.AppSettings,
	readText func(string, string, int64) (model.SftpTextFile, error),
	saveText func(model.SftpSaveRequest) (model.SftpSaveResult, error),
) *editorWindowManager {
	return &editorWindowManager{
		procs:    make(map[string]*editorProc),
		settings: settings,
		readText: readText,
		saveText: saveText,
	}
}

// SftpOpenEditorWindow 在新窗口(独立进程)中打开内置编辑器。
// 同一连接 + 同一远端路径已有窗口时聚焦已有窗口并返回 true, 否则启动新窗口返回 false。
func (a *App) SftpOpenEditorWindow(connectionID, sessionID, remotePath string) (bool, error) {
	if a.editorWin == nil {
		return false, errNoService
	}
	if connectionID == "" || remotePath == "" {
		return false, fmt.Errorf("编辑参数不完整")
	}
	name := path.Base(strings.TrimSuffix(remotePath, "/"))
	if name == "/" || name == "." || name == "" {
		name = remotePath
	}
	title := fmt.Sprintf("TermLink 编辑器 - %s (%s)", name, remotePath)
	return a.editorWin.Open(connectionID, sessionID, remotePath, title)
}

// Open 打开独立编辑窗口; 已有同文件窗口时置前并返回 true。
func (m *editorWindowManager) Open(connID, sessionID, remotePath, title string) (bool, error) {
	key := connID + "|" + remotePath
	// 持有锁直至进程启动并入表, 避免并发双击同一文件时重复拉起多个窗口。
	m.mu.Lock()
	if p, ok := m.procs[key]; ok && p != nil {
		m.mu.Unlock()
		focusWindowByTitle(p.title)
		slog.Info("editor-window: 聚焦已有窗口", "path", remotePath)
		return true, nil
	}
	if err := m.startServerLocked(); err != nil {
		m.mu.Unlock()
		return false, fmt.Errorf("启动编辑器通信服务失败: %w", err)
	}
	rpcURL, token := m.rpcURL, m.token
	exe, err := os.Executable()
	if err != nil {
		m.mu.Unlock()
		return false, fmt.Errorf("定位程序路径失败: %w", err)
	}
	cmd := exec.Command(exe, "--editor-window")
	// 秘密与文件信息通过环境变量传给子进程, 不出现在命令行。
	// 继承父进程环境: wails dev 依赖 devserver/assetdir 等环境变量加载前端。
	cmd.Env = append(os.Environ(),
		"TL_EDITOR_MODE=1",
		"TL_EDITOR_RPC="+rpcURL,
		"TL_EDITOR_TOKEN="+token,
		"TL_EDITOR_CONN="+connID,
		"TL_EDITOR_SESSION="+sessionID,
		"TL_EDITOR_PATH="+remotePath,
		"TL_EDITOR_TITLE="+title,
		// 主进程 pid: 子窗口据此监听主窗口退出并同步关闭。
		"TL_EDITOR_PPID="+strconv.Itoa(os.Getpid()),
	)
	if err := cmd.Start(); err != nil {
		m.mu.Unlock()
		slog.Error("editor-window: 启动编辑窗口失败", "path", remotePath, "err", err)
		return false, fmt.Errorf("启动编辑窗口失败: %w", err)
	}
	p := &editorProc{cmd: cmd, title: title}
	m.procs[key] = p
	m.mu.Unlock()
	slog.Info("editor-window: 已启动", "path", remotePath, "pid", cmd.Process.Pid, "rpc", rpcURL)

	go func() {
		_ = cmd.Wait()
		m.mu.Lock()
		if cur := m.procs[key]; cur == p {
			delete(m.procs, key)
		}
		m.mu.Unlock()
	}()
	return false, nil
}

// startServerLocked 惰性启动本机 RPC 服务(调用方需持有 m.mu)。
func (m *editorWindowManager) startServerLocked() error {
	if m.server != nil {
		return nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := hex.EncodeToString(raw)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ping", m.auth(m.pingHandler))
	mux.HandleFunc("/settings", m.auth(m.settingsHandler))
	mux.HandleFunc("/read", m.auth(m.readHandler))
	mux.HandleFunc("/save", m.auth(m.saveHandler))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	m.server = srv
	m.rpcURL = "http://" + ln.Addr().String()
	m.token = token
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			slog.Error("editor-window: RPC 服务异常退出", "err", err)
		}
	}()
	slog.Info("editor-window: RPC 服务已启动", "addr", ln.Addr().String())
	return nil
}

// auth 校验编辑窗口令牌, 防止本机其他进程访问 RPC。
func (m *editorWindowManager) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get(editorTokenHeader)
		if subtle.ConstantTimeCompare([]byte(got), []byte(m.token)) != 1 {
			writeEditorJSONError(w, http.StatusUnauthorized, "未授权的编辑器窗口请求")
			return
		}
		next(w, r)
	}
}

func (m *editorWindowManager) pingHandler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (m *editorWindowManager) settingsHandler(w http.ResponseWriter, _ *http.Request) {
	writeEditorJSON(w, http.StatusOK, m.settings())
}

type editorReadRequest struct {
	ConnID     string `json:"connId"`
	RemotePath string `json:"remotePath"`
	MaxBytes   int64  `json:"maxBytes"`
}

func (m *editorWindowManager) readHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeEditorJSONError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req editorReadRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeEditorJSONError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	f, err := m.readText(req.ConnID, req.RemotePath, req.MaxBytes)
	if err != nil {
		writeEditorJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeEditorJSON(w, http.StatusOK, f)
}

func (m *editorWindowManager) saveHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeEditorJSONError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req model.SftpSaveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeEditorJSONError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	res, err := m.saveText(req)
	if err != nil {
		writeEditorJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeEditorJSON(w, http.StatusOK, res)
}

func writeEditorJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("editor-window: 写响应失败", "err", err)
	}
}

func writeEditorJSONError(w http.ResponseWriter, status int, msg string) {
	writeEditorJSON(w, status, map[string]string{"error": msg})
}
