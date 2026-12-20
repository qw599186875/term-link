// Package update 提供在线更新能力: 基于 Gitee / GitHub Release 检查新版本并下载安装包。
// 面向国内用户优先访问 Gitee, 失败后再回退 GitHub; 只读取公开 Release 元数据,
// 不上传任何用户信息。关键结果与失败原因统一记录到应用日志(slog)。
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Version 当前应用版本号(语义化版本, 不带 v 前缀)。
// 发布构建可通过 -ldflags "-X termlink/backend/update.Version=x.y.z" 覆盖。
var Version = "0.1.0"

// 发布仓库常量: 前端展示与文档引用保持一致。
const (
	GiteeRepo      = "juede/term-link"
	GithubRepo     = "qw599186875/term-link"
	GiteeReleases  = "https://gitee.com/" + GiteeRepo + "/releases"
	GithubReleases = "https://github.com/" + GithubRepo + "/releases"
)

// source 描述一个更新源: 列表接口与发布页地址。
type source struct {
	Name         string
	ListURL      string
	ReleasesPage string
}

// 两个更新源按顺序尝试: Gitee(国内优先) -> GitHub(备源)。
// 用变量便于单元测试替换为本地 httptest 服务。
var (
	giteeSource = source{
		Name:         "gitee",
		ListURL:      "https://gitee.com/api/v5/repos/" + GiteeRepo + "/releases?per_page=20&page=1",
		ReleasesPage: GiteeReleases,
	}
	githubSource = source{
		Name:         "github",
		ListURL:      "https://api.github.com/repos/" + GithubRepo + "/releases?per_page=20",
		ReleasesPage: GithubReleases,
	}
	// httpClient 检查 Release 列表使用, 单次请求超时 10 秒。
	httpClient = &http.Client{Timeout: 10 * time.Second}
)

// Info 检查更新结果(前端弹窗直接使用)。
type Info struct {
	Current     string `json:"current"`
	Latest      string `json:"latest"`
	HasUpdate   bool   `json:"hasUpdate"`
	Title       string `json:"title"`
	Notes       string `json:"notes"`
	PublishedAt string `json:"publishedAt"`
	Source      string `json:"source"`
	AssetName   string `json:"assetName"`
	DownloadURL string `json:"downloadUrl"`
	ReleaseURL  string `json:"releaseUrl"`
}

// release 兼容 Gitee 与 GitHub Release 列表字段(两者结构基本一致)。
type release struct {
	TagName     string  `json:"tag_name"`
	Name        string  `json:"name"`
	Body        string  `json:"body"`
	Draft       bool    `json:"draft"`
	Prerelease  bool    `json:"prerelease"`
	CreatedAt   string  `json:"created_at"`
	PublishedAt string  `json:"published_at"`
	HTMLURL     string  `json:"html_url"`
	Assets      []asset `json:"assets"`
}

// asset Release 附件。
type asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// semver 极简语义化版本, 支持 "0.1.0"、"v0.2.0"、"0.3.0-beta.1"。
type semver struct {
	major, minor, patch int
	pre                 []string
}

// versionRe 严格匹配 major.minor.patch[-prerelease][+build]。
var versionRe = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

// parseVersion 解析版本号; 允许前缀 v/V。
func parseVersion(raw string) (semver, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	m := versionRe.FindStringSubmatch(s)
	if m == nil {
		return semver{}, fmt.Errorf("无效版本号 %q", raw)
	}
	var v semver
	v.major, _ = strconv.Atoi(m[1])
	v.minor, _ = strconv.Atoi(m[2])
	v.patch, _ = strconv.Atoi(m[3])
	if m[4] != "" {
		v.pre = strings.Split(m[4], ".")
	}
	return v, nil
}

// String 输出去掉 v 前缀的规范版本号。
func (v semver) String() string {
	base := fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch)
	if len(v.pre) > 0 {
		return base + "-" + strings.Join(v.pre, ".")
	}
	return base
}

// compareSemver 比较两个版本: 返回 -1(a<b) / 0(相等) / 1(a>b)。
// 规则遵循 SemVer: 正式版大于同版本预发布版; 预发布标识按点分段比较, 数字段按数值比较且小于字母段。
func compareSemver(a, b semver) int {
	for _, pair := range [][2]int{{a.major, b.major}, {a.minor, b.minor}, {a.patch, b.patch}} {
		if pair[0] < pair[1] {
			return -1
		}
		if pair[0] > pair[1] {
			return 1
		}
	}
	if len(a.pre) == 0 && len(b.pre) == 0 {
		return 0
	}
	// 正式版 > 预发布版。
	if len(a.pre) == 0 {
		return 1
	}
	if len(b.pre) == 0 {
		return -1
	}
	n := len(a.pre)
	if len(b.pre) < n {
		n = len(b.pre)
	}
	for i := 0; i < n; i++ {
		x, y := a.pre[i], b.pre[i]
		if x == y {
			continue
		}
		xn, xErr := strconv.Atoi(x)
		yn, yErr := strconv.Atoi(y)
		switch {
		case xErr == nil && yErr == nil:
			if xn < yn {
				return -1
			}
			return 1
		case xErr == nil:
			// 数字标识优先级低于字母标识。
			return -1
		case yErr == nil:
			return 1
		default:
			if x < y {
				return -1
			}
			return 1
		}
	}
	if len(a.pre) < len(b.pre) {
		return -1
	}
	if len(a.pre) > len(b.pre) {
		return 1
	}
	return 0
}

