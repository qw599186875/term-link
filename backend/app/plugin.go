package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"termlink/backend/events"
	"termlink/backend/model"
	"termlink/backend/pluginx"
	"termlink/backend/pluginx/nativecrypto"
	"termlink/backend/store"
)

const (
	// maxPluginTextFileBytes 插件配置文件读写上限(2MB), 防止误选超大文件拖垮界面。
	maxPluginTextFileBytes = 2 << 20
)

// newPluginManager 按当前数据目录与全局设置组装插件管理器。
// 剪贴板与会话列表能力通过回调注入, 避免 pluginx 包直接依赖 Wails 运行时与存储实现。
func newPluginManager(st *store.Store, emit events.Func) *pluginx.Manager {
	return pluginx.New(pluginx.Options{
		DataDir: st.DataDir(),
		Emit:    emit,
		// 会话摘要仅暴露 id/名称/协议/地址/用户, 绝不包含密码、私钥等凭据字段。
		Sessions: func() []model.PluginSessionInfo {
			list := st.Sessions()
			out := make([]model.PluginSessionInfo, 0, len(list))
			for _, s := range list {
				out = append(out, model.PluginSessionInfo{
					ID:       s.ID,
					Name:     s.Name,
					Protocol: s.Protocol,
					Host:     s.Host,
					Port:     int(s.Port),
					Username: s.Username,
				})
			}
			return out
		},
		ClipboardSet: func(text string) error {
			app := application.Get()
			if app == nil || app.Clipboard == nil {
				return errors.New("剪贴板服务不可用")
			}
			if !app.Clipboard.SetText(text) {
				return errors.New("写入系统剪贴板失败")
			}
			return nil
		},
		ClipboardGet: func() (string, error) {
			app := application.Get()
			if app == nil || app.Clipboard == nil {
				return "", errors.New("剪贴板服务不可用")
			}
			text, ok := app.Clipboard.Text()
			if !ok {
				return "", errors.New("读取系统剪贴板失败")
			}
			return text, nil
		},
		PythonPath: func() string {
			return st.Settings().PluginPythonPath
		},
		// 原生插件处理器表: 编译进主程序的 Go 实现, 按清单 backend.entry 匹配。
		NativeHandlers: map[string]pluginx.NativeHandler{
			"crypto": nativecrypto.NewHandler(),
		},
	})
}

// requirePlugins 返回插件管理器, 服务尚未组装时返回统一错误。
func (a *App) requirePlugins() (*pluginx.Manager, error) {
	if a.plugins == nil {
		return nil, errNoService
	}
	return a.plugins, nil
}

/** ---------- 插件管理绑定 ---------- */

// PluginList 列出全部已安装插件及其授权/运行状态。
func (a *App) PluginList() ([]model.PluginInfo, error) {
	m, err := a.requirePlugins()
	if err != nil {
		return nil, err
	}
	return m.List()
}

// PluginPermissionCatalog 返回宿主支持的权限目录(名称与说明), 供安装确认界面展示。
func (a *App) PluginPermissionCatalog() []model.PluginPermissionInfo {
	return pluginx.PermissionCatalog()
}

// PluginPickZip 弹出文件对话框选择插件包(.zip), 取消返回空串。
func (a *App) PluginPickZip() (string, error) {
	return openFileDialog("选择插件包", []application.FileFilter{
		{DisplayName: "插件包 (*.zip)", Pattern: "*.zip"},
	})
}

// PluginPrepareImport 校验并解压插件包到暂存目录, 返回预览(不安装、不启用)。
func (a *App) PluginPrepareImport(zipPath string) (model.PluginImportPreview, error) {
	m, err := a.requirePlugins()
	if err != nil {
		return model.PluginImportPreview{}, err
	}
	if strings.TrimSpace(zipPath) == "" {
		return model.PluginImportPreview{}, errors.New("未选择插件包")
	}
	return m.PrepareImportZip(zipPath)
}

// PluginConfirmImport 用户确认权限后正式安装插件(默认启用, 首次调用时启动进程)。
func (a *App) PluginConfirmImport(stagingID string) (model.PluginInfo, error) {
	m, err := a.requirePlugins()
	if err != nil {
		return model.PluginInfo{}, err
	}
	return m.ConfirmImport(stagingID)
}

// PluginCancelImport 取消导入并清理暂存目录。
func (a *App) PluginCancelImport(stagingID string) error {
	m, err := a.requirePlugins()
	if err != nil {
		return err
	}
	m.CancelImport(stagingID)
	return nil
}

// PluginApproveEnable 确认插件申请的权限并启用(须授权清单声明的全部权限)。
func (a *App) PluginApproveEnable(id string, granted []string) (model.PluginInfo, error) {
	m, err := a.requirePlugins()
	if err != nil {
		return model.PluginInfo{}, err
	}
	return m.ApproveAndEnable(id, granted)
}

// PluginSetEnabled 启用/禁用插件(禁用会停止其进程)。
func (a *App) PluginSetEnabled(id string, enabled bool) error {
	m, err := a.requirePlugins()
	if err != nil {
		return err
	}
	return m.SetEnabled(id, enabled)
}

