package pluginx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"

	"termlink/backend/model"
)

// maxJSScriptBytes JS 入口脚本大小上限(与 zip 单文件上限 8MB 相比更保守, 避免单次编译占用过多内存)。
const maxJSScriptBytes = 4 << 20

// jsRuntime 内嵌 goja JavaScript 后端运行时。
//
// 与外部进程后端(exec / python)保持相同的外部语义:
//   - 方法通过 tl.register(method, handler) 注册, handler 接收 params 并返回统一结果对象;
//   - 插件经 tl.hostCall / tl.storage / tl.clipboard / tl.sessions 调用宿主能力, 共用 dispatchHostCall 的权限校验与审计;
//   - 单次调用受清单 timeoutSecs 约束, 超时通过 vm.Interrupt 中断脚本(不再恢复旧 VM, 下次调用重新初始化);
//   - 脚本在宿主进程内执行, 不暴露文件系统 / 网络 / Go 运行时对象, 但并非强沙箱(无内存隔离)。
type jsRuntime struct {
	p        *pluginProcess
	m        *Manager
	rec      *pluginRecord
	entryRel string
	prog     *goja.Program
	stopped  atomic.Bool

	// mu 串行化对 VM 与脚本状态的全部访问(同一插件已由 callSem 串行化, 同时用于停止时等待在途调用退出)。
	mu        sync.Mutex
	vm        *goja.Runtime
	parseJSON goja.Callable
	handlers  map[string]goja.Callable
	ready     bool
	initErr   error

	// vmMu 仅保护 curVM 指针, 供看门狗/停止逻辑从其它协程中断正在执行的 VM(goja.Interrupt 允许跨协程调用)。
	vmMu  sync.Mutex
	curVM *goja.Runtime
}

// startJSProcessLocked 创建内嵌 JS 后端会话: 读取并预编译入口脚本(不执行顶层代码),
// 顶层代码在首次调用时按调用超时执行并注册方法。调用方需持有 m.mu。
func (m *Manager) startJSProcessLocked(rec *pluginRecord, granted []string) (*pluginProcess, error) {
	mf := rec.manifest
	entryPath := filepath.Join(rec.dir, filepath.FromSlash(mf.Backend.Entry))
	info, err := os.Stat(entryPath)
	if err != nil {
		return nil, fmt.Errorf("读取 JS 入口脚本失败: %w", err)
	}
	if info.IsDir() {
		return nil, errors.New("JS 入口脚本不能是目录")
	}
	if info.Size() > maxJSScriptBytes {
		return nil, fmt.Errorf("JS 入口脚本过大（上限 %dMB）", maxJSScriptBytes>>20)
	}
	src, err := os.ReadFile(entryPath)
	if err != nil {
		return nil, fmt.Errorf("读取 JS 入口脚本失败: %w", err)
	}
	// 启动阶段只做编译(语法校验), 不执行顶层代码, 避免脚本死循环阻塞插件管理器。
	prog, err := goja.Compile(mf.Backend.Entry, string(src), false)
	if err != nil {
		return nil, fmt.Errorf("JS 入口脚本语法错误: %s", clipText(err.Error(), 600))
	}
	logFile, err := openPluginLog(m.logPath(mf.ID))
	if err != nil {
		return nil, fmt.Errorf("打开插件日志失败: %w", err)
	}
	p := newPluginProcess(m, rec, granted, nil, nil, nil, nil, logFile)
	p.exitErrMsg.Store("插件运行时已退出")
	p.js = &jsRuntime{
		p:        p,
		m:        m,
		rec:      rec,
		entryRel: mf.Backend.Entry,
		prog:     prog,
		handlers: make(map[string]goja.Callable),
	}
	p.logf("JS 插件运行时已就绪（内嵌 goja，无需外部进程）entry=%s scriptBytes=%d", mf.Backend.Entry, len(src))
	return p, nil
}

// setCurVM / clearCurVM 更新当前正在执行的 VM 指针(供跨协程中断)。
func (jr *jsRuntime) setCurVM(vm *goja.Runtime) {
	jr.vmMu.Lock()
	jr.curVM = vm
	jr.vmMu.Unlock()
}

func (jr *jsRuntime) clearCurVM() {
	jr.vmMu.Lock()
	jr.curVM = nil
	jr.vmMu.Unlock()
}

// interrupt 中断当前正在执行的 VM(无脚本执行时为无害的空操作; 后续 runGuarded 会先 ClearInterrupt)。
func (jr *jsRuntime) interrupt() {
	jr.vmMu.Lock()
	vm := jr.curVM
	jr.vmMu.Unlock()
	if vm != nil {
		vm.Interrupt("插件调用已超时或运行时已停止")
	}
}

