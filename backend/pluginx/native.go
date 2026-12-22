package pluginx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"termlink/backend/model"
)

// NativeHandler 原生插件处理器接口。
// 原生插件编译在主程序内、进程内直接调用, 无外部进程/脚本运行时依赖;
// 返回 map 使用与外部插件一致的 JSON 结果结构(ok/message/error/state/clipboard/file)。
type NativeHandler interface {
	Call(ctx context.Context, method string, params map[string]any, host NativeHost) (map[string]any, error)
}

// NativeHandlerFunc 适配函数类型的原生插件处理器。
type NativeHandlerFunc func(ctx context.Context, method string, params map[string]any, host NativeHost) (map[string]any, error)

// Call 实现 NativeHandler。
func (f NativeHandlerFunc) Call(ctx context.Context, method string, params map[string]any, host NativeHost) (map[string]any, error) {
	return f(ctx, method, params, host)
}

// NativeHost 原生插件调用宿主能力的接口(storage/clipboard/sessions)。
// 实现内部复用 dispatchHostCall, 与外部插件共用同一套权限校验与审计。
type NativeHost interface {
	Call(capName, method string, params map[string]any) (any, error)
}

// nativeHostBridge 将宿主能力调用桥接到当前插件记录与授权集合。
type nativeHostBridge struct {
	p *pluginProcess
}

// Call 调用宿主能力; 未授权或未知能力返回中文错误。
func (h nativeHostBridge) Call(capName, method string, params map[string]any) (any, error) {
	if h.p == nil {
		return nil, errors.New("原生插件上下文未初始化")
	}
	if params == nil {
		params = map[string]any{}
	}
	result, rerr := dispatchHostCall(h.p.m, h.p.rec, h.p.granted, h.p.audit, h.p.logf, capName, method, params)
	if rerr != nil {
		return nil, errors.New(rerr.Message)
	}
	return result, nil
}

// nativeRuntime 原生插件运行时(进程内 Go 处理器)。
type nativeRuntime struct {
	rec     *pluginRecord
	handler NativeHandler
}

// startNativeProcessLocked 创建原生插件运行时: 按清单 entry 查找宿主注册的处理器并打开插件日志。
// 调用方需持有 m.mu。
func (m *Manager) startNativeProcessLocked(rec *pluginRecord, granted []string) (*pluginProcess, error) {
	entry := rec.manifest.Backend.Entry
	handler := m.nativeHandlers[entry]
	if handler == nil {
		return nil, fmt.Errorf("原生插件处理器未注册: %s", entry)
	}
	logFile, err := openPluginLog(m.logPath(rec.manifest.ID))
	if err != nil {
		return nil, fmt.Errorf("打开插件日志失败: %w", err)
	}
	p := newPluginProcess(m, rec, granted, nil, nil, nil, nil, logFile)
	p.exitErrMsg.Store("原生插件运行时已停止")
	p.native = &nativeRuntime{rec: rec, handler: handler}
	p.logf("原生插件运行时已就绪 handler=%s（主程序内 Go 处理器）", entry)
	return p, nil
}

// invokeNative 执行原生处理器并捕获 panic, 避免插件异常拖垮主程序。
func invokeNative(ctx context.Context, h NativeHandler, method string, params map[string]any, host NativeHost) (result map[string]any, err error) {
	defer func() {
		if r := recover(); r != nil {
			result = nil
			err = fmt.Errorf("原生插件执行异常: %v", r)
		}
	}()
	return h.Call(ctx, method, params, host)
}

// callNative 处理原生插件的一次方法调用(调用方已持有 callSem)。
func (p *pluginProcess) callNative(ctx context.Context, method string, params map[string]any) (model.PluginCallResult, error) {
	if params == nil {
		params = map[string]any{}
	}
	nr := p.native
	if nr == nil || nr.handler == nil {
		return model.PluginCallResult{}, errors.New("原生插件运行时未初始化")
	}
	p.logf("调用插件方法 %s (原生 Go 处理器)", method)
	raw, err := invokeNative(ctx, nr.handler, method, params, nativeHostBridge{p: p})
	if err != nil {
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return model.PluginCallResult{}, errors.New("插件调用超时")
			}
			return model.PluginCallResult{}, errors.New("插件调用已取消")
		}
		p.logf("方法 %s 调用失败: %v", method, err)
		return model.PluginCallResult{}, err
	}
	if raw == nil {
		raw = map[string]any{"ok": true}
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		p.logf("方法 %s 结果无法序列化: %v", method, err)
		return model.PluginCallResult{}, fmt.Errorf("原生插件返回结果无法序列化: %w", err)
	}
	res, derr := p.decodeResult(encoded)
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

// terminateNative 停止原生插件运行时(幂等), 关闭日志并推送停止状态。
func (p *pluginProcess) terminateNative() {
	p.stopping.Store(true)
	p.exitErrMsg.Store("原生插件运行时已停止")
	if !p.exited.CompareAndSwap(false, true) {
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
		}
		return
	}
	p.logf("原生插件运行时已停止")
	p.logMu.Lock()
	if p.logFile != nil {
		_ = p.logFile.Close()
		p.logFile = nil
	}
	p.logMu.Unlock()
	p.m.handleProcessExit(p, nil)
	p.closeOnce.Do(func() { close(p.done) })
}
