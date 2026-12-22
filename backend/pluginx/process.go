package pluginx

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"termlink/backend/model"
)

const (
	// maxStdoutLineBytes 插件单行 JSON-RPC 输出上限(防止异常输出耗尽内存)。
	maxStdoutLineBytes = 32 << 20
	// maxPluginFileBytes 插件返回导出文件内容上限。
	maxPluginFileBytes = 8 << 20
	// maxStderrTailLines 保留最近 stderr 行数(用于退出错误提示)。
	maxStderrTailLines = 20
)

// rpcError JSON-RPC 错误对象。
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// rpcEnvelope 双向通用 JSON-RPC 报文(请求/响应/通知共用)。
type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// outboundRequest 宿主发往插件的请求。
type outboundRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

// outboundResponse 宿主回复插件请求的响应(ID 原样回填)。
type outboundResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcReply 宿主等待中的响应。
type rpcReply struct {
	result json.RawMessage
	err    *rpcError
}

// pluginProcess 单个插件后端进程及其 JSON-RPC 会话状态。
// 同一进程同时只允许一个宿主→插件调用(由 callSem 串行化),
// 避免与插件发起的 host.call 响应在同一标准输入/输出上交错。
type pluginProcess struct {
	m       *Manager
	id      string
	rec     *pluginRecord
	granted map[string]bool

	cmd     *exec.Cmd
	js      *jsRuntime     // 内嵌 JS 后端运行时(非空时忽略 cmd/管道, 不启动外部进程)
	native  *nativeRuntime // 原生 Go 后端运行时(非空时忽略 cmd/管道, 进程内直接调用)
	stdinW  *os.File
	stdoutR *os.File
	stderrR *os.File
	logFile *os.File

	writeMu sync.Mutex // 串行写 stdin
	logMu   sync.Mutex // 串行写日志文件

	callSem chan struct{}
	nextID  atomic.Int64
	pendMu  sync.Mutex
	pending map[int64]chan rpcReply

	done       chan struct{}
	closeOnce  sync.Once
	exited     atomic.Bool
	stopping   atomic.Bool
	exitErrMsg atomic.Value // string
	readWG     sync.WaitGroup

	tailMu     sync.Mutex
	stderrTail []string
}

// newPluginProcess 构造进程封装并设置管道。
func newPluginProcess(
	m *Manager,
	rec *pluginRecord,
	granted []string,
	cmd *exec.Cmd,
	stdinW, stdoutR, stderrR *os.File,
	logFile *os.File,
) *pluginProcess {
	p := &pluginProcess{
		m:       m,
		id:      rec.manifest.ID,
		rec:     rec,
		granted: declaredSet(granted),
		cmd:     cmd,
		stdinW:  stdinW,
		stdoutR: stdoutR,
		stderrR: stderrR,
		logFile: logFile,
		callSem: make(chan struct{}, 1),
		pending: make(map[int64]chan rpcReply),
		done:    make(chan struct{}),
	}
	p.exitErrMsg.Store("插件进程已退出")
	return p
}

