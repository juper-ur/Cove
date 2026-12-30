// Package windterm 提供 WindTerm 会话数据的定位、解析、凭据解密与导入能力。
package windterm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ErrWindTermNotFound 表示在所选目录及其附近未找到 WindTerm 会话文件。
var ErrWindTermNotFound = errors.New("未找到 WindTerm 会话文件")

// DefaultGroup 是 WindTerm 会话缺失 session.group 时的默认分组名。
const DefaultGroup = "未分组"

const (
	sessionsRelativeV10 = "profiles/default.v10/terminal/user.sessions"
	sessionsDotWindV10  = ".wind/profiles/default.v10/terminal/user.sessions"
	maxParentLevels     = 3
)

// Layout 描述一次定位的结果。
type Layout struct {
	Root         string
	SessionsFile string
	ConfigFile   string
	Tried        []string
}

// Locate 从用户选择的任意目录出发探测 WindTerm 的 user.sessions。
// 探测顺序：当前目录下的 .wind 或 profiles/default.v10，随后逐层向上最多 3 级父目录，
// 最后用通配符兜底兼容不同版本号的数据目录。
func Locate(folder string) (Layout, error) {
	trimmed := strings.TrimSpace(folder)
	if trimmed == "" {
		return Layout{}, errors.New("请选择 WindTerm 数据目录")
	}
	start, err := filepath.Abs(trimmed)
	if err != nil {
		return Layout{}, fmt.Errorf("解析目录路径失败: %w", err)
	}
	info, err := os.Stat(start)
	if err != nil {
		return Layout{}, fmt.Errorf("目录不可访问: %w", err)
	}
	if !info.IsDir() {
		return Layout{}, errors.New("所选路径不是目录")
	}

	var tried []string
	seen := map[string]bool{}
	base := start
	for level := 0; level <= maxParentLevels; level++ {
		relPaths := []string{sessionsRelativeV10, sessionsDotWindV10}
		for _, rel := range relPaths {
			candidate := filepath.Join(base, filepath.FromSlash(rel))
			if seen[candidate] {
				continue
			}
			seen[candidate] = true
			tried = append(tried, candidate)
			if isFile(candidate) {
				return buildLayout(start, candidate), nil
			}
		}
		if found := globSessions(base, &tried, seen); found != "" {
			return buildLayout(start, found), nil
		}
		parent := filepath.Dir(base)
		if parent == base {
			break
		}
		base = parent
	}
	return Layout{Tried: tried}, fmt.Errorf("%w（已尝试：%s）", ErrWindTermNotFound, strings.Join(tried, "; "))
}

// globSessions 兼容非 default.v10 版本目录，例如 profiles/default.v9/terminal/user.sessions。
func globSessions(base string, tried *[]string, seen map[string]bool) string {
	patterns := []string{
		filepath.Join(base, "profiles", "*", "terminal", "user.sessions"),
		filepath.Join(base, ".wind", "profiles", "*", "terminal", "user.sessions"),
	}
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		sort.Strings(matches)
		for _, match := range matches {
			if !seen[match] {
				seen[match] = true
				*tried = append(*tried, match)
			}
			if isFile(match) {
				return match
			}
		}
	}
	return ""
}

func buildLayout(root, sessionsFile string) Layout {
	return Layout{
		Root:         root,
		SessionsFile: sessionsFile,
		ConfigFile:   findConfigFile(sessionsFile),
	}
}

// findConfigFile 查找 user.config：优先 sessions 所在 profile 目录，其次同级目录。
func findConfigFile(sessionsFile string) string {
	terminalDir := filepath.Dir(sessionsFile)
	profileDir := filepath.Dir(terminalDir)
	candidates := []string{
		filepath.Join(profileDir, "user.config"),
		filepath.Join(terminalDir, "user.config"),
		filepath.Join(profileDir, "user.cfg"),
	}
	for _, candidate := range candidates {
		if isFile(candidate) {
			return candidate
		}
	}
	return ""
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
