//go:build !windows

package localterm

import (
	"os"
	"os/exec"
	"path/filepath"
)

// platformShells 探测 macOS / Linux 上可用的登录 shell。
// 优先使用用户默认 shell（$SHELL），再补齐 zsh、bash、sh、fish 等常见 shell。
func platformShells() []shellSpec {
	specs := make([]shellSpec, 0, 4)
	seen := make(map[string]struct{}, 4)
	add := func(path string) {
		if path == "" {
			return
		}
		resolved, err := exec.LookPath(path)
		if err != nil {
			return
		}
		if _, exists := seen[resolved]; exists {
			return
		}
		seen[resolved] = struct{}{}
		name := filepath.Base(resolved)
		specs = append(specs, shellSpec{
			ID:   name,
			Name: name,
			Path: resolved,
			// 以登录 shell 启动，确保读取 /etc/profile 与用户 profile 配置。
			Args: []string{"-l"},
		})
	}
	add(os.Getenv("SHELL"))
	for _, candidate := range []string{"/bin/zsh", "/bin/bash", "/bin/sh", "/usr/bin/fish"} {
		add(candidate)
	}
	return specs
}
