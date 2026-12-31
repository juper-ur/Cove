// Package service 提供面向 Wails 绑定的应用服务，仅做参数校验与协议转换。
package service

import (
	"fmt"

	"github.com/juper-ur/Cove/internal/domain"
)

// ProfileService 暴露主机配置的增删改查。
type ProfileService struct {
	repo  domain.ProfileRepository
	creds domain.CredentialStore
}

// NewProfileService 创建主机配置服务。
func NewProfileService(repo domain.ProfileRepository, creds domain.CredentialStore) *ProfileService {
	return &ProfileService{repo: repo, creds: creds}
}

// List 返回已保存的主机配置。
func (s *ProfileService) List() ([]domain.HostProfile, error) {
	items, err := s.repo.List()
	if err != nil {
		return nil, fmt.Errorf("列出主机配置失败: %w", err)
	}
	return items, nil
}

// Save 新增或更新主机配置。
func (s *ProfileService) Save(profile *domain.HostProfile) (*domain.HostProfile, error) {
	saved, err := s.repo.Save(profile)
	if err != nil {
		return nil, fmt.Errorf("保存主机配置失败: %w", err)
	}
	return saved, nil
}

// Delete 删除主机配置并清理其加密凭据。
func (s *ProfileService) Delete(id string) error {
	if err := s.repo.Delete(id); err != nil {
		return fmt.Errorf("删除主机配置失败: %w", err)
	}
	// 凭据清理失败不影响主机配置的删除结果，避免用户被残留凭据卡住。
	if s.creds != nil {
		_ = s.creds.Delete(id)
	}
	return nil
}
