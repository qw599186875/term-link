package pluginx

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"termlink/backend/model"
)

const (
	// pluginWebPathPrefix 网页面板资源路径前缀: /plugin-ui/<token>/<pluginID>/<entry>。
	pluginWebPathPrefix = "/plugin-ui/"
	// maxPluginWebFileBytes 网页面板单个静态文件上限(防止误打包超大文件拖垮内存)。
	maxPluginWebFileBytes = 16 << 20
	// pluginWebCSP 网页面板 iframe 内容安全策略: 仅允许加载自身静态资源与内联样式/脚本,
	// 禁止访问外部网络与宿主 Wails 接口(iframe 与主界面不同源, 且运行时不在该源上)。
	pluginWebCSP = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob:; font-src 'self' data:; media-src 'self' data: blob:; " +
		"connect-src 'self'; frame-src 'none'; object-src 'none'; base-uri 'self'; form-action 'none'"
)

// pluginWebServer 网页面板本地静态资源服务(仅监听 127.0.0.1 随机端口, 每次启动随机 token)。
type pluginWebServer struct {
	srv   *http.Server
	ln    net.Listener
	port  int
	token string
}

// WebURL 返回指定网页面板的受控 iframe 访问地址; 要求插件已授权且启用。
// 地址仅监听 127.0.0.1 随机端口并带随机 token, 只暴露该插件 ui/ 目录下的静态文件。
func (m *Manager) WebURL(pluginID, panelID string) (string, error) {
	if m.initErr != nil {
		return "", m.initErr
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return "", errors.New("应用正在退出，插件不可用")
	}
	rec, ok := m.records[pluginID]
	if !ok {
		m.mu.Unlock()
		return "", fmt.Errorf("插件不存在: %s", pluginID)
	}
	st := m.state.Plugins[pluginID]
	approved, _ := effectiveApproved(st, rec.manifest.Permissions)
	if !approved || !st.Enabled {
		m.mu.Unlock()
		return "", errors.New("插件未启用，请先在插件管理中授权并启用")
	}
	var panel *model.PluginPanel
	for i := range rec.manifest.Contributes.Panels {
		if rec.manifest.Contributes.Panels[i].ID == panelID {
			p := rec.manifest.Contributes.Panels[i]
			panel = &p
			break
		}
	}
	if panel == nil {
		m.mu.Unlock()
		return "", fmt.Errorf("插件面板不存在: %s/%s", pluginID, panelID)
	}
	if panel.UI.Type != "web" || panel.UI.Entry == "" {
		m.mu.Unlock()
		return "", fmt.Errorf("面板 %s 不是网页面板", panelID)
	}
	entry := panel.UI.Entry
	m.mu.Unlock()

	ws, err := m.ensureWebServer()
	if err != nil {
		return "", err
	}
	parts := strings.Split(entry, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return fmt.Sprintf("http://127.0.0.1:%d%s%s/%s/%s",
		ws.port, pluginWebPathPrefix, ws.token, url.PathEscape(pluginID), strings.Join(parts, "/")), nil
}

// ensureWebServer 按需启动本地静态服务(仅首次调用真正监听端口)。
func (m *Manager) ensureWebServer() (*pluginWebServer, error) {
	m.webMu.Lock()
	defer m.webMu.Unlock()
	if m.web != nil {
		return m.web, nil
	}
	if m.webClosed {
		return nil, errors.New("应用正在退出，插件不可用")
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("初始化网页面板服务失败: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("启动网页面板服务失败: %w", err)
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return nil, errors.New("启动网页面板服务失败: 监听地址类型异常")
	}
	srv := &http.Server{
		Handler:           http.HandlerFunc(m.servePluginWeb),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	ws := &pluginWebServer{srv: srv, ln: ln, port: tcpAddr.Port, token: hex.EncodeToString(buf)}
	m.web = ws
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			slog.Warn("pluginx: 网页面板服务异常退出", "err", err)
		}
	}()
	slog.Info("pluginx: 网页面板服务已启动", "port", tcpAddr.Port)
	return ws, nil
}

// shutdownWebServer 关闭本地静态服务(幂等, 应用退出时调用)。
func (m *Manager) shutdownWebServer() {
	m.webMu.Lock()
	m.webClosed = true
	ws := m.web
	m.web = nil
	m.webMu.Unlock()
	if ws == nil {
		return
	}
	// Shutdown 会关闭监听并等待在途请求结束; 超时后强制 Close, 避免退出时卡住。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := ws.srv.Shutdown(ctx); err != nil {
		_ = ws.srv.Close()
	}
}