// Check 检查是否有新版本: 按 Gitee -> GitHub 顺序请求 Release 列表,
// 命中第一个可用源即返回; 两个源都失败才返回错误。
func Check(ctx context.Context, current string) (*Info, error) {
	cur, err := parseVersion(current)
	if err != nil {
		return nil, fmt.Errorf("当前版本号格式无效: %w", err)
	}
	var errs []error
	for _, src := range []source{giteeSource, githubSource} {
		start := time.Now()
		info, err := checkSource(ctx, src, cur, current)
		if err != nil {
			slog.Warn("update: 更新源检查失败", "source", src.Name, "elapsedMs", time.Since(start).Milliseconds(), "err", err)
			errs = append(errs, fmt.Errorf("%s: %w", src.Name, err))
			continue
		}
		slog.Info("update: 检查完成", "source", src.Name, "current", info.Current,
			"latest", info.Latest, "hasUpdate", info.HasUpdate, "asset", info.AssetName,
			"elapsedMs", time.Since(start).Milliseconds())
		return info, nil
	}
	slog.Error("update: 全部更新源均失败", "err", errors.Join(errs...))
	return nil, errors.New("无法连接更新服务器，请检查网络后重试，或手动打开发布页")
}

// checkSource 从单个更新源拉取 Release 列表并挑选最新正式版本。
func checkSource(ctx context.Context, src source, cur semver, currentRaw string) (*Info, error) {
	list, err := fetchReleases(ctx, httpClient, src)
	if err != nil {
		return nil, err
	}
	var (
		best    release
		bestVer semver
		hasBest bool
	)
	for _, r := range list {
		// 草稿与预发布版本不提示用户升级。
		if r.Draft || r.Prerelease {
			continue
		}
		v, err := parseVersion(r.TagName)
		if err != nil {
			continue
		}
		if !hasBest || compareSemver(v, bestVer) > 0 {
			best, bestVer, hasBest = r, v, true
		}
	}
	if !hasBest {
		return nil, errors.New("未找到可用的正式版本")
	}
	title := strings.TrimSpace(best.Name)
	if title == "" {
		title = "TermLink " + bestVer.String()
	}
	published := best.PublishedAt
	if published == "" {
		published = best.CreatedAt
	}
	releaseURL := strings.TrimSpace(best.HTMLURL)
	if !strings.HasPrefix(strings.ToLower(releaseURL), "https://") {
		releaseURL = strings.TrimRight(src.ReleasesPage, "/") + "/tag/" + url.PathEscape(strings.TrimSpace(best.TagName))
	}
	assetName, downloadURL := pickAsset(best.Assets)
	return &Info{
		Current:     cur.String(),
		Latest:      bestVer.String(),
		HasUpdate:   compareSemver(bestVer, cur) > 0,
		Title:       title,
		Notes:       strings.TrimSpace(best.Body),
		PublishedAt: published,
		Source:      src.Name,
		AssetName:   assetName,
		DownloadURL: downloadURL,
		ReleaseURL:  releaseURL,
	}, nil
}

// maxReleaseBody 限制 Release 列表响应体大小, 避免异常响应占用内存。
const maxReleaseBody = 2 << 20

// fetchReleases 请求 Release 列表接口并解析 JSON。
func fetchReleases(ctx context.Context, client *http.Client, src source) ([]release, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, src.ListURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "TermLink/"+Version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseBody))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 160 {
			snippet = snippet[:160]
		}
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, snippet)
	}
	var list []release
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("解析 Release 列表失败: %w", err)
	}
	return list, nil
}

// pickAsset 从附件中挑选 Windows 安装包: 优先 setup.exe, 其次其他 exe, 最后 zip;
// 仅接受 https 下载地址, 避免明文传输安装包。
func pickAsset(assets []asset) (name, downloadURL string) {
	bestScore := -1
	for _, a := range assets {
		u := strings.TrimSpace(a.BrowserDownloadURL)
		if !strings.HasPrefix(strings.ToLower(u), "https://") {
			continue
		}
		lower := strings.ToLower(strings.TrimSpace(a.Name))
		score := -1
		switch {
		case strings.HasSuffix(lower, ".exe") && strings.Contains(lower, "setup"):
			score = 3
		case strings.HasSuffix(lower, ".exe"):
			score = 2
		case strings.HasSuffix(lower, ".zip"):
			score = 1
		}
		if score > bestScore {
			bestScore = score
			name = a.Name
			downloadURL = u
		}
	}
	return name, downloadURL
}
