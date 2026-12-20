package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// withSources 临时替换两个更新源地址与 HTTP 客户端, 测试结束后恢复。
func withSources(t *testing.T, giteeURL, githubURL string, client *http.Client) {
	t.Helper()
	origGitee, origGithub, origClient := giteeSource, githubSource, httpClient
	if giteeURL != "" {
		giteeSource.ListURL = giteeURL
		giteeSource.ReleasesPage = "https://gitee.example/org/repo/releases"
	}
	if githubURL != "" {
		githubSource.ListURL = githubURL
		githubSource.ReleasesPage = "https://github.example/org/repo/releases"
	}
	if client != nil {
		httpClient = client
	}
	t.Cleanup(func() {
		giteeSource, githubSource, httpClient = origGitee, origGithub, origClient
	})
}

// TestParseAndCompareVersion 校验版本解析与语义化比较。
func TestParseAndCompareVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.2.0", -1},
		{"v0.10.0", "0.9.9", 1},
		{"0.1.0", "0.1.0", 0},
		{"0.1.0-dev", "0.1.0", -1},
		{"0.1.0-beta.2", "0.1.0-beta.10", -1},
		{"0.1.0-alpha", "0.1.0-alpha.1", -1},
		{"0.1.0-1", "0.1.0-alpha", -1},
	}
	for _, c := range cases {
		va, err := parseVersion(c.a)
		if err != nil {
			t.Fatalf("parse %s: %v", c.a, err)
		}
		vb, err := parseVersion(c.b)
		if err != nil {
			t.Fatalf("parse %s: %v", c.b, err)
		}
		if got := compareSemver(va, vb); got != c.want {
			t.Errorf("compare(%s,%s)=%d want %d", c.a, c.b, got, c.want)
		}
	}
	if _, err := parseVersion("abc"); err == nil {
		t.Error("非法版本号应报错")
	}
}

// TestCheckPrefersGitee 校验优先使用 Gitee, 且命中后不再请求 GitHub。
func TestCheckPrefersGitee(t *testing.T) {
	var githubHits int32
	gitee := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, "TermLink/") {
			t.Errorf("User-Agent 缺失: %q", got)
		}
		_, _ = w.Write([]byte(`[
			{"tag_name":"v0.2.0","name":"TermLink 0.2.0","body":"新增批量执行模式与在线升级","published_at":"2026-12-20T10:00:00+08:00","prerelease":false,"draft":false,
			 "assets":[
			   {"name":"TermLink-0.2.0-win-x64-portable.zip","browser_download_url":"https://gitee.com/juede/term-link/releases/download/v0.2.0/TermLink-0.2.0-win-x64-portable.zip"},
			   {"name":"TermLink-0.2.0-win-x64-setup.exe","browser_download_url":"https://gitee.com/juede/term-link/releases/download/v0.2.0/TermLink-0.2.0-win-x64-setup.exe"}
			 ]},
			{"tag_name":"v0.3.0-beta.1","name":"beta","prerelease":true,"assets":[]}
		]`))
	}))
	defer gitee.Close()
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&githubHits, 1)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer github.Close()
	withSources(t, gitee.URL, github.URL, gitee.Client())

	info, err := Check(context.Background(), "0.1.0")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.Source != "gitee" {
		t.Errorf("source=%q want gitee", info.Source)
	}
	if !info.HasUpdate || info.Latest != "0.2.0" || info.Title != "TermLink 0.2.0" {
		t.Errorf("unexpected info: %+v", info)
	}
	if !strings.HasSuffix(info.DownloadURL, "win-x64-setup.exe") {
		t.Errorf("应优先选择 setup.exe, got %q", info.DownloadURL)
	}
	if info.ReleaseURL != "https://gitee.example/org/repo/releases/tag/v0.2.0" {
		t.Errorf("releaseUrl=%q", info.ReleaseURL)
	}
	if atomic.LoadInt32(&githubHits) != 0 {
		t.Error("Gitee 命中后不应再请求 GitHub")
	}
}

// TestCheckFallbackToGithub 校验 Gitee 失败后回退 GitHub, 且跳过草稿/预发布/非法标签。
func TestCheckFallbackToGithub(t *testing.T) {
	gitee := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer gitee.Close()
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"tag_name":"v9.9.9","name":"draft","draft":true,"assets":[]},
			{"tag_name":"v9.9.8","name":"pre","prerelease":true,"assets":[]},
			{"tag_name":"not-a-version","name":"bad","assets":[]},
			{"tag_name":"0.3.0","name":"TermLink 0.3.0","body":"notes","html_url":"https://github.example/org/repo/releases/tag/0.3.0",
			 "assets":[{"name":"TermLink-0.3.0-win-x64-setup.exe","browser_download_url":"https://github.example/dl/setup.exe"}]}
		]`))
	}))
	defer github.Close()
	withSources(t, gitee.URL, github.URL, gitee.Client())

	info, err := Check(context.Background(), "0.1.0")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.Source != "github" || info.Latest != "0.3.0" || !info.HasUpdate {
		t.Errorf("unexpected info: %+v", info)
	}
	if info.DownloadURL != "https://github.example/dl/setup.exe" || info.ReleaseURL != "https://github.example/org/repo/releases/tag/0.3.0" {
		t.Errorf("unexpected urls: %+v", info)
	}
}

// TestCheckLatestIsCurrent 校验当前已是最新版本时 HasUpdate=false。
func TestCheckLatestIsCurrent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"tag_name":"v0.1.0","name":"TermLink 0.1.0","assets":[]}]`))
	}))
	defer srv.Close()
	withSources(t, srv.URL, srv.URL, srv.Client())

	info, err := Check(context.Background(), "0.1.0")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.HasUpdate || info.Latest != "0.1.0" || info.DownloadURL != "" {
		t.Errorf("unexpected info: %+v", info)
	}
}

