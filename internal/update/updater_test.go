package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"ssh-terminal/internal/domain"
)

func TestGitHubSourceLatestRelease(t *testing.T) {
	t.Parallel()
	payload := map[string]any{
		"tag_name":     "v0.2.0",
		"body":         "修复若干问题",
		"published_at": "2026-12-30T08:00:00Z",
		"assets": []map[string]any{
			{
				"name":                 "SSH-Terminal-Setup-0.2.0.exe",
				"size":                 1234,
				"browser_download_url": "https://example.invalid/setup.exe",
			},
		},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/juper-ur/ssh-terminal/releases/latest" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("缺少 User-Agent 请求头")
		}
		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer server.Close()

	source := newGitHubSourceWithBase("juper-ur/ssh-terminal", server.URL, server.Client())
	release, err := source.LatestRelease(context.Background())
	if err != nil {
		t.Fatalf("LatestRelease: %v", err)
	}
	if release == nil {
		t.Fatal("expected release")
	}
	if release.TagName != "v0.2.0" || release.Body != "修复若干问题" {
		t.Fatalf("unexpected release: %+v", release)
	}
	if len(release.Assets) != 1 || release.Assets[0].Name != "SSH-Terminal-Setup-0.2.0.exe" {
		t.Fatalf("unexpected assets: %+v", release.Assets)
	}
}

func TestGitHubSourceLatestReleaseNotFound(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	source := newGitHubSourceWithBase("juper-ur/ssh-terminal", server.URL, server.Client())
	release, err := source.LatestRelease(context.Background())
	if err != nil {
		t.Fatalf("LatestRelease: %v", err)
	}
	if release != nil {
		t.Fatalf("expected nil release, got %+v", release)
	}
}

