package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MaxDownloadBytes 更新包大小上限(500MB), 防止异常响应写满磁盘。
const MaxDownloadBytes int64 = 500 << 20

// safeNameRe 只允许常规文件名字符, 避免路径分隔符或 Windows 非法字符。
var safeNameRe = regexp.MustCompile(`^[0-9A-Za-z._-]+$`)

// DownloadOptions 下载更新包参数。
type DownloadOptions struct {
	// URL 安装包下载地址, 仅允许 https。
	URL string
	// Dir 保存目录(不存在自动创建)。
	Dir string
	// FileName 保存文件名; 为空时从 URL 路径推导。
	FileName string
	// Progress 进度回调(可为 nil): 下载字节数与 Content-Length(未知时为 -1)。
	Progress func(downloaded, total int64)
	// Client 可选 HTTP 客户端(下载不设短超时); 为空时使用默认客户端。
	Client *http.Client
}

// allowedDownloadHost 限制更新包下载域名, 避免被引导下载任意地址;
// 作为变量便于单元测试放行本地测试服务器。
var allowedDownloadHost = func(hostport string) bool {
	host := strings.ToLower(hostport)
	if h, _, err := splitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(host, ".")
	for _, domain := range []string{"gitee.com", "github.com", "githubusercontent.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

// splitHostPort 拆出主机名(没有端口时原样返回)。
func splitHostPort(hostport string) (string, string, error) {
	if !strings.Contains(hostport, ":") {
		return hostport, "", nil
	}
	u, err := url.Parse("https://" + hostport)
	if err != nil {
		return "", "", err
	}
	return u.Hostname(), u.Port(), nil
}

// Download 下载更新包到 Dir 目录: 先写入 .part 临时文件, 完成后原子重命名,
// 失败时清理临时文件。下载过程定期回调进度。
func Download(ctx context.Context, opts DownloadOptions) (string, error) {
	rawURL := strings.TrimSpace(opts.URL)
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("更新包地址无效（仅支持 https）")
	}
	if !allowedDownloadHost(u.Host) {
		return "", fmt.Errorf("不允许的更新包下载域名: %s", u.Host)
	}
	name := strings.TrimSpace(opts.FileName)
	if name == "" {
		name = filepath.Base(u.Path)
	}
	if name == "" || name == "." || name == ".." || !safeNameRe.MatchString(name) {
		return "", fmt.Errorf("更新包文件名无效: %q", name)
	}
	if opts.Dir == "" {
		return "", errors.New("更新包保存目录不能为空")
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return "", fmt.Errorf("创建更新目录失败: %w", err)
	}
	finalPath := filepath.Join(opts.Dir, name)
	partPath := finalPath + ".part"

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "TermLink/"+Version)
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		slog.Warn("update: 下载更新包失败", "file", name, "err", err)
		return "", fmt.Errorf("下载更新包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		slog.Warn("update: 下载更新包返回异常状态", "file", name, "status", resp.StatusCode)
		return "", fmt.Errorf("下载更新包失败: HTTP %d", resp.StatusCode)
	}
	total := resp.ContentLength
	if total > MaxDownloadBytes {
		return "", fmt.Errorf("更新包过大(%d 字节)", total)
	}

	f, err := os.Create(partPath)
	if err != nil {
		return "", fmt.Errorf("创建临时文件失败: %w", err)
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(partPath)
	}
	pw := &progressWriter{onProgress: opts.Progress, total: total, lastEmit: time.Now()}
	written, err := io.Copy(f, io.TeeReader(io.LimitReader(resp.Body, MaxDownloadBytes+1), pw))
	if err != nil {
		cleanup()
		slog.Warn("update: 写入更新包失败", "file", name, "written", written, "err", err)
		return "", fmt.Errorf("下载中断: %w", err)
	}
	if written > MaxDownloadBytes {
		cleanup()
		return "", errors.New("更新包超过大小上限")
	}
	if total >= 0 && written != total {
		cleanup()
		return "", fmt.Errorf("更新包不完整: 预期 %d 字节, 实际 %d 字节", total, written)
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return "", fmt.Errorf("写入磁盘失败: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("关闭文件失败: %w", err)
	}
	// Windows 上 os.Rename 覆盖已存在文件会失败, 先移除旧文件。
	_ = os.Remove(finalPath)
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("保存更新包失败: %w", err)
	}
	if opts.Progress != nil {
		opts.Progress(written, total)
	}
	slog.Info("update: 更新包下载完成", "file", name, "bytes", written, "elapsedMs", time.Since(start).Milliseconds())
	return finalPath, nil
}

// progressWriter 统计已写字节数并节流回调进度, 避免频繁广播事件拖慢下载。
type progressWriter struct {
	onProgress func(downloaded, total int64)
	total      int64
	downloaded int64
	lastEmit   time.Time
}

// Write 实现 io.Writer。
func (p *progressWriter) Write(b []byte) (int, error) {
	n := len(b)
	p.downloaded += int64(n)
	if p.onProgress != nil && time.Since(p.lastEmit) >= 150*time.Millisecond {
		p.lastEmit = time.Now()
		p.onProgress(p.downloaded, p.total)
	}
	return n, nil
}
