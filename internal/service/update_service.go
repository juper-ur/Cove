package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/juper-ur/Cove/internal/domain"
	"github.com/juper-ur/Cove/internal/update"
)

const updateCheckTimeout = 20 * time.Second

// UpdateService 向前端暴露版本检查与安装包自动更新能力。
type UpdateService struct {
	updater *update.Updater
}

// NewUpdateService 创建更新服务。
func NewUpdateService(updater *update.Updater) *UpdateService {
	return &UpdateService{updater: updater}
}

// CurrentVersion 返回当前应用版本号。
func (s *UpdateService) CurrentVersion() string {
	return s.updater.CurrentVersion()
}

// Check 查询 GitHub Releases 是否存在可安装的新版本。
func (s *UpdateService) Check() (domain.UpdateInfo, error) {
	version := s.updater.CurrentVersion()
	if !update.SupportsInAppUpdate {
		return domain.UpdateInfo{CurrentVersion: version, LatestVersion: version},
			errors.New("当前平台暂不支持应用内自动更新，请前往 GitHub Releases 手动下载安装包")
	}
	ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
	defer cancel()
	info, err := s.updater.Check(ctx)
	if err != nil {
		return domain.UpdateInfo{}, fmt.Errorf("检查更新失败: %w", err)
	}
	return info, nil
}

// InstallLatest 在后台下载、校验并静默安装最新版本，进度通过 update:progress 事件推送。
func (s *UpdateService) InstallLatest() error {
	if !update.SupportsInAppUpdate {
		return errors.New("当前平台暂不支持应用内自动更新，请前往 GitHub Releases 手动下载安装包")
	}
	if err := s.updater.StartInstall(); err != nil {
		return fmt.Errorf("启动更新失败: %w", err)
	}
	return nil
}
