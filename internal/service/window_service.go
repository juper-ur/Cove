package service

// WindowActions 抽象窗口与托盘动作，隔离服务层与具体 GUI 实现。
type WindowActions interface {
	OpenWindow()
	ShowMainWindow()
	HideMainWindow()
	Quit()
}

// WindowService 暴露多窗口与托盘显隐操作。
type WindowService struct {
	actions WindowActions
}

// NewWindowService 创建窗口服务。
func NewWindowService(actions WindowActions) *WindowService {
	return &WindowService{actions: actions}
}

// OpenWindow 打开一个新的独立终端窗口。
func (s *WindowService) OpenWindow() error {
	s.actions.OpenWindow()
	return nil
}

// ShowMainWindow 显示主窗口。
func (s *WindowService) ShowMainWindow() error {
	s.actions.ShowMainWindow()
	return nil
}

// HideMainWindow 隐藏主窗口但不退出应用。
func (s *WindowService) HideMainWindow() error {
	s.actions.HideMainWindow()
	return nil
}

// Quit 退出应用。
func (s *WindowService) Quit() error {
	s.actions.Quit()
	return nil
}
