// Package adapter 将领域事件桥接到 Wails 的事件总线。
package adapter

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/juper-ur/Cove/internal/domain"
)

// 事件名与载荷类型一一对应，绑定生成器会据此产出强类型 TS 事件 API。
const (
	EventTerminalOutput = "terminal:output"
	EventSessionState   = "session:state"
	EventUpdateProgress = "update:progress"
)

func init() {
	application.RegisterEvent[domain.TerminalOutput](EventTerminalOutput)
	application.RegisterEvent[domain.SessionInfo](EventSessionState)
	application.RegisterEvent[domain.UpdateProgress](EventUpdateProgress)
}

// WailsPublisher 实现 domain.Publisher，把领域事件投递到所有已打开窗口。
type WailsPublisher struct {
	app *application.App
}

// NewWailsPublisher 创建事件发布器。
func NewWailsPublisher(app *application.App) *WailsPublisher {
	return &WailsPublisher{app: app}
}

// SetApp 在应用实例创建后绑定事件总线，用于解决服务注册与应用创建的依赖顺序。
func (p *WailsPublisher) SetApp(app *application.App) {
	p.app = app
}

// PublishOutput 推送终端输出字节对应的 UTF-8 文本。
func (p *WailsPublisher) PublishOutput(output domain.TerminalOutput) {
	if p.app != nil {
		p.app.Event.Emit(EventTerminalOutput, output)
	}
}

// PublishState 推送会话状态变更。
func (p *WailsPublisher) PublishState(info *domain.SessionInfo) {
	if p.app != nil {
		// Wails v3 要求事件载荷的运行时类型与 RegisterEvent 注册类型完全一致；
		// 注册的是 domain.SessionInfo 值类型，传指针会被事件总线拒绝并丢弃。
		p.app.Event.Emit(EventSessionState, *info)
	}
}

// PublishUpdateProgress 推送更新下载与安装进度。
func (p *WailsPublisher) PublishUpdateProgress(progress domain.UpdateProgress) {
	if p.app != nil {
		p.app.Event.Emit(EventUpdateProgress, progress)
	}
}
