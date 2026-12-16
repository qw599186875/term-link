package sftpdrag

import (
	"fmt"
	"log/slog"
)

// DragOut 生成远端清单并通过系统原生拖放把文件/文件夹拖出到资源管理器或桌面。
// 该调用会阻塞到用户松开鼠标且系统壳层完成（或放弃）数据读取。
func DragOut(req Request) error {
	m, err := BuildManifest(req.FS, req.ConnID, req.RemotePath, req.Name)
	if err != nil {
		slog.Warn("sftpdrag: 构建拖出清单失败", "conn", req.ConnID, "path", req.RemotePath, "err", err)
		return err
	}
	slog.Info("sftpdrag: 拖出清单就绪",
		"conn", req.ConnID, "root", m.RootRemotePath, "name", m.RootName,
		"files", m.FileCount, "dirs", m.DirCount, "bytes", m.TotalBytes)
	if err := startNativeDrag(m, req.FS, req.ConnID, req.RunOnUI); err != nil {
		slog.Error("sftpdrag: 原生拖放失败", "root", m.RootRemotePath, "err", err)
		return fmt.Errorf("拖拽下载失败: %w", err)
	}
	return nil
}
