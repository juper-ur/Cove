package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DefaultRepository 是应用所在的 GitHub 仓库，Release 资产需包含安装包与 SHA256SUMS。
	DefaultRepository = "juper-ur/ssh-terminal"
	defaultAPIBase    = "https://api.github.com"
	maxJSONBodySize   = 1 << 20
	maxTextBodySize   = 1 << 20
)

// ReleaseAsset 描述 GitHub Release 上的一个附件。
type ReleaseAsset struct {
	Name string
	Size int64
	URL  string
}

// Release 是更新流程关心的一次发布信息。
type Release struct {
	TagName     string
	Body        string
	PublishedAt string
	Assets      []ReleaseAsset
}

// Source 抽象更新源，隔离 GitHub API 细节以便测试与替换。
type Source interface {
	// LatestRelease 返回最新正式发布；仓库尚无 Release 时返回 (nil, nil)。
	LatestRelease(ctx context.Context) (*Release, error)
	// Download 将附件流式写入 dst，并回调已写入字节数与总字节数（未知时为 0）。
	Download(ctx context.Context, url string, dst io.Writer, onProgress func(written, total int64)) error
	// FetchText 读取文本附件（如 SHA256SUMS）。
	FetchText(ctx context.Context, url string) (string, error)
}

// GitHubSource 基于 GitHub Releases API 实现更新源。
type GitHubSource struct {
	repository     string
	apiBase        string
	client         *http.Client
	downloadClient *http.Client
}

// NewGitHubSource 创建使用官方 GitHub API 的更新源。
func NewGitHubSource(repository string) *GitHubSource {
	return &GitHubSource{
		repository:     repository,
		apiBase:        defaultAPIBase,
		client:         &http.Client{Timeout: 30 * time.Second},
		downloadClient: &http.Client{Timeout: 15 * time.Minute},
	}
}

// newGitHubSourceWithBase 允许测试指向本地 HTTP 服务。
func newGitHubSourceWithBase(repository, apiBase string, client *http.Client) *GitHubSource {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &GitHubSource{
		repository:     repository,
		apiBase:        apiBase,
		client:         client,
		downloadClient: client,
	}
}