// pid 返回进程 PID(未启动、内嵌 JS 运行时或原生插件返回 0)。
func (p *pluginProcess) pid() int {
	if p.js != nil || p.native != nil || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

// alive 判断后端是否仍在运行(外部进程、内嵌 JS 运行时或原生插件)。
func (p *pluginProcess) alive() bool {
	if p.js != nil || p.native != nil {
		return !p.exited.Load()
	}
	return !p.exited.Load() && p.cmd != nil && p.cmd.Process != nil
}

// logf 写入插件独立日志文件(带时间由系统日志无关, 由行内容即可定位)。
func (p *pluginProcess) logf(format string, args ...any) {
	p.logMu.Lock()
	defer p.logMu.Unlock()
	if p.logFile == nil {
		return
	}
	line := fmt.Sprintf(format, args...)
	_, _ = p.logFile.WriteString(line + "\n")
}

// audit 记录权限审计日志(插件日志 + 应用日志)。
func (p *pluginProcess) audit(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	slog.Warn("pluginx: 权限审计", "plugin", p.id, "msg", msg)
	p.logf("[audit] %s", msg)
}

// pushStderrTail 追加 stderr 尾部摘要(环形上限)。
func (p *pluginProcess) pushStderrTail(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	if len([]rune(line)) > 400 {
		line = string([]rune(line)[:400]) + "…"
	}
	p.tailMu.Lock()
	defer p.tailMu.Unlock()
	p.stderrTail = append(p.stderrTail, line)
	if len(p.stderrTail) > maxStderrTailLines {
		p.stderrTail = p.stderrTail[len(p.stderrTail)-maxStderrTailLines:]
	}
}

// stderrTailText 返回 stderr 尾部摘要(最多最近 3 行)。
func (p *pluginProcess) stderrTailText() string {
	p.tailMu.Lock()
	defer p.tailMu.Unlock()
	if len(p.stderrTail) == 0 {
		return ""
	}
	start := len(p.stderrTail) - 3
	if start < 0 {
		start = 0
	}
	return strings.Join(p.stderrTail[start:], " | ")
}

// readStdout 持续读取插件标准输出, 按行解析 JSON-RPC 报文。
func (p *pluginProcess) readStdout() {
	defer p.readWG.Done()
	sc := bufio.NewScanner(p.stdoutR)
	sc.Buffer(make([]byte, 0, 64*1024), maxStdoutLineBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var env rpcEnvelope
		if err := json.Unmarshal(line, &env); err != nil {
			p.logf("[protocol] 无法解析插件输出: %s", clipText(string(line), 200))
			continue
		}
		if env.Method != "" {
			// 插件 → 宿主请求或通知。
			if len(env.ID) == 0 || string(env.ID) == "null" {
				p.logf("[protocol] 忽略插件通知: %s", env.Method)
				continue
			}
			go p.handleHostRequest(env)
			continue
		}
		if len(env.ID) == 0 {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimSpace(string(env.ID)), 10, 64)
		if err != nil {
			p.logf("[protocol] 响应 id 非法: %s", clipText(string(env.ID), 40))
			continue
		}
		p.pendMu.Lock()
		ch, ok := p.pending[id]
		if ok {
			delete(p.pending, id)
		}
		p.pendMu.Unlock()
		if !ok {
			p.logf("[protocol] 收到未知请求 id=%d 的响应", id)
			continue
		}
		ch <- rpcReply{result: env.Result, err: env.Error}
	}
	if err := sc.Err(); err != nil {
		p.logf("[protocol] 读取插件输出失败: %v", err)
	}
}

// readStderr 持续读取插件标准错误并转存到插件日志。
func (p *pluginProcess) readStderr() {
	defer p.readWG.Done()
	sc := bufio.NewScanner(p.stderrR)
	sc.Buffer(make([]byte, 0, 16*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		p.pushStderrTail(line)
		p.logf("[stderr] %s", line)
	}
}

// wait 等待插件进程退出并完成清理(由 startProcessLocked 启动)。
func (p *pluginProcess) wait() {
	err := p.cmd.Wait()
	p.exited.Store(true)
	// 等待读取协程收尾; 若子进程继承了管道导致未及时 EOF, 超时主动关闭读端。
	readDone := make(chan struct{})
	go func() {
		p.readWG.Wait()
		close(readDone)
	}()
	select {
	case <-readDone:
	case <-time.After(2 * time.Second):
		_ = p.stdoutR.Close()
		_ = p.stderrR.Close()
		<-readDone
	}
	_ = p.stdinW.Close()
	msg := "插件进程已退出"
	if p.stopping.Load() {
		msg = "插件进程已停止"
	} else if tail := p.stderrTailText(); tail != "" {
		msg = fmt.Sprintf("插件进程已退出(%v): %s", err, tail)
	} else if err != nil {
		msg = fmt.Sprintf("插件进程已退出: %v", err)
	}
	p.exitErrMsg.Store(msg)
	// 让所有等待中的调用立即返回退出原因。
	p.failPending(msg)
	p.logf("%s", msg)
	p.logMu.Lock()
	if p.logFile != nil {
		_ = p.logFile.Close()
		p.logFile = nil
	}
	p.logMu.Unlock()
	// 先从管理器映射移除并推送状态, 再关闭 done:
	// 保证等待 done 的调用方(如 terminate 后立即重试)不会取到已退出但尚未清理的旧进程。
	p.m.handleProcessExit(p, err)
	p.closeOnce.Do(func() { close(p.done) })
}

// failPending 让全部等待中的请求以错误返回。
func (p *pluginProcess) failPending(msg string) {
	p.pendMu.Lock()
	pending := p.pending
	p.pending = make(map[int64]chan rpcReply)
	p.pendMu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- rpcReply{err: &rpcError{Code: -32000, Message: msg}}:
		default:
		}
	}
}

// exitErr 返回进程退出对应的错误。
func (p *pluginProcess) exitErr() error {
	if v, ok := p.exitErrMsg.Load().(string); ok && v != "" {
		return errors.New(v)
	}
	return errors.New("插件进程已退出")
}

// removePending 移除指定等待项。
func (p *pluginProcess) removePending(id int64) {
	p.pendMu.Lock()
	delete(p.pending, id)
	p.pendMu.Unlock()
}

// writeLine 向插件 stdin 写入一行 JSON(自动加换行)。
func (p *pluginProcess) writeLine(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if _, err := p.stdinW.Write(append(raw, '\n')); err != nil {
		return err
	}
	return nil
}

