package service

import (
	"fmt"

	"github.com/juper-ur/Cove/internal/domain"
)

// SettingsService 暴露界面偏好设置的读取与保存。
type SettingsService struct {
	repo domain.SettingsRepository
}

// NewSettingsService 创建设置服务。
func NewSettingsService(repo domain.SettingsRepository) *SettingsService {
	return &SettingsService{repo: repo}
}

// Get 返回当前应用设置；未保存过时返回默认值。
func (s *SettingsService) Get() (domain.AppSettings, error) {
	settings, err := s.repo.Load()
	if err != nil {
		return domain.AppSettings{}, fmt.Errorf("加载应用设置失败: %w", err)
	}
	return settings, nil
}

// Save 保存设置并返回规范化后实际生效的值。
func (s *SettingsService) Save(settings domain.AppSettings) (domain.AppSettings, error) {
	saved, err := s.repo.Save(settings)
	if err != nil {
		return domain.AppSettings{}, fmt.Errorf("保存应用设置失败: %w", err)
	}
	return saved, nil
}