// stop 停止运行时: 标记停止、中断在途脚本并等待调用退出(最多 3 秒), 随后释放 VM 与已注册方法。
func (jr *jsRuntime) stop() {
	jr.stopped.Store(true)
	jr.interrupt()
	deadline := time.Now().Add(3 * time.Second)
	for !jr.mu.TryLock() {
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	jr.vmMu.Lock()
	jr.curVM = nil
	jr.vmMu.Unlock()
	jr.vm = nil
	jr.parseJSON = nil
	jr.handlers = make(map[string]goja.Callable)
	jr.ready = false
	jr.initErr = nil
	jr.mu.Unlock()
}

// initFailed 判断顶层脚本初始化是否失败(用于把运行时标记为异常状态, 下次调用自动重建)。
func (jr *jsRuntime) initFailed() bool {
	jr.mu.Lock()
	defer jr.mu.Unlock()
	return jr.initErr != nil
}

// runGuarded 在持有 jr.mu 时执行一段 JS 代码: ctx 取消/超时时通过中断使脚本尽快返回。
// 看门狗在函数返回前一定退出, 避免遗留中断标记影响下一次调用。
func (jr *jsRuntime) runGuarded(ctx context.Context, vm *goja.Runtime, fn func() error) error {
	jr.setCurVM(vm)
	defer jr.clearCurVM()
	vm.ClearInterrupt()
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		select {
		case <-ctx.Done():
			jr.interrupt()
		case <-done:
		}
	}()
	err := fn()
	close(done)
	<-finished
	// 此时看门狗已退出且持有 jr.mu, 清除可能残留的中断标记。
	vm.ClearInterrupt()
	return err
}

// ensureReadyLocked 首次调用时创建 VM、注入 SDK 并执行顶层脚本注册方法(调用方需持有 jr.mu)。
func (jr *jsRuntime) ensureReadyLocked(ctx context.Context) error {
	if jr.ready {
		return nil
	}
	if jr.initErr != nil {
		return jr.initErr
	}
	vm := goja.New()
	jr.vm = vm
	jr.parseJSON = nil
	jr.handlers = make(map[string]goja.Callable)
	if fn, ok := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("parse")); ok {
		jr.parseJSON = fn
	}
	jr.installSDKLocked(vm)
	err := jr.runGuarded(ctx, vm, func() error {
		_, e := vm.RunProgram(jr.prog)
		return e
	})
	if err != nil {
		jr.vm = nil
		jr.parseJSON = nil
		jr.handlers = make(map[string]goja.Callable)
		// 超时/取消/停止由调用方按上下文判定, 不缓存为初始化错误。
		if ctx.Err() != nil || jr.stopped.Load() {
			return err
		}
		jr.initErr = jr.formatJSErr("初始化", err)
		jr.p.logf("[js] 顶层脚本初始化失败: %v", jr.initErr)
		return jr.initErr
	}
	jr.ready = true
	jr.p.logf("[js] 顶层脚本加载完成, 已注册方法 %d 个", len(jr.handlers))
	return nil
}

// invoke 调用已注册的 JS 方法并返回结果对象的 JSON 文本(调用方无需持有 jr.mu)。
func (jr *jsRuntime) invoke(ctx context.Context, method string, params map[string]any) (raw json.RawMessage, callErr error) {
	jr.mu.Lock()
	defer jr.mu.Unlock()
	// 防御性 recover: 脚本侧异常由 goja 转为 error, 这里兜底任何意外 panic(含初始化阶段), 避免拖垮宿主进程。
	defer func() {
		if r := recover(); r != nil {
			raw = nil
			callErr = fmt.Errorf("JS 插件运行时内部错误: %v", r)
			jr.p.logf("[js] 方法 %s 发生内部错误: %v", method, r)
		}
	}()
	if jr.stopped.Load() {
		return nil, errors.New("插件运行时已停止")
	}
	if err := jr.ensureReadyLocked(ctx); err != nil {
		return nil, err
	}
	fn, ok := jr.handlers[method]
	if !ok {
		return nil, fmt.Errorf("JS 插件未注册方法: %s", method)
	}
	callErr = jr.runGuarded(ctx, jr.vm, func() error {
		argsVal, err := jr.toJSValue(jr.vm, params)
		if err != nil {
			return fmt.Errorf("调用参数转换失败: %w", err)
		}
		val, err := fn(goja.Undefined(), argsVal)
		if err != nil {
			return jr.formatJSErr(method, err)
		}
		raw, err = jr.encodeResultLocked(method, val)
		return err
	})
	if callErr != nil {
		return nil, callErr
	}
	return raw, nil
}