// terminate 结束进程树并等待退出清理完成(幂等, 可在任意状态调用)。
// 等待上限 3 秒(读取协程兜底超时 2 秒), 避免调用方紧接着重启时拿到尚未清理的旧进程。
func (p *pluginProcess) terminate() {
	if p == nil {
		return
	}
	if p.js != nil {
		p.terminateJS()
		return
	}
	if p.native != nil {
		p.terminateNative()
		return
	}
	p.stopping.Store(true)
	killPluginTree(p.cmd)
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
	}
}

// call 调用插件方法并解析统一结果对象。ctx 超时或取消时会结束插件进程树。
func (p *pluginProcess) call(ctx context.Context, method string, params map[string]any) (model.PluginCallResult, error) {
	if params == nil {
		params = map[string]any{}
	}
	// 单插件串行: 一个后端同一时间只处理一个宿主调用, 避免与 host.call 响应交错。
	select {
	case p.callSem <- struct{}{}:
	case <-ctx.Done():
		return model.PluginCallResult{}, fmt.Errorf("等待插件空闲超时: %v", ctx.Err())
	case <-p.done:
		return model.PluginCallResult{}, p.exitErr()
	}
	defer func() { <-p.callSem }()

	if !p.alive() {
		return model.PluginCallResult{}, p.exitErr()
	}
	if p.js != nil {
		return p.callJS(ctx, method, params)
	}
	if p.native != nil {
		return p.callNative(ctx, method, params)
	}
	id := p.nextID.Add(1)
	ch := make(chan rpcReply, 1)
	p.pendMu.Lock()
	p.pending[id] = ch
	p.pendMu.Unlock()

	req := outboundRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	if err := p.writeLine(req); err != nil {
		p.removePending(id)
		return model.PluginCallResult{}, fmt.Errorf("向插件发送请求失败: %w", err)
	}
	p.logf("调用插件方法 %s (id=%d)", method, id)

	select {
	case rep := <-ch:
		if rep.err != nil {
			p.logf("方法 %s 返回错误: %s", method, rep.err.Message)
			return model.PluginCallResult{}, fmt.Errorf("插件返回错误: %s", rep.err.Message)
		}
		res, err := p.decodeResult(rep.result)
		if err != nil {
			p.logf("方法 %s 结果无效: %v", method, err)
			return model.PluginCallResult{}, err
		}
		if res.OK {
			p.logf("方法 %s 执行成功", method)
		} else {
			p.logf("方法 %s 返回失败: %s", method, res.Error)
		}
		return res, nil
	case <-ctx.Done():
		p.removePending(id)
		p.logf("方法 %s 调用超时或取消: %v, 结束插件进程", method, ctx.Err())
		p.terminate()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return model.PluginCallResult{}, errors.New("插件调用超时，已结束插件进程")
		}
		return model.PluginCallResult{}, errors.New("插件调用已取消，已结束插件进程")
	case <-p.done:
		p.removePending(id)
		return model.PluginCallResult{}, p.exitErr()
	}
}

// decodeResult 解析插件返回的对象; 缺少 ok 字段时视为成功。
func (p *pluginProcess) decodeResult(raw json.RawMessage) (model.PluginCallResult, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return model.PluginCallResult{OK: true}, nil
	}
	var body struct {
		OK        *bool             `json:"ok"`
		Message   string            `json:"message"`
		Error     string            `json:"error"`
		State     map[string]any    `json:"state"`
		Clipboard string            `json:"clipboard"`
		File      *model.PluginFile `json:"file"`
	}
	if err := json.Unmarshal(trimmed, &body); err != nil {
		return model.PluginCallResult{}, errors.New("插件返回结果不是合法 JSON 对象")
	}
	ok := true
	if body.OK != nil {
		ok = *body.OK
	}
	res := model.PluginCallResult{
		OK:      ok,
		Message: body.Message,
		Error:   body.Error,
		State:   body.State,
	}
	if !ok && res.Error == "" {
		res.Error = body.Message
		if res.Error == "" {
			res.Error = "插件方法返回失败"
		}
	}
	if body.Clipboard != "" {
		if !p.granted[model.PluginPermClipboard] {
			msg := fmt.Sprintf("插件 %s 未获授权使用剪贴板能力（clipboard），已拒绝返回剪贴板内容", p.id)
			p.audit("拒绝剪贴板结果返回: %s", msg)
			return model.PluginCallResult{}, errors.New(msg)
		}
		res.Clipboard = body.Clipboard
	}
	if body.File != nil {
		if len(body.File.Content) > maxPluginFileBytes {
			return model.PluginCallResult{}, errors.New("插件返回的导出文件过大(上限 8MB)")
		}
		res.File = body.File
	}
	return res, nil
}

// clipText 截断过长文本用于日志。
func clipText(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
