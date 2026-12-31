package service

import (
	"fmt"

	"github.com/juper-ur/Cove/internal/domain"
	"github.com/juper-ur/Cove/internal/session"
)

// LocalTerminalService 暴露本地 shell 列表与打开本地终端的操作。
type LocalTerminalService struct {
	manager *session.Manager
}

// NewLocalTerminalService 创建本地终端服务。
func NewLocalTerminalService(manager *session.Manager) *LocalTerminalService {
	return &LocalTerminalService{manager: manager}
}

// AvailableShells 返回当前平台可用的本地 shell（如 PowerShell、cmd、zsh）。
func (s *LocalTerminalService) AvailableShells() []domain.LocalShell {
	return s.manager.LocalShells()
}

// OpenTerminal 打开指定类型的本地终端会话，事件流与 SSH 会话一致。
func (s *LocalTerminalService) OpenTerminal(shellID string) (domain.SessionInfo, error) {
	info, err := s.manager.ConnectLocal(shellID)
	if err != nil {
		return domain.SessionInfo{}, fmt.Errorf("打开本地终端失败: %w", err)
	}
	return info, nil
}
