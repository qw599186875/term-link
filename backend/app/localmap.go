package app

import (
	"os"
	"path/filepath"
	"strings"

	"termlink/backend/model"
)

// LocalPathCheck 检查本机路径是否存在并返回类型(文件/文件夹), 供「文件映射」展示状态与校验。
func (a *App) LocalPathCheck(localPath string) model.LocalPathInfo {
	p := strings.TrimSpace(localPath)
	info := model.LocalPathInfo{Path: p}
	if p == "" {
		info.Error = "路径为空"
		return info
	}
	// 支持 ~ 前缀展开为用户主目录(与终端习惯一致)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimLeft(p[1:], `/\`))
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Path = abs
	info.Name = filepath.Base(abs)
	fi, err := os.Stat(abs)
	if err != nil {
		info.Exists = false
		if os.IsNotExist(err) {
			info.Error = "路径不存在"
		} else {
			info.Error = err.Error()
		}
		return info
	}
	info.Exists = true
	if fi.IsDir() {
		info.Kind = model.LocalMappingDir
	} else {
		info.Kind = model.LocalMappingFile
	}
	return info
}