// encodeResultLocked 把 JS 返回值转换为统一结果对象的 JSON 文本(调用方需持有 jr.mu)。
func (jr *jsRuntime) encodeResultLocked(method string, val goja.Value) (json.RawMessage, error) {
	if val == nil || goja.IsUndefined(val) || goja.IsNull(val) {
		return nil, nil
	}
	exp := val.Export()
	if exp == nil {
		return nil, nil
	}
	obj, ok := exp.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("JS 插件方法 %s 的返回值必须为对象或 undefined", method)
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("JS 插件方法 %s 的返回值无法序列化为 JSON: %v", method, err)
	}
	return raw, nil
}

// formatJSErr 把 goja 异常转换为中文错误信息并写入插件日志(含异常堆栈)。
func (jr *jsRuntime) formatJSErr(method string, err error) error {
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		jr.p.logf("[js] 方法 %s 被中断: %v", method, ie)
		return errors.New("JS 插件执行被中断")
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		jr.p.logf("[js] 方法 %s 抛出异常: %s", method, clipText(ex.String(), 2000))
		return fmt.Errorf("JS 插件执行异常: %s", clipText(ex.Error(), 1000))
	}
	jr.p.logf("[js] 方法 %s 执行失败: %v", method, err)
	return fmt.Errorf("JS 插件执行失败: %s", clipText(err.Error(), 1000))
}

// toJSValue 把 Go 值经 JSON 往返转换为原生 JS 对象/数组/基础值。
// 直接使用 vm.ToValue 包装 Go 结构体会得到非原生对象(字段名大小写/JSON 标签不一致), 因此统一走 JSON.parse。
func (jr *jsRuntime) toJSValue(vm *goja.Runtime, v any) (goja.Value, error) {
	if v == nil {
		return goja.Null(), nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if jr.parseJSON == nil {
		return vm.ToValue(v), nil
	}
	return jr.parseJSON(goja.Undefined(), vm.ToValue(string(raw)))
}

// hostCallValue 执行宿主能力调用并返回原生 JS 值; 权限拒绝/能力错误转为可被 JS try/catch 捕获的异常。
func (jr *jsRuntime) hostCallValue(vm *goja.Runtime, capName, method string, params map[string]any) goja.Value {
	result, rerr := dispatchHostCall(jr.m, jr.rec, jr.p.granted, jr.p.audit, jr.p.logf, capName, method, params)
	if rerr != nil {
		panic(vm.NewGoError(errors.New(rerr.Message)))
	}
	v, err := jr.toJSValue(vm, result)
	if err != nil {
		panic(vm.NewGoError(fmt.Errorf("宿主能力返回值转换失败: %v", err)))
	}
	return v
}

// jsField 读取 JS 对象字段(值为 null/undefined 时返回 undefined)。
func jsField(vm *goja.Runtime, v goja.Value, name string) goja.Value {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return goja.Undefined()
	}
	return v.ToObject(vm).Get(name)
}

// jsStringArg 读取必填字符串参数, 类型不符时向脚本抛出 TypeError。
func jsStringArg(vm *goja.Runtime, call goja.FunctionCall, idx int, label string) string {
	v := call.Argument(idx)
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		panic(vm.NewTypeError(label + " 不能为空"))
	}
	s, ok := v.Export().(string)
	if !ok {
		panic(vm.NewTypeError(label + " 必须为字符串"))
	}
	return s
}

// paramsFromJS 把 JS 传入的参数对象转换为 Go map(经 JSON 往返, 过滤函数等非 JSON 值)。
func paramsFromJS(vm *goja.Runtime, v goja.Value) map[string]any {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return map[string]any{}
	}
	raw, err := json.Marshal(v.Export())
	if err != nil {
		panic(vm.NewTypeError("参数无法序列化为 JSON: " + err.Error()))
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(vm.NewTypeError("params 必须为 JSON 对象"))
	}
	if out == nil {
		out = map[string]any{}
	}
	return out
}