func TestGitHubSourceDownloadProgress(t *testing.T) {
	t.Parallel()
	content := strings.Repeat("installer-bytes", 4096)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		_, _ = io.WriteString(w, content)
	}))
	defer server.Close()

	source := newGitHubSourceWithBase("juper-ur/ssh-terminal", server.URL, server.Client())
	var got strings.Builder
	var calls int
	var lastWritten, lastTotal int64
	err := source.Download(context.Background(), server.URL+"/setup.exe", &got, func(written, total int64) {
		calls++
		lastWritten, lastTotal = written, total
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if got.String() != content {
		t.Fatal("downloaded content mismatch")
	}
	if calls == 0 || lastWritten != int64(len(content)) || lastTotal != int64(len(content)) {
		t.Fatalf("unexpected progress: calls=%d written=%d total=%d", calls, lastWritten, lastTotal)
	}
}

func TestSelectInstallerAsset(t *testing.T) {
	t.Parallel()
	assets := []ReleaseAsset{
		{Name: "SHA256SUMS"},
		{Name: "ssh-terminal.exe"},
		{Name: "SSH-Terminal-Setup-0.2.0.exe", Size: 10},
		{Name: "SSH-Terminal-Setup-0.2.0-amd64.exe", Size: 20},
	}
	got, ok := selectInstallerAsset(assets)
	if !ok {
		t.Fatal("expected installer asset")
	}
	if got.Name != "SSH-Terminal-Setup-0.2.0-amd64.exe" {
		t.Fatalf("unexpected asset: %+v", got)
	}

	if _, ok := selectInstallerAsset([]ReleaseAsset{{Name: "ssh-terminal.exe"}}); ok {
		t.Fatal("portable exe must not be selected as installer")
	}
}

func TestFindChecksumAsset(t *testing.T) {
	t.Parallel()
	assets := []ReleaseAsset{{Name: "setup.exe"}, {Name: "SHA256SUMS.txt"}}
	got, ok := findChecksumAsset(assets)
	if !ok || got.Name != "SHA256SUMS.txt" {
		t.Fatalf("unexpected checksum asset: %+v ok=%v", got, ok)
	}
}

func TestParseSHA256ForFile(t *testing.T) {
	t.Parallel()
	hashA := strings.Repeat("A", 64)
	hashB := strings.Repeat("b", 64)
	content := strings.Join([]string{
		"# comment",
		hashA + "  SSH-Terminal-Setup-0.2.0.exe",
		hashB + " *other.exe",
		"SHA256 (SSH-Terminal-Setup-0.3.0.exe) = " + hashB,
	}, "\n")

	got, ok := parseSHA256ForFile(content, "SSH-Terminal-Setup-0.2.0.exe")
	if !ok || !strings.EqualFold(got, hashA) {
		t.Fatalf("parse first line: got=%q ok=%v", got, ok)
	}
	if got, ok := parseSHA256ForFile(content, "dir/SSH-Terminal-Setup-0.2.0.exe"); !ok || !strings.EqualFold(got, hashA) {
		t.Fatalf("parse with path prefix: got=%q ok=%v", got, ok)
	}
	if got, ok := parseSHA256ForFile(content, "SSH-Terminal-Setup-0.3.0.exe"); !ok || got != hashB {
		t.Fatalf("parse BSD format: got=%q ok=%v", got, ok)
	}
	if _, ok := parseSHA256ForFile(content, "missing.exe"); ok {
		t.Fatal("unexpected match for missing file")
	}
}

func TestUpdaterCheck(t *testing.T) {
	t.Parallel()
	updater := newTestUpdater(t, &fakeSource{})
	info, err := updater.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.Available {
		t.Fatal("no release should mean not available")
	}

	source := &fakeSource{release: &Release{
		TagName: "v0.2.0",
		Body:    "更新内容",
		Assets:  []ReleaseAsset{{Name: "SSH-Terminal-Setup-0.2.0.exe", Size: 99, URL: "https://example.invalid/setup.exe"}},
	}}
	updater = newTestUpdater(t, source)
	info, err = updater.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !info.Available || info.LatestVersion != "0.2.0" || info.Size != 99 {
		t.Fatalf("unexpected update info: %+v", info)
	}
}

func TestUpdaterCheckWithoutInstaller(t *testing.T) {
	t.Parallel()
	source := &fakeSource{release: &Release{
		TagName: "v0.2.0",
		Assets:  []ReleaseAsset{{Name: "ssh-terminal.exe"}},
	}}
	updater := newTestUpdater(t, source)
	if _, err := updater.Check(context.Background()); err == nil {
		t.Fatal("expected error when release has no installer")
	}
}

func TestUpdaterInstallSuccess(t *testing.T) {
	t.Parallel()
	payload := []byte("fake-nsis-installer")
	hash := sha256Hex(payload)
	source := &fakeSource{
		release: &Release{
			TagName: "v0.2.0",
			Assets: []ReleaseAsset{
				{Name: "SSH-Terminal-Setup-0.2.0.exe", Size: int64(len(payload)), URL: "https://example.invalid/setup.exe"},
				{Name: "SHA256SUMS", URL: "https://example.invalid/SHA256SUMS"},
			},
		},
		download: payload,
		checksum: hash + "  SSH-Terminal-Setup-0.2.0.exe\n",
	}
	var launched, quit bool
	notifier := &fakeNotifier{}
	updater := newTestUpdater(t, source)
	updater.opts.Notifier = notifier
	updater.opts.Quit = func() { quit = true }
	updater.opts.LaunchInstaller = func(installerPath, exePath string) error {
		if installerPath == "" || exePath == "" {
			t.Fatalf("empty installer/exe path")
		}
		if _, err := os.Stat(installerPath); err != nil {
			t.Fatalf("installer file missing: %v", err)
		}
		launched = true
		return nil
	}

	updater.install()

	if !launched || !quit {
		t.Fatalf("expected launch=%v quit=%v", launched, quit)
	}
	last := notifier.last()
	if last.Stage != domain.UpdateStageInstalling {
		t.Fatalf("unexpected last stage: %+v", last)
	}
}

func TestUpdaterInstallChecksumMismatch(t *testing.T) {
	t.Parallel()
	payload := []byte("fake-nsis-installer")
	source := &fakeSource{
		release: &Release{
			TagName: "v0.2.0",
			Assets: []ReleaseAsset{
				{Name: "SSH-Terminal-Setup-0.2.0.exe", Size: int64(len(payload)), URL: "https://example.invalid/setup.exe"},
				{Name: "SHA256SUMS", URL: "https://example.invalid/SHA256SUMS"},
			},
		},
		download: payload,
		checksum: strings.Repeat("0", 64) + "  SSH-Terminal-Setup-0.2.0.exe\n",
	}
	notifier := &fakeNotifier{}
	updater := newTestUpdater(t, source)
	updater.opts.Notifier = notifier
	updater.opts.LaunchInstaller = func(_, _ string) error {
		t.Fatal("installer must not launch when checksum mismatches")
		return nil
	}
	updater.opts.Quit = func() { t.Fatal("app must not quit when checksum mismatches") }

	updater.install()

	last := notifier.last()
	if last.Stage != domain.UpdateStageError || !strings.Contains(last.Message, "校验失败") {
		t.Fatalf("unexpected error event: %+v", last)
	}
}

func TestUpdaterInstallMissingChecksumAsset(t *testing.T) {
	t.Parallel()
	payload := []byte("fake-nsis-installer")
	source := &fakeSource{
		release: &Release{
			TagName: "v0.2.0",
			Assets: []ReleaseAsset{
				{Name: "SSH-Terminal-Setup-0.2.0.exe", Size: int64(len(payload)), URL: "https://example.invalid/setup.exe"},
			},
		},
		download: payload,
	}
	notifier := &fakeNotifier{}
	updater := newTestUpdater(t, source)
	updater.opts.Notifier = notifier
	updater.install()
	last := notifier.last()
	if last.Stage != domain.UpdateStageError || !strings.Contains(last.Message, "SHA256SUMS") {
		t.Fatalf("unexpected error event: %+v", last)
	}
}

func TestUpdaterStartInstallRejectsConcurrent(t *testing.T) {
	t.Parallel()
	releaseCh := make(chan struct{})
	source := &blockingSource{releaseCh: releaseCh}
	updater := newTestUpdater(t, source)
	if err := updater.StartInstall(); err != nil {
		t.Fatalf("first StartInstall: %v", err)
	}
	if err := updater.StartInstall(); err == nil {
		t.Fatal("second StartInstall should fail while running")
	}
	close(releaseCh)
}

type fakeSource struct {
	release  *Release
	download []byte
	checksum string
}

func (f *fakeSource) LatestRelease(_ context.Context) (*Release, error) {
	return f.release, nil
}

func (f *fakeSource) Download(_ context.Context, _ string, dst io.Writer, onProgress func(int64, int64)) error {
	if _, err := dst.Write(f.download); err != nil {
		return fmt.Errorf("write fake download: %w", err)
	}
	if onProgress != nil {
		onProgress(int64(len(f.download)), int64(len(f.download)))
	}
	return nil
}

func (f *fakeSource) FetchText(_ context.Context, _ string) (string, error) {
	return f.checksum, nil
}

type blockingSource struct {
	releaseCh chan struct{}
}

func (b *blockingSource) LatestRelease(_ context.Context) (*Release, error) {
	<-b.releaseCh
	return nil, nil
}

func (b *blockingSource) Download(_ context.Context, _ string, _ io.Writer, _ func(int64, int64)) error {
	return nil
}

func (b *blockingSource) FetchText(_ context.Context, _ string) (string, error) {
	return "", nil
}

type fakeNotifier struct {
	events []domain.UpdateProgress
}

func (f *fakeNotifier) PublishUpdateProgress(progress domain.UpdateProgress) {
	f.events = append(f.events, progress)
}

func (f *fakeNotifier) last() domain.UpdateProgress {
	if len(f.events) == 0 {
		return domain.UpdateProgress{}
	}
	return f.events[len(f.events)-1]
}

func newTestUpdater(t *testing.T, source Source) *Updater {
	t.Helper()
	updater, err := NewUpdater(&Options{
		CurrentVersion:  "0.1.0",
		Source:          source,
		LaunchInstaller: func(_, _ string) error { return nil },
		Quit:            func() {},
		TempDir:         t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewUpdater: %v", err)
	}
	return updater
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