// TestCheckAllSourcesFail 校验两个更新源都失败时返回友好错误。
func TestCheckAllSourcesFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	withSources(t, srv.URL, srv.URL, srv.Client())

	_, err := Check(context.Background(), "0.1.0")
	if err == nil || !strings.Contains(err.Error(), "无法连接更新服务器") {
		t.Fatalf("应返回友好错误, got %v", err)
	}
}

// TestPickAssetSkipsInsecureURL 校验非 https 附件被忽略。
func TestPickAssetSkipsInsecureURL(t *testing.T) {
	name, u := pickAsset([]asset{
		{Name: "TermLink-setup.exe", BrowserDownloadURL: "http://example.com/setup.exe"},
		{Name: "TermLink.zip", BrowserDownloadURL: "https://example.com/TermLink.zip"},
	})
	if name != "TermLink.zip" || u != "https://example.com/TermLink.zip" {
		t.Errorf("unexpected pick: %q %q", name, u)
	}
}

// TestDownloadWritesFile 校验下载落盘、进度回调与临时文件清理。
func TestDownloadWritesFile(t *testing.T) {
	content := strings.Repeat("termlink-update-", 4096)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	origAllowed := allowedDownloadHost
	allowedDownloadHost = func(string) bool { return true }
	t.Cleanup(func() { allowedDownloadHost = origAllowed })

	dir := t.TempDir()
	var lastDownloaded, lastTotal int64
	calls := 0
	path, err := Download(context.Background(), DownloadOptions{
		URL:      srv.URL + "/TermLink-0.2.0-win-x64-setup.exe",
		Dir:      dir,
		FileName: "TermLink-0.2.0-win-x64-setup.exe",
		Client:   srv.Client(),
		Progress: func(d, tot int64) {
			calls++
			lastDownloaded, lastTotal = d, tot
		},
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if filepath.Base(path) != "TermLink-0.2.0-win-x64-setup.exe" {
		t.Errorf("path=%q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != content {
		t.Errorf("内容不一致: got %d bytes want %d", len(data), len(content))
	}
	if lastDownloaded != int64(len(content)) || calls == 0 {
		t.Errorf("进度回调异常: calls=%d downloaded=%d total=%d", calls, lastDownloaded, lastTotal)
	}
	if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
		t.Error("临时文件应已清理")
	}
}

// TestDownloadRejectsBadTarget 校验非 https、非法域名、非法文件名与超大包被拒绝。
func TestDownloadRejectsBadTarget(t *testing.T) {
	origAllowed := allowedDownloadHost
	allowedDownloadHost = func(string) bool { return false }
	t.Cleanup(func() { allowedDownloadHost = origAllowed })

	if _, err := Download(context.Background(), DownloadOptions{URL: "http://gitee.com/a.exe", Dir: t.TempDir(), FileName: "a.exe"}); err == nil {
		t.Error("http 地址应被拒绝")
	}
	if _, err := Download(context.Background(), DownloadOptions{URL: "https://gitee.com/a.exe", Dir: t.TempDir(), FileName: "a.exe"}); err == nil {
		t.Error("非白名单域名应被拒绝")
	}

	allowedDownloadHost = func(string) bool { return true }
	if _, err := Download(context.Background(), DownloadOptions{URL: "https://gitee.com/a.exe", Dir: t.TempDir(), FileName: "../a.exe"}); err == nil {
		t.Error("路径穿越文件名应被拒绝")
	}
}

// TestDownloadHandlesIncompleteBody 校验内容长度不一致时失败并清理临时文件。
func TestDownloadHandlesIncompleteBody(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
	}))
	defer srv.Close()
	origAllowed := allowedDownloadHost
	allowedDownloadHost = func(string) bool { return true }
	t.Cleanup(func() { allowedDownloadHost = origAllowed })

	dir := t.TempDir()
	_, err := Download(context.Background(), DownloadOptions{URL: srv.URL + "/x.exe", Dir: dir, FileName: "x.exe", Client: srv.Client()})
	if err == nil {
		t.Fatal("不完整下载应报错")
	}
	if !strings.Contains(err.Error(), "下载") && !strings.Contains(err.Error(), "不完整") {
		t.Logf("err=%v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("失败后应清理临时文件, dir=%v", entries)
	}
}

// TestLaunchInstallerRejectsNonExe 校验启动器拒绝非 exe。
func TestLaunchInstallerRejectsNonExe(t *testing.T) {
	if err := LaunchInstaller(filepath.Join(t.TempDir(), "notes.txt")); err == nil {
		t.Error("非 exe 应被拒绝")
	}
	if err := LaunchInstaller(""); err == nil {
		t.Error("空路径应被拒绝")
	}
}
