// Package dockerx 经 SSH 对远端 Docker 做轻量运维: 容器/镜像查询(只读) + 启停重启暂停 + 容器内执行命令。
// 所有动作都由前端二次确认后触发; 容器/镜像标识严格校验, 避免拼接进 shell 造成注入。
package dockerx

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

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

// imageRefPattern 镜像标识白名单(镜像 ID / repo:tag / repo@sha256:...)与 shell 单引号转义配合防注入。
var imageRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/@-]{0,255}$`)

// shellPattern 容器内执行命令时使用的 shell 参数(如 /bin/sh -lc), 仅允许路径与短选项。
var shellPattern = regexp.MustCompile(`^[A-Za-z0-9_./-]+(?: +[A-Za-z0-9_./-]+)*$`)

// ValidateContainer 校验容器标识, 供动作与日志查询复用。
func ValidateContainer(id string) error {
	if !containerIDPattern.MatchString(id) {
		return errors.New("非法的容器标识: " + id)
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// List 列出全部容器(含已停止)。优先使用 `docker inspect` 一次拿到全部信息
// (重启策略/重启次数/退出码/创建时间/卷/网络/环境变量等), 不可用时返回 Available=false 与原因。
func (d *Docker) List(connID string) (*model.DockerListResult, error) {
	out, err := d.exec.ExecOutputChecked(connID, `docker ps -aq | xargs -r docker inspect 2>&1`)
	if err != nil {
		// 未安装/未启动/无权限: 归为「不可用」而不是异常, 前端显示兜底提示。
		if msg, ok := unavailableReason(err.Error()); ok {
			return &model.DockerListResult{Available: false, Message: msg, Containers: []model.DockerContainer{}}, nil
		}
		if msg, ok := unavailableReason(out); ok {
			return &model.DockerListResult{Available: false, Message: msg, Containers: []model.DockerContainer{}}, nil
		}
		return nil, err
	}
	if msg, ok := unavailableReason(out); ok {
		return &model.DockerListResult{Available: false, Message: msg, Containers: []model.DockerContainer{}}, nil
	}
	list := ParseInspect(out)
	if list == nil {
		list = []model.DockerContainer{}
	}
	return &model.DockerListResult{Available: true, Containers: list}, nil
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

// ParseList 解析旧格式 `docker ps -a --format` 的制表符分隔输出(保留兼容)。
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

// inspectContainer docker inspect 输出中本项目关注的字段。
type inspectContainer struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	Created      string `json:"Created"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		ExitCode   int    `json:"ExitCode"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		Image      string            `json:"Image"`
		Cmd        []string          `json:"Cmd"`
		Entrypoint []string          `json:"Entrypoint"`
		Env        []string          `json:"Env"`
		Labels     map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		RestartPolicy struct {
			Name              string `json:"Name"`
			MaximumRetryCount int    `json:"MaximumRetryCount"`
		} `json:"RestartPolicy"`
	} `json:"HostConfig"`
	Mounts []struct {
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		Mode        string `json:"Mode"`
		RW          bool   `json:"RW"`
		Name        string `json:"Name"`
	} `json:"Mounts"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string `json:"IPAddress"`
		} `json:"Networks"`
		Ports map[string][]struct {
			HostIp   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"Ports"`
	} `json:"NetworkSettings"`
}

// ParseInspect 解析 `docker inspect` 的 JSON 数组输出为容器列表(按名称升序)。
func ParseInspect(out string) []model.DockerContainer {
	start := strings.Index(out, "[")
	if start < 0 {
		return []model.DockerContainer{}
	}
	var arr []inspectContainer
	if err := json.Unmarshal([]byte(out[start:]), &arr); err != nil {
		return []model.DockerContainer{}
	}
	now := time.Now()
	list := make([]model.DockerContainer, 0, len(arr))
	for _, c := range arr {
		name := strings.TrimPrefix(c.Name, "/")
		id := c.ID
		if len(id) > 12 {
			id = id[:12]
		}
		policy := c.HostConfig.RestartPolicy.Name
		if policy == "" {
			policy = "no"
		}
		if policy == "on-failure" && c.HostConfig.RestartPolicy.MaximumRetryCount > 0 {
			policy = "on-failure:" + strconv.Itoa(c.HostConfig.RestartPolicy.MaximumRetryCount)
		}
		cmdParts := append([]string{}, c.Config.Entrypoint...)
		cmdParts = append(cmdParts, c.Config.Cmd...)
		health := ""
		if c.State.Health != nil {
			health = c.State.Health.Status
		}
		env := c.Config.Env
		if env == nil {
			env = []string{}
		}
		mounts := make([]string, 0, len(c.Mounts))
		for _, m := range c.Mounts {
			src := m.Source
			if src == "" && m.Name != "" {
				src = m.Name
			}
			mode := "rw"
			if !m.RW {
				mode = "ro"
			}
			mounts = append(mounts, src+":"+m.Destination+"("+mode+")")
		}
		networks := make([]string, 0, len(c.NetworkSettings.Networks))
		for n := range c.NetworkSettings.Networks {
			networks = append(networks, n)
		}
		sort.Strings(networks)
		list = append(list, model.DockerContainer{
			ID: id, Name: name, Image: c.Config.Image,
			State: c.State.Status, Status: describeStatus(c.State.Status, c.State.ExitCode, c.State.StartedAt, c.State.FinishedAt, now),
			RunningFor:    describeStatus(c.State.Status, c.State.ExitCode, c.State.StartedAt, c.State.FinishedAt, now),
			Ports:         formatPorts(c.NetworkSettings.Ports),
			RestartPolicy: policy, RestartCount: c.RestartCount, ExitCode: c.State.ExitCode,
			CreatedAt: c.Created, Health: health, Command: strings.Join(cmdParts, " "),
			Env: env, Mounts: mounts, Networks: networks,
		})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

// describeStatus 生成运行信息文案: 运行中显示已运行时长, 已退出显示退出码与停止时长。
func describeStatus(state string, exitCode int, startedAt, finishedAt string, now time.Time) string {
	st, err := time.Parse(time.RFC3339Nano, startedAt)
	switch state {
	case "running", "paused", "restarting":
		if err != nil {
			return state
		}
		return "已运行 " + shortDur(now.Sub(st))
	case "exited", "dead":
		base := fmt.Sprintf("已退出(code=%d)", exitCode)
		if ft, ferr := time.Parse(time.RFC3339Nano, finishedAt); ferr == nil && !ft.IsZero() {
			base += " " + shortDur(now.Sub(ft)) + "前"
		}
		return base
	case "created":
		return "已创建(未启动)"
	}
	return state
}

// shortDur 将时长格式化为紧凑中文文本(天/小时/分钟/秒)。
func shortDur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := int64(d.Seconds())
	days := secs / 86400
	hours := (secs % 86400) / 3600
	mins := (secs % 3600) / 60
	switch {
	case days > 0:
		return fmt.Sprintf("%d天%d小时", days, hours)
	case hours > 0:
		return fmt.Sprintf("%d小时%d分", hours, mins)
	case mins > 0:
		return fmt.Sprintf("%d分钟", mins)
	default:
		return fmt.Sprintf("%d秒", secs)
	}
}

// formatPorts 将 NetworkSettings.Ports 映射格式化为 "0.0.0.0:8080->80/tcp" 形式(按端口排序)。
func formatPorts(ports map[string][]struct {
	HostIp   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}) string {
	if len(ports) == 0 {
		return ""
	}
	keys := make([]string, 0, len(ports))
	for k := range ports {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := []string{}
	for _, k := range keys {
		bindings := ports[k]
		if len(bindings) == 0 {
			parts = append(parts, k)
			continue
		}
		for _, b := range bindings {
			ip := b.HostIp
			if ip == "" {
				ip = "0.0.0.0"
			}
			parts = append(parts, ip+":"+b.HostPort+"->"+k)
		}
	}
	return strings.Join(parts, ", ")
}

// Images 列出镜像(只读); `docker image ls --format '{{json .}}'` 单条命令拿到全部字段。
func (d *Docker) Images(connID string) (*model.DockerImagesResult, error) {
	out, err := d.exec.ExecOutputChecked(connID, `docker image ls --format '{{json .}}' 2>&1`)
	if err != nil {
		if msg, ok := unavailableReason(err.Error()); ok {
			return &model.DockerImagesResult{Available: false, Message: msg, Images: []model.DockerImage{}}, nil
		}
		if msg, ok := unavailableReason(out); ok {
			return &model.DockerImagesResult{Available: false, Message: msg, Images: []model.DockerImage{}}, nil
		}
		return nil, err
	}
	if msg, ok := unavailableReason(out); ok {
		return &model.DockerImagesResult{Available: false, Message: msg, Images: []model.DockerImage{}}, nil
	}
	imgs := ParseImages(out)
	return &model.DockerImagesResult{Available: true, Images: imgs}, nil
}

// ParseImages 解析 `docker image ls --format '{{json .}}'` 的逐行 JSON 输出。
func ParseImages(out string) []model.DockerImage {
	list := []model.DockerImage{}
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "{") {
			continue
		}
		var raw struct {
			ID         string `json:"ID"`
			Repository string `json:"Repository"`
			Tag        string `json:"Tag"`
			Size       string `json:"Size"`
			CreatedAt  string `json:"CreatedAt"`
			Containers string `json:"Containers"`
		}
		if err := json.Unmarshal([]byte(t), &raw); err != nil {
			continue
		}
		used := raw.Containers != "" && !strings.EqualFold(raw.Containers, "N/A")
		dangling := raw.Repository == "<none>" && raw.Tag == "<none>"
		list = append(list, model.DockerImage{
			ID: raw.ID, Repository: raw.Repository, Tag: raw.Tag, Size: raw.Size,
			CreatedAt: raw.CreatedAt, Dangling: dangling, Used: used,
			UsedBy: raw.Containers,
		})
	}
	return list
}

// ImageInspect 查看镜像关键信息(只读文本)。
func (d *Docker) ImageInspect(connID, ref string) (string, error) {
	if !imageRefPattern.MatchString(ref) {
		return "", errors.New("非法的镜像标识: " + ref)
	}
	format := `ID: {{.Id}}{{println}}Arch: {{.Architecture}}/{{.Os}}{{println}}Size: {{.Size}}{{println}}Created: {{.Created}}{{println}}Cmd: {{json .Config.Cmd}}{{println}}Entrypoint: {{json .Config.Entrypoint}}{{println}}Env: {{json .Config.Env}}{{println}}Labels: {{json .Config.Labels}}{{println}}`
	out, err := d.exec.ExecOutputChecked(connID, "docker image inspect "+shellQuote(ref)+" --format "+shellQuote(format)+" 2>&1")
	if err != nil {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New("镜像详情读取失败: " + msg)
	}
	return out, nil
}

// ImageInspectRaw 返回镜像原始 inspect JSON 文本(供前端格式化后只读高亮展示)。
func (d *Docker) ImageInspectRaw(connID, ref string) (string, error) {
	if !imageRefPattern.MatchString(ref) {
		return "", errors.New("非法的镜像标识: " + ref)
	}
	out, err := d.exec.ExecOutputChecked(connID, "docker image inspect "+shellQuote(ref)+" 2>&1")
	if err != nil {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New("镜像原始详情读取失败: " + msg)
	}
	return out, nil
}

// ContainerInspect 返回容器原始 inspect JSON 文本(供前端格式化后只读高亮展示)。
func (d *Docker) ContainerInspect(connID, id string) (string, error) {
	if err := ValidateContainer(id); err != nil {
		return "", err
	}
	out, err := d.exec.ExecOutputChecked(connID, "docker inspect "+shellQuote(id)+" 2>&1")
	if err != nil {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New("容器原始详情读取失败: " + msg)
	}
	return out, nil
}

// ValidateShell 校验交互式 exec 使用的 shell(常见登录 shell 白名单)。
func ValidateShell(shell string) error {
	switch strings.TrimSpace(shell) {
	case "/bin/sh", "/bin/bash", "/bin/ash", "/bin/zsh", "/bin/dash", "sh", "bash", "ash", "zsh":
		return nil
	}
	return errors.New("不支持的 shell: " + shell)
}

// RemoveImage 删除镜像(前端已二次确认); 使用中/不存在时返回 docker 原始报错。
func (d *Docker) RemoveImage(connID, ref string) (string, error) {
	if !imageRefPattern.MatchString(ref) {
		return "", errors.New("非法的镜像标识: " + ref)
	}
	out, err := d.exec.ExecOutputChecked(connID, "docker rmi "+shellQuote(ref)+" 2>&1")
	if err != nil {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New("删除镜像失败: " + msg)
	}
	return strings.TrimSpace(out), nil
}

// Action 执行容器动作: start/stop/restart/pause/unpause。
func (d *Docker) Action(connID, action, id string) (string, error) {
	switch action {
	case "start", "stop", "restart", "pause", "unpause":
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

// 容器内执行命令的输出上限(字节), 超出截断。
const maxExecOutput = 200 * 1024

// Exec 在容器内执行命令: `timeout <n>s docker exec <id> <shell> <cmd>`, 合并 stdout/stderr。
// 通过命令尾部追加退出码标记解析真实退出码; 退出码 124 视为超时。
func (d *Docker) Exec(connID, id, shell, cmd string, timeoutSec int) (*model.DockerExecResult, error) {
	if err := ValidateContainer(id); err != nil {
		return nil, err
	}
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return nil, errors.New("命令不能为空")
	}
	shell = strings.TrimSpace(shell)
	if shell == "" {
		shell = "/bin/sh -lc"
	}
	if !shellPattern.MatchString(shell) {
		return nil, errors.New("非法的 shell 参数: " + shell)
	}
	if timeoutSec <= 0 || timeoutSec > 60 {
		timeoutSec = 30
	}
	// 组装: timeout 30s docker exec <id> /bin/sh -lc '<cmd>' 2>&1; echo "__TL_EXIT__=$?"
	full := fmt.Sprintf("timeout %ds docker exec %s %s %s 2>&1; echo \"__TL_EXIT__=$?\"",
		timeoutSec, shellQuote(id), shell, shellQuote(cmd))
	out, err := d.exec.ExecOutputChecked(connID, full)
	if err != nil && out == "" {
		return nil, fmt.Errorf("容器命令执行失败: %s", err.Error())
	}
	exitCode := 0
	if idx := strings.LastIndex(out, "__TL_EXIT__="); idx >= 0 {
		codeStr := strings.TrimSpace(out[idx+len("__TL_EXIT__="):])
		if nl := strings.IndexByte(codeStr, '\n'); nl >= 0 {
			codeStr = codeStr[:nl]
		}
		if v, perr := strconv.Atoi(strings.TrimSpace(codeStr)); perr == nil {
			exitCode = v
		}
		out = out[:idx]
	}
	out = strings.TrimRight(out, "\r\n")
	if len(out) > maxExecOutput {
		out = out[:maxExecOutput] + "\n...(输出过长已截断)"
	}
	return &model.DockerExecResult{Output: out, ExitCode: exitCode, TimedOut: exitCode == 124}, nil
}
