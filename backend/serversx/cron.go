package serversx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// cronTask Cron 任务定义(对应 ServerConfig.CronTasks JSON 数组项)。
type cronTask struct {
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
}

// cronEntry 已校验的调度任务。
type cronEntry struct {
	task cronTask
	expr *cronExpr
}

// cronExecTimeout 单条命令最长执行时间。
const cronExecTimeout = 5 * time.Minute

// parseCronEntries 解析并校验 CronTasks JSON。
func parseCronEntries(raw string) ([]cronEntry, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil, errors.New("未配置 Cron 任务(JSON 数组为空)")
	}
	var tasks []cronTask
	if err := json.Unmarshal([]byte(raw), &tasks); err != nil {
		return nil, fmt.Errorf("Cron 任务 JSON 解析失败: %v", err)
	}
	if len(tasks) == 0 {
		return nil, errors.New("未配置 Cron 任务(JSON 数组为空)")
	}
	out := make([]cronEntry, 0, len(tasks))
	for i, t := range tasks {
		t.Name = strings.TrimSpace(t.Name)
		if t.Name == "" {
			t.Name = fmt.Sprintf("任务%d", i+1)
		}
		t.Command = strings.TrimSpace(t.Command)
		if t.Command == "" {
			return nil, fmt.Errorf("第 %d 条任务「%s」缺少 command", i+1, t.Name)
		}
		expr, err := parseCronExpr(t.Schedule)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条任务「%s」调度无效: %v", i+1, t.Name, err)
		}
		out = append(out, cronEntry{task: t, expr: expr})
	}
	return out, nil
}

// startCron 启动 Cron 调度(按任务各自周期执行命令并记录输出日志)。
func (m *Manager) startCron(ctx context.Context, r *runner) error {
	entries, err := parseCronEntries(r.cfg.CronTasks)
	if err != nil {
		return err
	}
	go func() {
		defer close(r.done)
		m.addLog(r, "info", fmt.Sprintf("Cron 调度启动: %d 个任务", len(entries)))
		for _, e := range entries {
			m.addLog(r, "info", fmt.Sprintf("  - %s [%s] -> %s", e.task.Name, e.task.Schedule, e.task.Command))
		}
		// 每个任务独立协程, 计算下次触发时间
		done := make(chan struct{}, len(entries))
		for _, e := range entries {
			go func(e cronEntry) {
				defer func() { done <- struct{}{} }()
				m.runCronTask(ctx, r, e)
			}(e)
		}
		for range entries {
			<-done
		}
	}()
	return nil
}

// runCronTask 单个任务的调度循环。
func (m *Manager) runCronTask(ctx context.Context, r *runner, e cronEntry) {
	for {
		next := e.expr.next(time.Now())
		if next.IsZero() {
			m.addLog(r, "error", fmt.Sprintf("Cron 任务「%s」无法计算下次执行时间: %s", e.task.Name, e.task.Schedule))
			return
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			m.execCronTask(ctx, r, e.task)
		}
	}
}

// shellCommand 按平台构造执行 shell 命令的 *exec.Cmd。
func shellCommand(ctx context.Context, command string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.CommandContext(ctx, "cmd", "/C", command)
	}
	return exec.CommandContext(ctx, "sh", "-c", command)
}

// truncateCronOutput 将多行输出压成单行并截断, 便于日志展示。
func truncateCronOutput(s string, maxRunes int) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\n", " | ")
	s = strings.TrimSpace(s)
	rs := []rune(s)
	if len(rs) > maxRunes {
		return string(rs[:maxRunes]) + "…"
	}
	return s
}

// execCronTask 执行一次任务命令, 记录成功/失败与输出摘要。
func (m *Manager) execCronTask(ctx context.Context, r *runner, t cronTask) {
	m.addLog(r, "info", fmt.Sprintf("Cron 任务「%s」开始执行: %s", t.Name, t.Command))
	cctx, cancel := context.WithTimeout(ctx, cronExecTimeout)
	defer cancel()
	out, err := shellCommand(cctx, t.Command).CombinedOutput()
	text := truncateCronOutput(string(out), 2000)
	if err != nil {
		if text == "" {
			text = "(无输出)"
		}
		m.addLog(r, "error", fmt.Sprintf("Cron 任务「%s」执行失败: %v; 输出: %s", t.Name, err, text))
		return
	}
	if text == "" {
		text = "(无输出)"
	}
	m.addLog(r, "info", fmt.Sprintf("Cron 任务「%s」执行完成: %s", t.Name, text))
}
