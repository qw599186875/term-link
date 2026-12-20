package pluginx

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"termlink/backend/model"
)

var pluginMethodRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,95}$`)

// Call 调用插件方法(面板动作), 自动按需启动插件进程并施加调用超时。
// params 统一约定为 {"state": 面板状态, "prompt": 提示输入, "file": 文本文件, "extra": 动作附加参数}。
func (m *Manager) Call(ctx context.Context, pluginID, method string, params map[string]any) (model.PluginCallResult, error) {
	if m.initErr != nil {
		return model.PluginCallResult{}, m.initErr
	}
	method = strings.TrimSpace(method)
	if !pluginMethodRe.MatchString(method) {
		return model.PluginCallResult{}, fmt.Errorf("插件方法名非法: %q", method)
	}
	m.mu.Lock()
	rec, ok := m.records[pluginID]
	if !ok {
		m.mu.Unlock()
		return model.PluginCallResult{}, fmt.Errorf("插件不存在: %s", pluginID)
	}
	timeoutSecs := rec.manifest.Backend.TimeoutSecs
	if timeoutSecs <= 0 {
		timeoutSecs = DefaultTimeoutSecs
	}
	m.mu.Unlock()

	proc, err := m.ensureProcess(rec)
	if err != nil {
		return model.PluginCallResult{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSecs)*time.Second)
	defer cancel()
	res, err := proc.call(callCtx, method, params)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return model.PluginCallResult{}, errors.New("插件调用已取消")
		}
		return model.PluginCallResult{}, err
	}
	return res, nil
}
