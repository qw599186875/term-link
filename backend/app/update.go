package app

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"termlink/backend/events"
	"termlink/backend/update"
)

// AppVersion 返回当前应用版本号, 前端「关于」与更新弹窗统一从这里取, 避免多处硬编码。
func (a *App) AppVersion() string {
	return update.Version
}

// CheckUpdate 检查是否有新版本: 优先 Gitee, 失败再回退 GitHub。
// 只返回版本信息与下载地址, 不自动下载、不修改本机文件; 下载与安装需前端二次确认。
func (a *App) CheckUpdate() (*update.Info, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	start := time.Now()
	info, err := update.Check(ctx, update.Version)
	if err != nil {
		slog.Warn("update: 检查更新失败", "current", update.Version, "elapsedMs", time.Since(start).Milliseconds(), "err", err)
		return nil, err
	}
	return info, nil
}

// DownloadUpdate 下载更新安装包到数据目录 updates 下, 下载过程推送 update-progress 事件。
// 仅允许 Gitee / GitHub 的 https 地址, 完成后返回本地文件绝对路径。
func (a *App) DownloadUpdate(rawURL, fileName string) (string, error) {
	dir := filepath.Join(a.store.DataDir(), "updates")
	path, err := update.Download(context.Background(), update.DownloadOptions{
		URL:      rawURL,
		Dir:      dir,
		FileName: fileName,
		Progress: func(downloaded, total int64) {
			percent := 0
			if total > 0 {
				percent = int(downloaded * 100 / total)
				if percent > 100 {
					percent = 100
				}
			}
			if app := application.Get(); app != nil {
				app.Event.Emit(events.UpdateProgress, events.UpdateProgressPayload{
					Downloaded: downloaded,
					Total:      total,
					Percent:    percent,
				})
			}
		},
	})
	if err != nil {
		slog.Warn("update: 下载更新包失败", "url", rawURL, "file", fileName, "err", err)
		return "", err
	}
	return path, nil
}

// RunUpdateInstaller 启动已下载的安装程序, 并在稍后退出当前应用(由前端二次确认后调用)。
// 只允许运行数据目录 updates 下的 .exe, 避免被传入任意可执行文件路径。
func (a *App) RunUpdateInstaller(installerPath string) error {
	updatesDir, err := filepath.Abs(filepath.Join(a.store.DataDir(), "updates"))
	if err != nil {
		return errors.New("无法解析更新目录")
	}
	target, err := filepath.Abs(strings.TrimSpace(installerPath))
	if err != nil || target == "" {
		return errors.New("安装包路径无效")
	}
	rel, err := filepath.Rel(updatesDir, target)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return errors.New("安装包不在更新目录内，已拒绝执行")
	}
	if !strings.HasSuffix(strings.ToLower(target), ".exe") {
		return errors.New("更新包不是可执行安装程序")
	}
	if err := update.LaunchInstaller(target); err != nil {
		slog.Error("update: 启动安装程序失败", "path", target, "err", err)
		return err
	}
	slog.Info("update: 已启动安装程序，应用即将退出", "path", target)
	// 延迟退出: 安装程序在 2 秒后拉起, 这里留 1 秒让前端收到结果并提示, 再退出释放文件锁。
	time.AfterFunc(1200*time.Millisecond, func() {
		if app := application.Get(); app != nil {
			app.Quit()
		}
	})
	return nil
}
