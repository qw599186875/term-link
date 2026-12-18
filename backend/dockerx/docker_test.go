package dockerx

import (
	"errors"
	"strings"
	"testing"
)

// fakeExec 记录调用并按预设返回。
type fakeExec struct {
	out string
	err error
	got string
}

func (f *fakeExec) ExecOutputChecked(_ string, command string) (string, error) {
	f.got = command
	return f.out, f.err
}

func TestParseList(t *testing.T) {
	out := "abc123\tweb\tnginx:1.25\trunning\tUp 2 hours\t2 hours ago\t0.0.0.0:80->80/tcp\n" +
		"def456\tdb\tpostgres:16\texited\tExited (0) 3 hours ago\t3 hours ago\t\n"
	list := ParseList(out)
	if len(list) != 2 {
		t.Fatalf("count=%d want 2", len(list))
	}
	if list[0].ID != "abc123" || list[0].Name != "web" || list[0].Ports != "0.0.0.0:80->80/tcp" {
		t.Fatalf("bad container: %+v", list[0])
	}
	if list[1].State != "exited" {
		t.Fatalf("bad state: %+v", list[1])
	}
}

func TestParseListSkipsNoise(t *testing.T) {
	out := "WARNING: No swap limit support\n\nweb\tnginx\n"
	if list := ParseList(out); len(list) != 0 {
		t.Fatalf("噪声行应被跳过: %+v", list)
	}
}

func TestListUnavailable(t *testing.T) {
	cases := []struct {
		out  string
		want string
	}{
		{"sh: docker: command not found", "未安装"},
		{"permission denied while trying to connect to the Docker daemon socket", "无权限"},
		{"Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?", "守护进程"},
	}
	for _, c := range cases {
		d := New(&fakeExec{out: c.out, err: errors.New(c.out)})
		res, err := d.List("c1")
		if err != nil {
			t.Fatalf("不可用场景不应返回错误: %v", err)
		}
		if res.Available || !strings.Contains(res.Message, c.want) {
			t.Fatalf("out=%q res=%+v", c.out, res)
		}
	}
}

func TestActionValidation(t *testing.T) {
	d := New(&fakeExec{})
	if _, err := d.Action("c1", "rm", "web"); err == nil {
		t.Fatal("不支持的动作为应报错")
	}
	if _, err := d.Action("c1", "stop", "web; rm -rf /"); err == nil {
		t.Fatal("非法容器标识应报错")
	}
	if _, err := d.Logs("c1", "$(reboot)", 100); err == nil {
		t.Fatal("日志查询非法标识应报错")
	}
}

func TestActionSuccess(t *testing.T) {
	f := &fakeExec{out: "web\n"}
	d := New(f)
	out, err := d.Action("c1", "restart", "web")
	if err != nil || strings.TrimSpace(out) != "web" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if !strings.Contains(f.got, "docker restart web") {
		t.Fatalf("命令错误: %q", f.got)
	}
}

func TestLogsTailClamp(t *testing.T) {
	f := &fakeExec{out: "line1\n"}
	d := New(f)
	if _, err := d.Logs("c1", "web", 999999); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.got, "--tail 200") {
		t.Fatalf("tail 应被夹到 200, got %q", f.got)
	}
}

