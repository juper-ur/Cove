//go:build !windows

package update

import "errors"

// ErrUpdateUnsupported 表示当前平台暂不支持应用内自动更新。
var ErrUpdateUnsupported = errors.New("当前平台暂不支持应用内自动更新，请前往 GitHub Releases 手动下载安装包")

// LaunchInstaller 在非 Windows 平台不支持 NSIS 安装包更新。
func LaunchInstaller(_, _ string) error {
	return ErrUpdateUnsupported
}
