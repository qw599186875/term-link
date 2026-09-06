package app

import (
	"os"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// ExportAllDataToFile 弹保存对话框并写入导出 JSON。
func (a *App) ExportAllDataToFile() (string, error) {
	data, err := a.store.ExportAllData()
	if err != nil {
		return "", err
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "导出 TermLink 会话数据",
		DefaultFilename: "termlink-sessions.json",
		Filters: []runtime.FileFilter{
			{DisplayName: "JSON (*.json)", Pattern: "*.json"},
		},
	})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// ImportAllDataFromFile 弹打开对话框并导入会话数据。
func (a *App) ImportAllDataFromFile() (string, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "导入 TermLink 会话数据",
		Filters: []runtime.FileFilter{
			{DisplayName: "JSON (*.json)", Pattern: "*.json"},
		},
	})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return path, err
	}
	return path, a.store.ImportAllData(string(raw))
}