// docker inspect 批量输出解析: 重启策略/重启次数/退出码/挂载/网络/环境变量。
func TestParseInspect(t *testing.T) {
	out := `WARNING: something noise
[
 {"Id":"111111111111222222222222","Name":"/web","Created":"2026-12-17T01:00:00Z","RestartCount":3,
  "State":{"Status":"running","Running":true,"ExitCode":0,"StartedAt":"2026-12-18T00:00:00Z","FinishedAt":"0001-01-01T00:00:00Z","Health":{"Status":"healthy"}},
  "Config":{"Image":"nginx:1.25","Cmd":["nginx","-g","daemon off;"],"Entrypoint":["/docker-entrypoint.sh"],"Env":["PATH=/usr/bin","DB_PASSWORD=secret"]},
  "HostConfig":{"RestartPolicy":{"Name":"on-failure","MaximumRetryCount":5}},
  "Mounts":[{"Source":"/data","Destination":"/var/data","RW":true},{"Name":"vol1","Destination":"/cache","RW":false}],
  "NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.17.0.2"},"app":{"IPAddress":"172.18.0.2"}},"Ports":{"80/tcp":[{"HostIp":"0.0.0.0","HostPort":"8080"}],"443/tcp":null}}},
 {"Id":"333333333333444444444444","Name":"/db","Created":"2026-12-16T01:00:00Z","RestartCount":0,
  "State":{"Status":"exited","ExitCode":137,"StartedAt":"2026-12-17T00:00:00Z","FinishedAt":"2026-12-17T01:00:00Z"},
  "Config":{"Image":"postgres:16","Cmd":["postgres"]},
  "HostConfig":{"RestartPolicy":{"Name":"always"}},
  "NetworkSettings":{"Networks":{"bridge":{}},"Ports":{}}}
]`
	list := ParseInspect(out)
	if len(list) != 2 {
		t.Fatalf("count=%d want 2: %+v", len(list), list)
	}
	// 按名称排序: db 在 web 之前
	db, web := list[0], list[1]
	if db.Name != "db" || db.RestartPolicy != "always" || db.ExitCode != 137 || db.State != "exited" {
		t.Fatalf("db 解析错误: %+v", db)
	}
	if !strings.Contains(db.Status, "137") {
		t.Fatalf("退出状态文案应含退出码: %q", db.Status)
	}
	if web.Name != "web" || web.ID != "111111111111" || web.RestartPolicy != "on-failure:5" || web.RestartCount != 3 {
		t.Fatalf("web 解析错误: %+v", web)
	}
	if web.Health != "healthy" || web.Image != "nginx:1.25" {
		t.Fatalf("web 字段错误: %+v", web)
	}
	if !strings.Contains(web.Command, "/docker-entrypoint.sh nginx") {
		t.Fatalf("命令拼接错误: %q", web.Command)
	}
	if len(web.Mounts) != 2 || !strings.Contains(web.Mounts[1], "(ro)") {
		t.Fatalf("挂载解析错误: %+v", web.Mounts)
	}
	if strings.Join(web.Networks, ",") != "app,bridge" {
		t.Fatalf("网络排序错误: %+v", web.Networks)
	}
	if !strings.Contains(web.Ports, "0.0.0.0:8080->80/tcp") || !strings.Contains(web.Ports, "443/tcp") {
		t.Fatalf("端口格式化错误: %q", web.Ports)
	}
}

// 镜像列表解析: 悬空镜像/是否被使用。
func TestParseImages(t *testing.T) {
	out := "{\"ID\":\"sha256:aaa\",\"Repository\":\"nginx\",\"Tag\":\"1.25\",\"Size\":\"187MB\",\"CreatedAt\":\"2026-12-01\",\"Containers\":\"web\"}\n" +
		"{\"ID\":\"sha256:bbb\",\"Repository\":\"<none>\",\"Tag\":\"<none>\",\"Size\":\"10MB\",\"CreatedAt\":\"2026-12-02\",\"Containers\":\"N/A\"}\n" +
		"noise line\n"
	list := ParseImages(out)
	if len(list) != 2 {
		t.Fatalf("count=%d want 2", len(list))
	}
	if list[0].Repository != "nginx" || !list[0].Used || list[0].UsedBy != "web" || list[0].Dangling {
		t.Fatalf("镜像1解析错误: %+v", list[0])
	}
	if !list[1].Dangling || list[1].Used || list[1].Repository != "<none>" {
		t.Fatalf("镜像2解析错误: %+v", list[1])
	}
}

// Exec 命令拼接与退出码/超时解析。
func TestExecCommandAndExitCode(t *testing.T) {
	f := &fakeExec{out: "hello\n__TL_EXIT__=0\n"}
	d := New(f)
	res, err := d.Exec("c1", "web", "", "echo hi", 30)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.got, "timeout 30s docker exec 'web' /bin/sh -lc 'echo hi'") {
		t.Fatalf("命令拼接错误: %q", f.got)
	}
	if res.Output != "hello" || res.ExitCode != 0 || res.TimedOut {
		t.Fatalf("结果解析错误: %+v", res)
	}
	// 超时(124)
	f2 := &fakeExec{out: "__TL_EXIT__=124\n"}
	res2, err := New(f2).Exec("c1", "web", "/bin/bash -c", "sleep 100", 30)
	if err != nil || !res2.TimedOut || res2.ExitCode != 124 {
		t.Fatalf("超时解析错误: %+v err=%v", res2, err)
	}
	// 非零退出码与空命令/非法 shell 校验
	if _, err := d.Exec("c1", "web", "", "   ", 30); err == nil {
		t.Fatal("空命令应报错")
	}
	if _, err := d.Exec("c1", "web", "/bin/sh; rm -rf /", "ls", 30); err == nil {
		t.Fatal("非法 shell 参数应报错")
	}
}

// 镜像操作标识校验: 防止注入。
func TestImageRefValidation(t *testing.T) {
	d := New(&fakeExec{out: "ok"})
	if _, err := d.RemoveImage("c1", "nginx;reboot"); err == nil {
		t.Fatal("非法镜像标识应报错")
	}
	if _, err := d.ImageInspect("c1", "$(reboot)"); err == nil {
		t.Fatal("非法镜像标识应报错")
	}
	if _, err := d.RemoveImage("c1", "nginx:1.25"); err != nil {
		t.Fatalf("合法镜像标识不应报错: %v", err)
	}
}