// genericJSONFromJS 把任意 JS 值转换为 JSON 兼容的 Go 值。
func genericJSONFromJS(vm *goja.Runtime, v goja.Value, label string) any {
	if v == nil || goja.IsUndefined(v) {
		panic(vm.NewTypeError(label + " 不能为 undefined"))
	}
	raw, err := json.Marshal(v.Export())
	if err != nil {
		panic(vm.NewTypeError(label + " 无法序列化为 JSON: " + err.Error()))
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(vm.NewTypeError(label + " 不是合法的 JSON 值"))
	}
	return out
}

// jsLogText 把日志参数格式化为文本(对象/数组输出 JSON 文本便于排查)。
func jsLogText(v goja.Value) (out string) {
	if v == nil || goja.IsUndefined(v) {
		return "undefined"
	}
	if goja.IsNull(v) {
		return "null"
	}
	defer func() {
		if recover() != nil {
			out = "?"
		}
	}()
	exp := v.Export()
	switch exp.(type) {
	case map[string]any, []any:
		if raw, err := json.Marshal(exp); err == nil {
			return string(raw)
		}
	}
	return v.String()
}

// installSDKLocked 向 VM 注入 tl / termlink SDK 与 console, 仅暴露受控能力(无 require/文件/网络/定时器)。
func (jr *jsRuntime) installSDKLocked(vm *goja.Runtime) {
	// 日志: console.* 与 tl.log 统一写入插件独立日志([js] 前缀)。
	logFn := func(call goja.FunctionCall) goja.Value {
		parts := make([]string, 0, len(call.Arguments))
		for _, a := range call.Arguments {
			parts = append(parts, jsLogText(a))
		}
		jr.p.logf("[js] %s", strings.Join(parts, " "))
		return goja.Undefined()
	}
	consoleObj := vm.NewObject()
	for _, name := range []string{"log", "info", "warn", "error", "debug"} {
		_ = consoleObj.Set(name, logFn)
	}
	_ = vm.Set("console", consoleObj)

	tl := vm.NewObject()
	pluginMeta := vm.NewObject()
	_ = pluginMeta.Set("id", jr.rec.manifest.ID)
	_ = pluginMeta.Set("name", jr.rec.manifest.Name)
	_ = pluginMeta.Set("version", jr.rec.manifest.Version)
	_ = pluginMeta.Set("runtime", "js")
	_ = tl.Set("plugin", pluginMeta)
	_ = tl.Set("log", logFn)

	// 注册方法: tl.register(method, handler), handler 接收 params 对象并返回结果对象。
	_ = tl.Set("register", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 2 {
			panic(vm.NewTypeError("tl.register(method, handler) 需要两个参数"))
		}
		name := strings.TrimSpace(call.Argument(0).String())
		if !pluginMethodRe.MatchString(name) {
			panic(vm.NewTypeError("方法名非法: " + name))
		}
		fn, ok := goja.AssertFunction(call.Argument(1))
		if !ok {
			panic(vm.NewTypeError("tl.register 的第二个参数必须是函数"))
		}
		if _, dup := jr.handlers[name]; dup {
			panic(vm.NewTypeError("方法重复注册: " + name))
		}
		jr.handlers[name] = fn
		return goja.Undefined()
	})

	// 通用宿主能力调用: tl.hostCall(cap, method, params) -> 宿主返回结果(权限不足时抛出异常)。
	_ = tl.Set("hostCall", func(call goja.FunctionCall) goja.Value {
		capName := strings.TrimSpace(call.Argument(0).String())
		method := strings.TrimSpace(call.Argument(1).String())
		params := paramsFromJS(vm, call.Argument(2))
		return jr.hostCallValue(vm, capName, method, params)
	})

	// storage 便捷封装: list() / get(key) / set(key, value) / delete(key)。
	storageObj := vm.NewObject()
	_ = storageObj.Set("list", func(goja.FunctionCall) goja.Value {
		return jsField(vm, jr.hostCallValue(vm, model.PluginPermStorage, "list", map[string]any{}), "keys")
	})
	_ = storageObj.Set("get", func(call goja.FunctionCall) goja.Value {
		key := jsStringArg(vm, call, 0, "key")
		return jsField(vm, jr.hostCallValue(vm, model.PluginPermStorage, "get", map[string]any{"key": key}), "value")
	})
	_ = storageObj.Set("set", func(call goja.FunctionCall) goja.Value {
		key := jsStringArg(vm, call, 0, "key")
		value := genericJSONFromJS(vm, call.Argument(1), "value")
		jr.hostCallValue(vm, model.PluginPermStorage, "set", map[string]any{"key": key, "value": value})
		return vm.ToValue(true)
	})
	_ = storageObj.Set("delete", func(call goja.FunctionCall) goja.Value {
		key := jsStringArg(vm, call, 0, "key")
		jr.hostCallValue(vm, model.PluginPermStorage, "delete", map[string]any{"key": key})
		return vm.ToValue(true)
	})
	_ = tl.Set("storage", storageObj)

	// clipboard 便捷封装: read() / write(text)。
	clipboardObj := vm.NewObject()
	_ = clipboardObj.Set("read", func(goja.FunctionCall) goja.Value {
		return jsField(vm, jr.hostCallValue(vm, model.PluginPermClipboard, "read", map[string]any{}), "text")
	})
	_ = clipboardObj.Set("write", func(call goja.FunctionCall) goja.Value {
		text := jsStringArg(vm, call, 0, "text")
		jr.hostCallValue(vm, model.PluginPermClipboard, "write", map[string]any{"text": text})
		return vm.ToValue(true)
	})
	_ = tl.Set("clipboard", clipboardObj)

	// sessions 只读封装: list()。
	sessionsObj := vm.NewObject()
	_ = sessionsObj.Set("list", func(goja.FunctionCall) goja.Value {
		return jsField(vm, jr.hostCallValue(vm, model.PluginPermSessions, "list", map[string]any{}), "sessions")
	})
	_ = tl.Set("sessions", sessionsObj)

	_ = vm.Set("termlink", tl)
	_ = vm.Set("tl", tl)
}

