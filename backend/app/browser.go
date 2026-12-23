// 会话浏览器的 Wails 绑定门面: 前端点击终端右上角「浏览器」按钮后调用。
package app

import (
	"termlink/backend/browserx"
	"termlink/backend/model"
)

// BrowserOpen 打开指定 SSH 会话的代理浏览器。
// allowExec=false 时若探测到服务器禁止 TCP 转发, 不启动资源, 返回 NeedExecConfirm=true;
// 前端向用户二次确认后再以 allowExec=true 调用, 启用 exec 兼容模式。
// profileMode: session(默认, 会话独立 profile) | global(系统日常浏览器 profile)。
func (a *App) BrowserOpen(sessionID string, allowExec bool, profileMode string) (model.BrowserOpenResult, error) {
	if a.browser == nil {
		return model.BrowserOpenResult{}, errNoService
	}
	return a.browser.Open(sessionID, allowExec, profileMode)
}

// BrowserStatus 查询指定 SSH 会话的浏览器运行状态。
func (a *App) BrowserStatus(sessionID string) model.BrowserStatus {
	if a.browser == nil {
		return model.BrowserStatus{SessionID: sessionID}
	}
	return a.browser.Status(sessionID)
}

// BrowserClose 关闭指定 SSH 会话的代理浏览器(结束浏览器进程并停止本地代理)。
func (a *App) BrowserClose(sessionID string) error {
	if a.browser == nil {
		return errNoService
	}
	return a.browser.Close(sessionID)
}

// BrowserDetect 按浏览器选择探测可执行文件路径(全局设置页展示与重新探测)。
// agent: edge | chrome | 360 | custom; customPath 仅 agent=custom 时生效。
func (a *App) BrowserDetect(agent, customPath string) model.BrowserDetectResult {
	return browserx.DetectBrowser(agent, customPath)
}
