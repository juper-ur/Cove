//go:build !windows

package store

import (
	"errors"

	"github.com/juper-ur/Cove/internal/domain"
)

// ErrPlatformFallbackUnsupported 表示当前平台没有本地 DPAPI 回退存储。
var ErrPlatformFallbackUnsupported = errors.New("当前平台不支持 DPAPI 凭据回退存储，请确认系统钥匙串可用")

// NewDPCredentialStore 在非 Windows 平台不可用：
// macOS 使用 Keychain、Linux 使用 Secret Service，均由凭据保险库直接访问。
func NewDPCredentialStore() (domain.CredentialStore, error) {
	return nil, ErrPlatformFallbackUnsupported
}

// MigrateLegacyCredentials 在非 Windows 平台没有旧版 DPAPI 凭据文件需要迁移。
func MigrateLegacyCredentials(_ domain.CredentialStore) (int, error) {
	return 0, nil
}