type releasePayload struct {
	TagName     string `json:"tag_name"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// LatestRelease 查询仓库最新 Release；仓库还没有 Release 时返回 nil。
func (g *GitHubSource) LatestRelease(ctx context.Context) (*Release, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", g.apiBase, g.repository)
	body, err := g.fetch(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}
	defer func() { _ = body.Close() }()

	var payload releasePayload
	if err := json.NewDecoder(io.LimitReader(body, maxJSONBodySize)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("解析 GitHub Release 失败: %w", err)
	}
	release := &Release{
		TagName:     payload.TagName,
		Body:        payload.Body,
		PublishedAt: payload.PublishedAt,
		Assets:      make([]ReleaseAsset, 0, len(payload.Assets)),
	}
	for _, asset := range payload.Assets {
		release.Assets = append(release.Assets, ReleaseAsset{
			Name: asset.Name,
			Size: asset.Size,
			URL:  asset.BrowserDownloadURL,
		})
	}
	return release, nil
}

// fetch 发起 GET 请求；404 时返回 (nil, nil) 表示尚无发布。
func (g *GitHubSource) fetch(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ssh-terminal-updater")
	resp, err := g.client.Do(req) //nolint:gosec // URL 由固定的 GitHub API 地址与仓库名拼接，不接受用户输入
	if err != nil {
		return nil, fmt.Errorf("请求更新服务失败: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("更新服务返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}
	return resp.Body, nil
}

// Download 下载安装包并持续回调进度。
func (g *GitHubSource) Download(
	ctx context.Context,
	url string,
	dst io.Writer,
	onProgress func(written, total int64),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("创建下载请求失败: %w", err)
	}
	req.Header.Set("User-Agent", "ssh-terminal-updater")
	resp, err := g.downloadClient.Do(req) //nolint:gosec // URL 来自 GitHub Release 资产地址
	if err != nil {
		return fmt.Errorf("下载安装包失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载安装包失败: HTTP %d", resp.StatusCode)
	}
	total := resp.ContentLength
	if total < 0 {
		total = 0
	}
	if err := copyWithProgress(dst, resp.Body, total, onProgress); err != nil {
		return fmt.Errorf("下载安装包失败: %w", err)
	}
	return nil
}

// FetchText 读取文本附件（如 SHA256SUMS）。
func (g *GitHubSource) FetchText(ctx context.Context, url string) (string, error) {
	body, err := g.fetch(ctx, url)
	if err != nil {
		return "", err
	}
	if body == nil {
		return "", errors.New("校验文件不存在")
	}
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(body, maxTextBodySize))
	if err != nil {
		return "", fmt.Errorf("读取校验文件失败: %w", err)
	}
	return string(raw), nil
}

func copyWithProgress(
	dst io.Writer,
	src io.Reader,
	total int64,
	onProgress func(written, total int64),
) error {
	buf := make([]byte, 32*1024)
	var written int64
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			writtenNow, writeErr := dst.Write(chunk)
			if writeErr != nil {
				return fmt.Errorf("写入安装包失败: %w", writeErr)
			}
			written += int64(writtenNow)
			if onProgress != nil {
				onProgress(written, total)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return fmt.Errorf("读取安装包数据失败: %w", readErr)
		}
	}
}

// selectInstallerAsset 选择 Windows NSIS 安装包附件（文件名含 setup 或 installer 的 .exe）。
func selectInstallerAsset(assets []ReleaseAsset) (ReleaseAsset, bool) {
	var fallback ReleaseAsset
	foundFallback := false
	for _, asset := range assets {
		lower := strings.ToLower(asset.Name)
		if !strings.HasSuffix(lower, ".exe") {
			continue
		}
		if !strings.Contains(lower, "setup") && !strings.Contains(lower, "installer") {
			continue
		}
		if strings.Contains(lower, "amd64") || strings.Contains(lower, "x64") {
			return asset, true
		}
		if !foundFallback {
			fallback = asset
			foundFallback = true
		}
	}
	return fallback, foundFallback
}

// findChecksumAsset 查找发布中的校验和文件附件。
func findChecksumAsset(assets []ReleaseAsset) (ReleaseAsset, bool) {
	for _, asset := range assets {
		lower := strings.ToLower(strings.TrimSpace(asset.Name))
		switch lower {
		case "sha256sums", "sha256sums.txt", "checksums.txt", "sha256sum.txt":
			return asset, true
		default:
		}
	}
	return ReleaseAsset{}, false
}

// parseSHA256ForFile 从 sha256sum 格式文本中解析目标文件的 SHA256 值。
// 兼容 "hash  filename"、"hash *filename" 与 "SHA256 (filename) = hash" 三种写法。
func parseSHA256ForFile(content, filename string) (string, bool) {
	target := strings.ToLower(filepath.Base(filename))
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if hash, ok := parseChecksumLine(line, target); ok {
			return hash, true
		}
	}
	return "", false
}

func parseChecksumLine(line, target string) (string, bool) {
	fields := strings.Fields(line)
	if len(fields) >= 2 && isSHA256Hex(fields[0]) {
		name := strings.TrimPrefix(fields[1], "*")
		if strings.EqualFold(filepath.Base(name), target) {
			return strings.ToLower(fields[0]), true
		}
		return "", false
	}
	// BSD 格式：SHA256 (filename) = hash
	if !strings.HasPrefix(strings.ToUpper(line), "SHA256 (") {
		return "", false
	}
	closeIdx := strings.Index(line, ")")
	eqIdx := strings.Index(line, "=")
	if closeIdx < 0 || eqIdx < 0 || eqIdx < closeIdx {
		return "", false
	}
	name := strings.TrimSpace(line[len("SHA256 ("):closeIdx])
	hash := strings.ToLower(strings.TrimSpace(line[eqIdx+1:]))
	if strings.EqualFold(filepath.Base(name), target) && isSHA256Hex(hash) {
		return hash, true
	}
	return "", false
}

func isSHA256Hex(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, ch := range value {
		switch {
		case ch >= '0' && ch <= '9':
		case ch >= 'a' && ch <= 'f':
		case ch >= 'A' && ch <= 'F':
		default:
			return false
		}
	}
	return true
}