// servePluginWeb 处理网页面板静态资源请求。
// 只允许 GET/HEAD; 路径必须包含正确 token 且位于插件 ui/ 目录下; HTML 页面自动注入宿主通信 SDK。
func (m *Manager) servePluginWeb(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", pluginWebCSP)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "仅支持 GET/HEAD 请求", http.StatusMethodNotAllowed)
		return
	}
	m.webMu.Lock()
	ws := m.web
	m.webMu.Unlock()
	if ws == nil {
		http.NotFound(w, r)
		return
	}
	raw := strings.TrimPrefix(r.URL.Path, pluginWebPathPrefix)
	if raw == r.URL.Path || raw == "" {
		http.NotFound(w, r)
		return
	}
	token, tail, ok := strings.Cut(raw, "/")
	if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(ws.token)) != 1 {
		http.NotFound(w, r)
		return
	}
	// 宿主通信 SDK(由 HTML 页面自动引入, 也可直接引用同路径 sdk.js)。
	if tail == "sdk.js" {
		h.Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = io.WriteString(w, pluginWebSDK)
		return
	}
	pluginID, rel, ok := strings.Cut(tail, "/")
	if !ok || pluginID == "" || rel == "" {
		http.NotFound(w, r)
		return
	}
	// 实时校验插件授权与启用状态: 禁用/卸载后立即拒绝访问网页资源。
	m.mu.Lock()
	rec, exists := m.records[pluginID]
	var dir string
	allowed := false
	if exists {
		st := m.state.Plugins[pluginID]
		approved, _ := effectiveApproved(st, rec.manifest.Permissions)
		allowed = approved && st.Enabled
		dir = rec.dir
	}
	m.mu.Unlock()
	if !exists {
		http.NotFound(w, r)
		return
	}
	if !allowed {
		http.Error(w, "插件未启用或未授权", http.StatusForbidden)
		return
	}
	cleanRel, err := safeRelPath(rel)
	if err != nil || !strings.HasPrefix(cleanRel, "ui/") {
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(dir, filepath.FromSlash(cleanRel))
	// 双重确认最终路径仍位于插件目录内。
	if rl, err := filepath.Rel(dir, full); err != nil || rl == ".." ||
		strings.HasPrefix(rl, ".."+string(filepath.Separator)) {
		http.NotFound(w, r)
		return
	}
	// 解析符号链接后再校验一次: 防止 ui/ 目录内被放置指向插件目录外的符号链接泄露本机文件。
	realUI, err := filepath.EvalSymlinks(filepath.Join(dir, "ui"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	realFull, err := filepath.EvalSymlinks(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if rl, err := filepath.Rel(realUI, realFull); err != nil || rl == ".." ||
		strings.HasPrefix(rl, ".."+string(filepath.Separator)) {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(realFull)
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if info.Size() > maxPluginWebFileBytes {
		http.Error(w, "文件过大", http.StatusRequestEntityTooLarge)
		return
	}
	ext := strings.ToLower(filepath.Ext(full))
	if ext == ".html" || ext == ".htm" {
		data, err := os.ReadFile(realFull)
		if err != nil {
			http.Error(w, "读取文件失败", http.StatusInternalServerError)
			return
		}
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, injectPluginWebSDK(string(data), ws.token))
		return
	}
	f, err := os.Open(realFull)
	if err != nil {
		http.Error(w, "读取文件失败", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	h.Set("Content-Type", pluginWebContentType(ext))
	_, _ = io.Copy(w, io.LimitReader(f, maxPluginWebFileBytes+1))
}

// webHeadCloseRe 匹配 HTML 的 </head> 结束标签(忽略大小写, 在原始字符串上定位避免 Unicode 大小写变换导致偏移)。
var webHeadCloseRe = regexp.MustCompile(`(?i)</head\s*>`)

// injectPluginWebSDK 在 HTML 的 </head> 前注入宿主通信 SDK(无 head 时插入到文档开头)。
func injectPluginWebSDK(html, token string) string {
	tag := fmt.Sprintf(`<script src="%s%s/sdk.js"></script>`, pluginWebPathPrefix, token)
	if loc := webHeadCloseRe.FindStringIndex(html); loc != nil {
		return html[:loc[0]] + tag + html[loc[0]:]
	}
	return tag + html
}

// pluginWebContentType 按扩展名返回网页面板静态资源的 Content-Type。
func pluginWebContentType(ext string) string {
	switch ext {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	case ".wasm":
		return "application/wasm"
	case ".txt":
		return "text/plain; charset=utf-8"
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// pluginWebSDK 注入到网页面板页面的宿主通信 SDK(定义 window.termlink / window.tl)。
// 页面通过 postMessage 与宿主通信, iframe 无法直接访问 Wails 运行时。
const pluginWebSDK = `(function () {
  'use strict';
  if (window.termlink) return;
  var pending = {};
  var seq = 0;
  var isReady = false;
  var waiters = [];
  var listeners = [];
  var ctx = {
    pluginId: '', panelId: '', pluginName: '', pluginVersion: '',
    theme: 'dark', vars: {}
  };

  function post(msg) {
    msg.source = 'termlink-plugin';
    window.parent.postMessage(msg, '*');
  }

  function request(type, payload) {
    return new Promise(function (resolve, reject) {
      var id = 'r' + (++seq) + '-' + Date.now().toString(36);
      var msg = {type: type, id: id};
      if (payload) {
        Object.keys(payload).forEach(function (k) { msg[k] = payload[k]; });
      }
      pending[id] = {resolve: resolve, reject: reject};
      post(msg);
      setTimeout(function () {
        if (pending[id]) { delete pending[id]; reject(new Error('请求宿主超时')); }
      }, 330000);
    });
  }

  function applyTheme(theme, vars) {
    if (theme) ctx.theme = theme;
    if (vars && typeof vars === 'object') {
      ctx.vars = vars;
      var root = document.documentElement;
      Object.keys(vars).forEach(function (k) {
        if (k.indexOf('--tl-') === 0) root.style.setProperty(k, String(vars[k]));
      });
    }
    document.documentElement.setAttribute('data-theme', ctx.theme === 'dark' ? 'dark' : 'light');
    try { document.documentElement.style.colorScheme = ctx.theme === 'dark' ? 'dark' : 'light'; } catch (e) {}
    listeners.slice().forEach(function (fn) {
      try { fn(ctx.theme, ctx.vars); } catch (e) {}
    });
  }

  window.addEventListener('message', function (ev) {
    var d = ev.data;
    if (!d || d.source !== 'termlink-host') return;
    if (d.type === 'init') {
      var c = d.context || {};
      Object.keys(c).forEach(function (k) { ctx[k] = c[k]; });
      isReady = true;
      applyTheme(ctx.theme, ctx.vars);
      waiters.splice(0).forEach(function (fn) { fn(ctx); });
      return;
    }
    if (d.type === 'theme') { applyTheme(d.theme, d.vars); return; }
    if (d.type === 'reply' && d.id && pending[d.id]) {
      var p = pending[d.id];
      delete pending[d.id];
      if (d.ok) p.resolve(d.result); else p.reject(new Error(d.error || '调用失败'));
    }
  });

  function whenReady() {
    if (isReady) return Promise.resolve(ctx);
    return new Promise(function (resolve) { waiters.push(resolve); });
  }

  window.termlink = {
    /** 获取宿主上下文: {pluginId, panelId, pluginName, pluginVersion, theme, vars} */
    context: function () { return whenReady().then(function () { return ctx; }); },
    /** 调用插件后端方法(JSON-RPC), 返回 {ok, message, error, state, clipboard, file} 结果对象 */
    call: function (method, params) {
      return whenReady().then(function () { return request('call', {method: method, params: params || {}}); });
    },
    /** 调用宿主能力(storage / clipboard / sessions), 受插件已授权权限约束 */
    hostCall: function (cap, method, params) {
      return whenReady().then(function () { return request('hostCall', {cap: cap, method: method, params: params || {}}); });
    },
    /** 弹出宿主文件选择对话框并读取文本文件(上限 2MB); 取消返回 null, 成功返回 {name, content} */
    pickTextFile: function (opts) {
      return whenReady().then(function () { return request('pickTextFile', opts || {}); });
    },
    /** 弹出宿主保存对话框并写入文本文件; 取消返回 null, 成功返回保存路径 */
    saveTextFile: function (opts) {
      return whenReady().then(function () { return request('saveTextFile', opts || {}); });
    },
    /** 通过宿主弹出提示消息; level: info | success | warning | error */
    notify: function (message, level) {
      return whenReady().then(function () {
        return request('notify', {message: String(message == null ? '' : message), level: level || 'info'});
      });
    },
    /** 订阅主题变化, 回调 (theme, vars); 返回取消订阅函数 */
    onTheme: function (fn) {
      if (typeof fn !== 'function') return function () {};
      listeners.push(fn);
      if (isReady) { try { fn(ctx.theme, ctx.vars); } catch (e) {} }
      return function () {
        var i = listeners.indexOf(fn);
        if (i >= 0) listeners.splice(i, 1);
      };
    }
  };
  window.tl = window.termlink;
  post({type: 'ready'});
})();
`
