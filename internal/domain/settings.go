package domain

// AppSettings 是应用级界面偏好设置，持久化在配置目录的 settings.json 中。
// 该文件可手工编辑；加载时会补齐缺失字段并把数值收敛到合法范围。
type AppSettings struct {
	Theme             string `json:"theme"`
	FontSize          int    `json:"fontSize"`
	Scrollback        int    `json:"scrollback"`
	CursorBlink       bool   `json:"cursorBlink"`
	SidebarWidth      int    `json:"sidebarWidth"`
	SidebarCollapsed  bool   `json:"sidebarCollapsed"`
	SkipUpdateVersion string `json:"skipUpdateVersion,omitempty"`
}

const (
	// DefaultThemeID 是默认终端主题标识。
	DefaultThemeID = "midnight"
	// MinFontSize 是终端字号允许的最小值。
	MinFontSize = 10
	// MaxFontSize 是终端字号允许的最大值。
	MaxFontSize = 24
	// MinScrollback 是回滚缓冲区行数允许的最小值。
	MinScrollback = 1000
	// MaxScrollback 是回滚缓冲区行数允许的最大值。
	MaxScrollback = 50000
	// MinSidebarWidth 是侧栏宽度允许的最小值（像素）。
	MinSidebarWidth = 168
	// MaxSidebarWidth 是侧栏宽度允许的最大值（像素），前端会按窗口宽度进一步收敛。
	MaxSidebarWidth = 1000
)

// DefaultAppSettings 返回默认设置；前端会按窗口宽度进一步约束侧栏上限。
func DefaultAppSettings() AppSettings {
	return AppSettings{
		Theme:        DefaultThemeID,
		FontSize:     14,
		Scrollback:   5000,
		CursorBlink:  true,
		SidebarWidth: 240,
	}
}

// Normalized 返回校验并收敛后的设置副本，避免异常配置导致界面无法使用。
func (s AppSettings) Normalized() AppSettings {
	defaults := DefaultAppSettings()
	if s.Theme == "" {
		s.Theme = defaults.Theme
	}
	s.FontSize = clampIntRange(s.FontSize, MinFontSize, MaxFontSize, defaults.FontSize)
	s.Scrollback = clampIntRange(s.Scrollback, MinScrollback, MaxScrollback, defaults.Scrollback)
	s.SidebarWidth = clampIntRange(s.SidebarWidth, MinSidebarWidth, MaxSidebarWidth, defaults.SidebarWidth)
	return s
}

func clampIntRange(value, minValue, maxValue, fallback int) int {
	if value == 0 {
		return fallback
	}
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}
