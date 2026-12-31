//go:build windows

package localterm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// platformShells 探测 Windows 上可用的 PowerShell 与命令提示符。
// 优先列出 PowerShell 7（pwsh），其次系统自带的 Windows PowerShell 与 cmd。
// 仅依赖 PATH 可能漏掉系统目录（部分环境 PATH 不含 WindowsPowerShell），
// 因此找不到时再按已知安装位置探测。
func platformShells() []shellSpec {
	candidates := []shellSpec{
		{ID: "pwsh", Name: "PowerShell 7", Path: "pwsh.exe", Args: []string{"-NoLogo"}},
		{ID: "powershell", Name: "PowerShell", Path: "powershell.exe", Args: []string{"-NoLogo"}},
		{ID: "cmd", Name: "命令提示符", Path: "cmd.exe"},
	}
	specs := make([]shellSpec, 0, len(candidates))
	for _, candidate := range candidates {
		resolved := resolveShellPath(candidate.Path)
		if resolved == "" {
			continue
		}
		candidate.Path = resolved
		specs = append(specs, candidate)
	}
	return specs
}

// resolveShellPath 先按 PATH 查找可执行文件，失败后回退到系统已知安装路径。
func resolveShellPath(name string) string {
	if resolved, err := exec.LookPath(name); err == nil {
		return resolved
	}
	for _, path := range fallbackShellPaths(name) {
		info, err := os.Stat(path)
		if err == nil && !info.IsDir() {
			return path
		}
	}
	return ""
}

func fallbackShellPaths(name string) []string {
	systemRoot := os.Getenv("SystemRoot")
	if systemRoot == "" {
		systemRoot = `C:\Windows`
	}
	programFiles := os.Getenv("ProgramFiles")
	localAppData := os.Getenv("LOCALAPPDATA")
	switch strings.ToLower(name) {
	case "powershell.exe":
		return []string{filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0", name)}
	case "cmd.exe":
		return []string{filepath.Join(systemRoot, "System32", name)}
	case "pwsh.exe":
		paths := make([]string, 0, 3)
		if programFiles != "" {
			paths = append(paths,
				filepath.Join(programFiles, "PowerShell", "7", name),
				filepath.Join(programFiles, "PowerShell", "7-preview", name),
			)
		}
		if localAppData != "" {
			paths = append(paths, filepath.Join(localAppData, "Microsoft", "WindowsApps", name))
		}
		return paths
	default:
		return nil
	}
}
