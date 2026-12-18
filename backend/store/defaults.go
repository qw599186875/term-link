package store

import (
	"strconv"

	"termlink/backend/model"
)

// defaultServers 固定 9 条内置服务器(首启写入)。
func defaultServers() []model.ServerConfig {
	now := model.NowISO()
	return []model.ServerConfig{
		{ID: model.ServerTFTP, Name: "TFTP 服务器", ServerType: model.ServerTFTP, Port: 69,
			TFTPRoot: `C:\tftp-root`, TFTPBind: "0.0.0.0",
			TFTPShowDownloadOK: true, TFTPShowUploadOK: true, TFTPBufSize: 8192,
			AutoStopSeconds: 3600, UpdatedAt: now},
		{ID: model.ServerFTP, Name: "FTP 服务器", ServerType: model.ServerFTP, Port: 21,
			FTPRoot: "", FTPUsername: "admin", FTPAllowAnonymous: false, AutoStopSeconds: 3600, UpdatedAt: now},
		{ID: model.ServerHTTP, Name: "HTTP 服务器", ServerType: model.ServerHTTP, Port: 8080,
			HTTPRoot: `C:\http-root`, HTTPBind: "0.0.0.0", HTTPDirectoryListing: true, AutoStopSeconds: 3600, UpdatedAt: now},
		{ID: model.ServerSSH, Name: "SSH/SFTP 服务器", ServerType: model.ServerSSH, Port: 22,
			SSHBind: "127.0.0.1", SSHUsername: "admin", SSHPassword: "admin",
			SSHAllowPassword: true, SSHAllowPubkey: true, AutoStopSeconds: 3600, UpdatedAt: now},
		{ID: model.ServerTelnet, Name: "Telnet 服务器", ServerType: model.ServerTelnet, Port: 23,
			TelnetMaxConn: 10, AutoStopSeconds: 3600, UpdatedAt: now},
		{ID: model.ServerNFS, Name: "NFS 服务器", ServerType: model.ServerNFS, Port: 2049,
			NFSSharedDir: `C:\nfs-share`, AutoStopSeconds: 3600, UpdatedAt: now},
		{ID: model.ServerVNC, Name: "VNC 服务器", ServerType: model.ServerVNC, Port: 5900,
			VNCReadOnly: false, AutoStopSeconds: 3600, UpdatedAt: now},
		{ID: model.ServerCron, Name: "Cron 服务器", ServerType: model.ServerCron, Port: 0,
			CronTasks: "[]", AutoStopSeconds: 3600, UpdatedAt: now},
		{ID: model.ServerIperf, Name: "Iperf 服务器", ServerType: model.ServerIperf, Port: 5201,
			AutoStopSeconds: 3600, UpdatedAt: now},
	}
}

// demoCommands 命令库首启示例(节选, 目录三级结构示范)。
func demoCommands() []model.Command {
	items := []struct {
		cmd, note, folder string
	}{
		{"cat /etc/os-release", "查看系统版本", "Linux系统/系统信息"},
		{"uname -a", "查看内核版本", "Linux系统/系统信息"},
		{"free -h", "查看内存信息", "Linux系统/系统信息"},
		{"df -h", "查看磁盘使用", "Linux系统/磁盘管理"},
		{"top", "实时查看进程", "Linux系统/资源监控"},
		{"ps aux --sort=-%cpu | head -20", "CPU 占用最高进程", "Linux系统/资源监控"},
		{"systemctl restart {服务名}", "重启服务", "Linux系统/服务管理"},
		{"tail -f /var/log/messages", "跟踪系统日志", "日志分析/系统日志"},
		{"docker ps", "查看运行容器", "Docker/容器管理"},
		{"docker logs -f --tail 200 {容器名}", "跟踪容器日志", "Docker/容器管理"},
		{"kubectl get pods -A", "查看全部 Pod", "Kubernetes/资源查看"},
		{"git log --oneline -20", "最近提交", "Git/提交记录"},
	}
	now := model.NowISO()
	out := make([]model.Command, 0, len(items))
	for i, it := range items {
		out = append(out, model.Command{
			ID:         "demo-cmd-" + strconv.Itoa(i+1),
			Name:       it.note,
			Command:    it.cmd,
			Note:       it.note,
			FolderPath: "/示例命令/" + it.folder,
			SortOrder:  uint32(i),
			CreatedAt:  now,
		})
	}
	return out
}
