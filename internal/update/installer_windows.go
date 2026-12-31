//go:build windows

package update

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const createNoWindow = 0x08000000

// LaunchInstaller 通过独立 cmd 进程静默运行 NSIS 安装包并在安装完成后重启应用。
// 先延迟约两秒等待当前进程退出释放 exe 文件锁，再执行安装、重启与临时安装包清理。
func LaunchInstaller(installerPath, exePath string) error {
	installDir := filepath.Dir(exePath)
	// NSIS 的 /D 参数必须位于命令行末尾且不能加引号，因此安装目录放在最后。
	// 三个路径都会拼接到 cmd.exe 命令行，统一拒绝 cmd 元字符以避免命令注入。
	for _, path := range []string{installDir, installerPath, exePath} {
		if path == "" || strings.ContainsAny(path, `&"^%`) {
			return fmt.Errorf("路径包含不支持的字符: %s", path)
		}
	}
	script := `ping -n 3 127.0.0.1 >nul & "` + installerPath + `" /S /D=` + installDir +
		` & start "" "` + exePath + `" & del /f /q "` + installerPath + `"`
	//nolint:gosec // 参数均来自本进程生成的临时文件路径与 os.Executable()
	cmd := exec.Command("cmd.exe", "/c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动安装程序失败: %w", err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
