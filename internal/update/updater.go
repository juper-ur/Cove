package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ssh-terminal/internal/domain"
)

const (
	updateDownloadTimeout  = 30 * time.Minute
	updateProgressInterval = 120 * time.Millisecond
)

// Notifier 将更新进度推送到界面层。
type Notifier interface {
	PublishUpdateProgress(progress domain.UpdateProgress)
}

// Options 是构造更新器所需的依赖。
type Options struct {
	CurrentVersion  string
	Source          Source
	Notifier        Notifier
	LaunchInstaller func(installerPath, exePath string) error
	Quit            func()
	// TempDir 为更新安装包存放目录，为空时使用系统临时目录（测试可注入独立目录）。
	TempDir string
}

// Updater 负责检查更新、下载并校验安装包、启动静默安装后退出应用。
type Updater struct {
	opts Options

	mu         sync.Mutex
	installing bool
}

// NewUpdater 校验依赖并创建更新器。
func NewUpdater(opts *Options) (*Updater, error) {
	if opts == nil {
		return nil, errors.New("更新器配置为空")
	}
	if opts.CurrentVersion == "" {
		return nil, errors.New("更新器缺少当前版本号")
	}
	if opts.Source == nil {
		return nil, errors.New("更新器缺少更新源")
	}
	if opts.LaunchInstaller == nil {
		return nil, errors.New("更新器缺少安装器启动函数")
	}
	if opts.Quit == nil {
		return nil, errors.New("更新器缺少退出回调")
	}
	return &Updater{opts: *opts}, nil
}

// CurrentVersion 返回当前应用版本号。
func (u *Updater) CurrentVersion() string {
	return u.opts.CurrentVersion
}

// Check 查询最新 Release，判断是否存在可安装的新版本。
func (u *Updater) Check(ctx context.Context) (domain.UpdateInfo, error) {
	info := domain.UpdateInfo{
		CurrentVersion: u.opts.CurrentVersion,
		LatestVersion:  u.opts.CurrentVersion,
	}
	release, err := u.opts.Source.LatestRelease(ctx)
	if err != nil {
		return info, fmt.Errorf("查询最新版本信息失败: %w", err)
	}
	if release == nil {
		return info, nil
	}
	info.LatestVersion = NormalizeVersion(release.TagName)
	info.ReleaseNotes = release.Body
	info.PublishedAt = release.PublishedAt
	if !IsNewerVersion(info.LatestVersion, u.opts.CurrentVersion) {
		return info, nil
	}
	asset, ok := selectInstallerAsset(release.Assets)
	if !ok {
		return info, errors.New("最新版本未提供 Windows 安装包")
	}
	info.Available = true
	info.AssetName = asset.Name
	info.Size = asset.Size
	return info, nil
}

// StartInstall 在后台执行下载、校验与静默安装，立即返回。
func (u *Updater) StartInstall() error {
	u.mu.Lock()
	if u.installing {
		u.mu.Unlock()
		return errors.New("更新任务已在进行中")
	}
	u.installing = true
	u.mu.Unlock()

	go func() {
		defer func() {
			u.mu.Lock()
			u.installing = false
			u.mu.Unlock()
		}()
		u.install()
	}()
	return nil
}

// install 串起检查、下载、校验、启动安装器并退出的完整流程，在后台 goroutine 中执行。
func (u *Updater) install() {
	ctx, cancel := context.WithTimeout(context.Background(), updateDownloadTimeout)
	defer cancel()

	release, latest, installer, err := u.resolveInstallable(ctx)
	if err != nil {
		u.emitError("", err.Error())
		return
	}
	sumsAsset, ok := findChecksumAsset(release.Assets)
	if !ok {
		u.emitError(latest, "该版本缺少校验文件 SHA256SUMS，已取消更新")
		return
	}
	expected, err := u.expectedChecksum(ctx, sumsAsset.URL, installer.Name)
	if err != nil {
		u.emitError(latest, err.Error())
		return
	}
	installerPath, actual, err := u.downloadInstaller(ctx, installer, latest)
	if err != nil {
		u.emitError(latest, err.Error())
		return
	}
	u.emit(domain.UpdateProgress{Stage: domain.UpdateStageVerifying, LatestVersion: latest, Percent: 100})
	if !strings.EqualFold(actual, expected) {
		_ = os.Remove(installerPath)
		u.emitError(latest, "安装包 SHA256 校验失败，已取消更新")
		return
	}
	if err := u.launch(installerPath); err != nil {
		u.emitError(latest, err.Error())
		return
	}
	u.emit(domain.UpdateProgress{Stage: domain.UpdateStageInstalling, LatestVersion: latest, Percent: 100})
	u.opts.Quit()
}

