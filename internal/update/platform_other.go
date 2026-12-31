//go:build !windows

package update

// SupportsInAppUpdate 表示当前平台支持应用内自动更新。
// macOS / Linux 暂未实现对应的安装包替换流程，先提示用户手动下载。
const SupportsInAppUpdate = false