// callJS 处理内嵌 JS 后端的一次方法调用(调用方已持有 callSem)。
func (p *pluginProcess) callJS(ctx context.Context, method string, params map[string]any) (model.PluginCallResult, error) {
	if params == nil {
		params = map[string]any{}
	}
	jr := p.js
	if jr == nil {
		return model.PluginCallResult{}, errors.New("JS 运行时未初始化")
	}
	if jr.stopped.Load() {
		return model.PluginCallResult{}, p.exitErr()
	}
	p.logf("调用插件方法 %s (内嵌 JS 运行时)", method)
	raw, err := jr.invoke(ctx, method, params)
	if err != nil {
		// 超时/取消: 结束运行时并返回与进程后端一致的错误语义, 下次调用自动重建。
		if ctx.Err() != nil {
			p.terminate()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return model.PluginCallResult{}, errors.New("插件调用超时，已重置插件运行时")
			}
			return model.PluginCallResult{}, errors.New("插件调用已取消，已重置插件运行时")
		}
		if jr.stopped.Load() {
			return model.PluginCallResult{}, p.exitErr()
		}
		// 顶层脚本初始化失败视为运行时异常: 结束运行时并记录错误, 下次调用重新初始化。
		if jr.initFailed() {
			p.failJS(err)
		}
		p.logf("方法 %s 调用失败: %v", method, err)
		return model.PluginCallResult{}, err
	}
	res, derr := p.decodeResult(raw)
	if derr != nil {
		p.logf("方法 %s 结果无效: %v", method, derr)
		return model.PluginCallResult{}, derr
	}
	if res.OK {
		p.logf("方法 %s 执行成功", method)
	} else {
		p.logf("方法 %s 返回失败: %s", method, res.Error)
	}
	return res, nil
}

// terminateJS 停止内嵌 JS 运行时(幂等), 清理日志并推送状态。
func (p *pluginProcess) terminateJS() {
	p.stopping.Store(true)
	p.exitErrMsg.Store("插件运行时已停止")
	if p.js != nil {
		p.js.stop()
	}
	if !p.exited.CompareAndSwap(false, true) {
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
		}
		return
	}
	msg := "插件运行时已停止"
	p.logf("%s", msg)
	p.logMu.Lock()
	if p.logFile != nil {
		_ = p.logFile.Close()
		p.logFile = nil
	}
	p.logMu.Unlock()
	p.m.handleProcessExit(p, nil)
	p.closeOnce.Do(func() { close(p.done) })
}

// failJS 将初始化失败的 JS 运行时标记为异常结束(stopping=false, 由 handleProcessExit 记录错误状态)。
func (p *pluginProcess) failJS(err error) {
	if !p.exited.CompareAndSwap(false, true) {
		return
	}
	p.exitErrMsg.Store("插件 JS 运行时异常: " + err.Error())
	p.logf("插件 JS 运行时异常: %v", err)
	p.logMu.Lock()
	if p.logFile != nil {
		_ = p.logFile.Close()
		p.logFile = nil
	}
	p.logMu.Unlock()
	p.m.handleProcessExit(p, err)
	p.closeOnce.Do(func() { close(p.done) })
}
