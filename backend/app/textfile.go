package app

import (
	"os"
)

// SaveTextFile 以 UTF-8 写入文本文件(域级导入导出用)。
func (a *App) SaveTextFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}

// ReadTextFile 读取文本文件内容(域级导入导出用)。
func (a *App) ReadTextFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
