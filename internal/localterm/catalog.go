// Package localterm 提供基于伪终端（Windows ConPTY / Unix PTY）的本地 shell 会话。
package localterm

import "github.com/juper-ur/Cove/internal/domain"

// shellSpec 描述一种可启动的本机 shell，路径与参数不暴露给前端。
type shellSpec struct {
	ID   string
	Name string
	Path string
	Args []string
}

// availableSpecs 返回当前平台实际可用的 shell 列表，按推荐程度排序。
func availableSpecs() []shellSpec {
	return platformShells()
}

// findSpec 按 ID 查找可用 shell，确保只启动白名单内且真实存在的可执行文件。
func findSpec(id string) (shellSpec, bool) {
	for _, spec := range availableSpecs() {
		if spec.ID == id {
			return spec, true
		}
	}
	return shellSpec{}, false
}

// toShells 把内部规格转换为面向前端的安全 DTO。
func toShells(specs []shellSpec) []domain.LocalShell {
	shells := make([]domain.LocalShell, 0, len(specs))
	for _, spec := range specs {
		shells = append(shells, domain.LocalShell{ID: spec.ID, Name: spec.Name})
	}
	return shells
}
