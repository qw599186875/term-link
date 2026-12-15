package app

import (
	"errors"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var errDialogUnavailable = errors.New("应用尚未就绪, 无法打开文件对话框")

// openFileDialog 弹出打开文件对话框(单文件选择), 取消返回空串。
func openFileDialog(title string, filters []application.FileFilter) (string, error) {
	app := application.Get()
	if app == nil {
		return "", errDialogUnavailable
	}
	opts := &application.OpenFileDialogOptions{
		Title:          title,
		Filters:        filters,
		CanChooseFiles: true,
	}
	return app.Dialog.OpenFileWithOptions(opts).PromptForSingleSelection()
}

// openDirDialog 弹出选择目录对话框, 取消返回空串。
func openDirDialog(title string) (string, error) {
	app := application.Get()
	if app == nil {
		return "", errDialogUnavailable
	}
	opts := &application.OpenFileDialogOptions{
		Title:                title,
		CanChooseDirectories: true,
		CanChooseFiles:       false,
	}
	return app.Dialog.OpenFileWithOptions(opts).PromptForSingleSelection()
}

// saveFileDialog 弹出保存文件对话框, 取消返回空串。
func saveFileDialog(title, defaultName string, filters []application.FileFilter) (string, error) {
	app := application.Get()
	if app == nil {
		return "", errDialogUnavailable
	}
	opts := &application.SaveFileDialogOptions{
		Title:                title,
		Filename:             defaultName,
		Filters:              filters,
		CanCreateDirectories: true,
	}
	return app.Dialog.SaveFileWithOptions(opts).PromptForSingleSelection()
}

// ExportAllDataToFile 弹保存对话框并写入导出 JSON。
func (a *App) ExportAllDataToFile() (string, error) {
	data, err := a.store.ExportAllData()
	if err != nil {
		return "", err
	}
	path, err := saveFileDialog("导出 TermLink 会话数据", "termlink-sessions.json", []application.FileFilter{
		{DisplayName: "JSON (*.json)", Pattern: "*.json"},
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
	path, err := openFileDialog("导入 TermLink 会话数据", []application.FileFilter{
		{DisplayName: "JSON (*.json)", Pattern: "*.json"},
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