// PluginRestart 重启插件进程(便于验证配置或从错误状态恢复)。
func (a *App) PluginRestart(id string) error {
	m, err := a.requirePlugins()
	if err != nil {
		return err
	}
	return m.Restart(id)
}

// PluginUninstall 卸载插件(内置示例插件不允许卸载); deleteData 为 true 时同时删除插件私有数据。
func (a *App) PluginUninstall(id string, deleteData bool) error {
	m, err := a.requirePlugins()
	if err != nil {
		return err
	}
	return m.Uninstall(id, deleteData)
}

// PluginLogs 读取插件日志尾部(行数上限 1000)。
func (a *App) PluginLogs(id string, lines int) (string, error) {
	m, err := a.requirePlugins()
	if err != nil {
		return "", err
	}
	return m.Logs(id, lines)
}

// PluginPanelGet 返回指定插件面板的完整定义(要求插件已授权启用)。
func (a *App) PluginPanelGet(pluginID, panelID string) (model.PluginPanelInfo, error) {
	m, err := a.requirePlugins()
	if err != nil {
		return model.PluginPanelInfo{}, err
	}
	return m.PanelGet(pluginID, panelID)
}

// PluginSetOpenLocation 设置插件面板的打开位置覆盖(空串恢复跟随清单声明, tab=标签页, window=独立窗口)。
func (a *App) PluginSetOpenLocation(pluginID, panelID, location string) error {
	m, err := a.requirePlugins()
	if err != nil {
		return err
	}
	return m.SetOpenLocation(pluginID, panelID, location)
}

// PluginCall 调用插件方法(面板动作), 自动按需启动插件进程并施加超时。
func (a *App) PluginCall(pluginID, method string, params map[string]any) (model.PluginCallResult, error) {
	m, err := a.requirePlugins()
	if err != nil {
		return model.PluginCallResult{}, err
	}
	return m.Call(context.Background(), pluginID, method, params)
}

// PluginWebURL 返回网页面板的受控 iframe 地址(仅监听本机回环随机端口, 要求插件已授权启用)。
func (a *App) PluginWebURL(pluginID, panelID string) (string, error) {
	m, err := a.requirePlugins()
	if err != nil {
		return "", err
	}
	return m.WebURL(pluginID, panelID)
}

// PluginHostCall 供网页面板(iframe 内的插件前端)调用宿主能力, 与插件后端进程共用权限校验与审计。
func (a *App) PluginHostCall(pluginID, capName, method string, params map[string]any) (any, error) {
	m, err := a.requirePlugins()
	if err != nil {
		return nil, err
	}
	return m.HostCall(pluginID, capName, method, params)
}

/** ---------- 面板文件读写辅助(导入配置 / 导出配置) ---------- */

// PluginPickFile 弹出打开文件对话框, 按扩展名过滤(如 ["json","txt"]), 取消返回空串。
func (a *App) PluginPickFile(title string, extensions []string) (string, error) {
	var filters []application.FileFilter
	var patterns []string
	for _, ext := range extensions {
		ext = strings.TrimPrefix(strings.TrimSpace(ext), ".")
		if ext == "" {
			continue
		}
		patterns = append(patterns, "*."+ext)
	}
	if len(patterns) > 0 {
		filters = append(filters, application.FileFilter{
			DisplayName: strings.TrimSpace(title) + " (" + strings.Join(patterns, ", ") + ")",
			Pattern:     strings.Join(patterns, ";"),
		})
	}
	filters = append(filters, application.FileFilter{DisplayName: "所有文件 (*.*)", Pattern: "*.*"})
	return openFileDialog(title, filters)
}

// PluginReadTextFile 读取用户选中的文本文件(上限 2MB), 返回文件名与内容。
func (a *App) PluginReadTextFile(path string) (model.PluginFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return model.PluginFile{}, fmt.Errorf("读取文件失败: %w", err)
	}
	if info.IsDir() {
		return model.PluginFile{}, errors.New("选中的是目录，请选择文件")
	}
	if info.Size() > maxPluginTextFileBytes {
		return model.PluginFile{}, fmt.Errorf("文件过大（%d 字节），上限 %d 字节", info.Size(), maxPluginTextFileBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return model.PluginFile{}, fmt.Errorf("读取文件失败: %w", err)
	}
	return model.PluginFile{Name: filepath.Base(path), Content: string(data)}, nil
}

// PluginSaveTextFile 弹出保存文件对话框并写入文本内容, 返回实际保存路径(取消返回空串)。
func (a *App) PluginSaveTextFile(title, defaultName, content string) (string, error) {
	if len(content) > maxPluginTextFileBytes*2 {
		return "", fmt.Errorf("内容过大（%d 字节），无法保存", len(content))
	}
	name := strings.TrimSpace(defaultName)
	if name == "" {
		name = "termlink-export.json"
	}
	// 默认文件名只保留文件名部分, 避免把路径分隔符带进对话框。
	name = filepath.Base(name)
	filters := []application.FileFilter{{DisplayName: "JSON 文件 (*.json)", Pattern: "*.json"}}
	filters = append(filters, application.FileFilter{DisplayName: "所有文件 (*.*)", Pattern: "*.*"})
	path, err := saveFileDialog(title, name, filters)
	if err != nil || path == "" {
		return path, err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("保存文件失败: %w", err)
	}
	return path, nil
}
