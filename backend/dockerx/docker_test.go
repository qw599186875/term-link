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