func (u *Updater) resolveInstallable(ctx context.Context) (*Release, string, ReleaseAsset, error) {
	release, err := u.opts.Source.LatestRelease(ctx)
	if err != nil {
		return nil, "", ReleaseAsset{}, fmt.Errorf("查询最新版本信息失败: %w", err)
	}
	if release == nil {
		return nil, "", ReleaseAsset{}, errors.New("当前已是最新版本")
	}
	latest := NormalizeVersion(release.TagName)
	if !IsNewerVersion(latest, u.opts.CurrentVersion) {
		return nil, "", ReleaseAsset{}, errors.New("当前已是最新版本")
	}
	installer, ok := selectInstallerAsset(release.Assets)
	if !ok {
		return nil, "", ReleaseAsset{}, errors.New("最新版本未提供 Windows 安装包")
	}
	return release, latest, installer, nil
}

func (u *Updater) expectedChecksum(ctx context.Context, checksumURL, installerName string) (string, error) {
	content, err := u.opts.Source.FetchText(ctx, checksumURL)
	if err != nil {
		return "", fmt.Errorf("获取校验文件失败: %w", err)
	}
	hash, ok := parseSHA256ForFile(content, installerName)
	if !ok {
		return "", fmt.Errorf("校验文件中未找到 %s 的 SHA256 记录", installerName)
	}
	return hash, nil
}

// downloadInstaller 下载安装包到临时目录，同时计算 SHA256 并节流推送进度。
func (u *Updater) downloadInstaller(
	ctx context.Context,
	asset ReleaseAsset,
	latest string,
) (installerPath, actualHash string, err error) {
	baseDir := u.opts.TempDir
	if baseDir == "" {
		baseDir = os.TempDir()
	}
	dir := filepath.Join(baseDir, "ssh-terminal-update")
	//nolint:gosec // 目录位于当前用户临时目录，仅用于存放待安装的更新包
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("创建更新临时目录失败: %w", err)
	}
	installerPath = filepath.Join(dir, "SSH-Terminal-Setup.exe")
	file, err := os.Create(installerPath) //nolint:gosec // 路径由临时目录与固定文件名拼接
	if err != nil {
		return "", "", fmt.Errorf("创建安装包文件失败: %w", err)
	}
	hasher := sha256.New()
	writer := io.MultiWriter(file, hasher)
	onProgress := u.progressEmitter(asset.Size, latest)
	downloadErr := u.opts.Source.Download(ctx, asset.URL, writer, onProgress)
	closeErr := file.Close()
	if downloadErr != nil {
		_ = os.Remove(installerPath)
		return "", "", fmt.Errorf("下载安装包失败: %w", downloadErr)
	}
	if closeErr != nil {
		_ = os.Remove(installerPath)
		return "", "", fmt.Errorf("保存安装包失败: %w", closeErr)
	}
	return installerPath, hex.EncodeToString(hasher.Sum(nil)), nil
}

func (u *Updater) progressEmitter(fallbackTotal int64, latest string) func(written, total int64) {
	var (
		mu       sync.Mutex
		lastEmit time.Time
	)
	return func(written, total int64) {
		mu.Lock()
		defer mu.Unlock()
		if total <= 0 {
			total = fallbackTotal
		}
		if written < total && time.Since(lastEmit) < updateProgressInterval {
			return
		}
		lastEmit = time.Now()
		percent := 0
		if total > 0 {
			percent = int(min(int64(100), written*100/total))
		}
		u.emit(domain.UpdateProgress{
			Stage:         domain.UpdateStageDownloading,
			LatestVersion: latest,
			Written:       written,
			Total:         total,
			Percent:       percent,
		})
	}
}

func (u *Updater) launch(installerPath string) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取当前程序路径失败: %w", err)
	}
	if err := u.opts.LaunchInstaller(installerPath, exePath); err != nil {
		return fmt.Errorf("启动安装程序失败: %w", err)
	}
	return nil
}

func (u *Updater) emit(progress domain.UpdateProgress) {
	if u.opts.Notifier != nil {
		u.opts.Notifier.PublishUpdateProgress(progress)
	}
}

func (u *Updater) emitError(latest, message string) {
	u.emit(domain.UpdateProgress{
		Stage:         domain.UpdateStageError,
		LatestVersion: latest,
		Message:       message,
	})
}
