//go:build !windows

package update

import "errors"

// LaunchInstaller 在非 Windows 平台不支持 NSIS 安装包更新。
func LaunchInstaller(_, _ string) error {
	return errors.New("仅支持在 Windows 上安装更新")
}
