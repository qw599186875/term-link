// Package dockerx 经 SSH 对远端 Docker 做轻量运维: 容器列表/日志(只读) + 启停重启。
// 所有动作都由前端二次确认后触发; 容器标识严格校验, 避免拼接进 shell 造成注入。
package dockerx

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"termlink/backend/model"
)

// Executor 远端命令执行接口(由 sshx.ConnManager 适配)。
// 使用带校验的版本: docker 未安装/无权限时退出码非 0, 需要拿到错误与输出。
type Executor interface {
	ExecOutputChecked(connID, command string) (string, error)
}

// Docker 远端 Docker 客户端。
type Docker struct {
	exec Executor
}

func New(exec Executor) *Docker { return &Docker{exec: exec} }

// containerIDPattern 容器 id/名称白名单: 首字符字母数字, 其余允许 _ . -。
var containerIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// ValidateContainer 校验容器标识, 供动作与日志查询复用。
func ValidateContainer(id string) error {
	if !containerIDPattern.MatchString(id) {
		return errors.New("非法的容器标识: " + id)
	}
	return nil
}

// List 列出全部容器(含已停止)。docker 不可用时返回 Available=false 与原因。
func (d *Docker) List(connID string) (*model.DockerListResult, error) {
	out, err := d.exec.ExecOutputChecked(connID,
		`docker ps -a --format '{{.ID}}\t{{.Names}}\t{{.Image}}\t{{.State}}\t{{.Status}}\t{{.RunningFor}}\t{{.Ports}}' 2>&1`)
	if err != nil {
		// 未安装/未启动/无权限: 归为「不可用」而不是异常, 前端显示兜底提示。
		if msg, ok := unavailableReason(err.Error()); ok {
			return &model.DockerListResult{Available: false, Message: msg, Containers: []model.DockerContainer{}}, nil
		}
		return nil, err
	}
	if msg, ok := unavailableReason(out); ok {
		return &model.DockerListResult{Available: false, Message: msg, Containers: []model.DockerContainer{}}, nil
	}
	return &model.DockerListResult{Available: true, Containers: ParseList(out)}, nil
}

// unavailableReason 识别常见的「命令不存在/无权限/守护进程未运行」输出。
func unavailableReason(text string) (string, bool) {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "command not found") || strings.Contains(t, "executable file not found"):
		return "远端未安装 docker(或不在 PATH 中)", true
	case strings.Contains(t, "permission denied"):
		return "无权限访问 docker: 需要 root 或加入 docker 组", true
	case strings.Contains(t, "cannot connect to the docker daemon") || strings.Contains(t, "is the docker daemon running"):
		return "Docker 守护进程未运行或套接字不可访问", true
	}
	return "", false
}

// ParseList 解析 `docker ps -a --format` 的制表符分隔输出。
func ParseList(out string) []model.DockerContainer {
	list := []model.DockerContainer{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 6 {
			continue
		}
		padding := func(v string) string { return strings.TrimSpace(v) }
		list = append(list, model.DockerContainer{
			ID:         padding(f[0]),
			Name:       padding(f[1]),
			Image:      padding(f[2]),
			State:      padding(f[3]),
			Status:     padding(f[4]),
			RunningFor: padding(f[5]),
			Ports:      strings.TrimSpace(strings.Join(f[6:], "\t")),
		})
	}
	return list
}

// Action 执行容器动作: start/stop/restart。返回 docker 命令输出(成功时多为容器名)。
func (d *Docker) Action(connID, action, id string) (string, error) {
	switch action {
	case "start", "stop", "restart":
	default:
		return "", errors.New("不支持的容器操作: " + action)
	}
	if err := ValidateContainer(id); err != nil {
		return "", err
	}
	out, err := d.exec.ExecOutputChecked(connID, fmt.Sprintf("docker %s %s 2>&1", action, id))
	if err != nil {
		return out, fmt.Errorf("docker %s 失败: %s", action, strings.TrimSpace(out))
	}
	return strings.TrimSpace(out), nil
}

// Logs 读取容器最近 tail 行日志(只读), tail 限定 1..2000。
func (d *Docker) Logs(connID, id string, tail int) (string, error) {
	if err := ValidateContainer(id); err != nil {
		return "", err
	}
	if tail <= 0 || tail > 2000 {
		tail = 200
	}
	out, err := d.exec.ExecOutputChecked(connID,
		fmt.Sprintf("docker logs --tail %s %s 2>&1", strconv.Itoa(tail), id))
	if err != nil {
		return out, fmt.Errorf("读取容器日志失败: %s", strings.TrimSpace(out))
	}
	return out, nil
}
