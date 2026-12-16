//go:build windows

package localterm

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"termlink/backend/events"
)

func TestBuildCommandLine(t *testing.T) {
	cases := []struct {
		name string
		opt  SpawnOption
		want string
	}{
		{"default cmd", SpawnOption{}, "cmd.exe"},
		{"cmd", SpawnOption{Shell: "cmd"}, "cmd.exe"},
		{"powershell", SpawnOption{Shell: "powershell"}, "powershell.exe"},
		{"wsl", SpawnOption{Shell: "wsl"}, "wsl.exe"},
		{"wsl distro", SpawnOption{Shell: "wsl", Distro: "Ubuntu 22.04"}, `wsl.exe -d "Ubuntu 22.04"`},
		{"cygwin bash", SpawnOption{Shell: `C:\cygwin64\bin\bash.exe`}, `C:\cygwin64\bin\bash.exe --login -i`},
		{"bash with space", SpawnOption{Shell: `C:\Program Files\Git\bin\bash.exe`}, `"C:\Program Files\Git\bin\bash.exe" --login -i`},
		{"custom path", SpawnOption{Shell: `C:\Tools\shell.exe`}, `C:\Tools\shell.exe`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildCommandLine(tc.opt)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestQuoteArg(t *testing.T) {
	if got := quoteArg("Ubuntu"); got != "Ubuntu" {
		t.Fatalf("got %q", got)
	}
	if got := quoteArg(`C:\Program Files\Git\bin\bash.exe`); got != `"C:\Program Files\Git\bin\bash.exe"` {
		t.Fatalf("got %q", got)
	}
	if got := quoteArg(""); got != `""` {
		t.Fatalf("got %q", got)
	}
}

func TestGitRootFromExe(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "cmd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cmd", "git.exe"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := gitRootFromExe(filepath.Join(root, "cmd", "git.exe"))
	if got != filepath.Clean(root) {
		t.Fatalf("got %q, want %q", got, root)
	}
	empty := t.TempDir()
	if r := gitRootFromDir(filepath.Join(empty, "deep", "dir")); r != "" {
		t.Fatalf("unexpected root: %q", r)
	}
}

func TestBashFromRoot(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	bash := filepath.Join(bin, "bash.exe")
	if err := os.WriteFile(bash, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !isRegularFile(bash) {
		t.Fatal("expected bash file to be regular file")
	}
	cands := bashFromRoot(root)
	if len(cands) == 0 || cands[0] != bash {
		t.Fatalf("unexpected candidates: %v", cands)
	}
}

func TestDetectGitBashNotFoundError(t *testing.T) {
	if info := DetectGitBash(); info.Found {
		if filepath.Base(info.Path) != "bash.exe" {
			t.Fatalf("unexpected git bash path: %s", info.Path)
		}
	}
}

// TestSpawnCmdEmitsStatus 验证本地终端启动后能推送 started 状态并正常关闭。
func TestSpawnCmdEmitsStatus(t *testing.T) {
	statusCh := make(chan events.LocalTermStatusPayload, 8)
	emit := events.Func(func(name string, data any) {
		if name != events.LocalTermStatus {
			return
		}
		if p, ok := data.(events.LocalTermStatusPayload); ok {
			select {
			case statusCh <- p:
			default:
			}
		}
	})
	m := NewManager(emit)
	if err := m.Spawn("t1", SpawnOption{Shell: "cmd", Cols: 80, Rows: 24}); err != nil {
		t.Skipf("ConPTY 不可用: %v", err)
	}
	defer m.Close("t1")

	waitStatus := func(want string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case p := <-statusCh:
				if p.Status == want {
					return
				}
			case <-deadline:
				t.Fatalf("等待状态 %q 超时", want)
			}
		}
	}
	waitStatus("started")
	m.Close("t1")
	waitStatus("exited")
}
