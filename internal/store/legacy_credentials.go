//go:build windows

package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/juper-ur/Cove/internal/domain"
)

// MigrateLegacyCredentials 将旧版 DPAPI 凭据文件迁移到新的凭据存储。
// 全部条目迁移成功后把旧文件重命名为 credentials.json.migrated 作为备份；
// 中途失败则保留旧文件，已迁移条目下次重试会幂等覆盖。
func MigrateLegacyCredentials(target domain.CredentialStore) (int, error) {
	if target == nil {
		return 0, errors.New("迁移目标存储为空")
	}
	dir, err := ConfigDir()
	if err != nil {
		return 0, err
	}
	legacyPath := filepath.Join(dir, credentialsFile)
	//nolint:gosec // 路径来自应用配置目录固定文件名
	data, err := os.ReadFile(legacyPath)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("读取旧凭据文件失败: %w", err)
	}
	if len(data) == 0 {
		return 0, nil
	}
	var stored encryptedCredentials
	if err := json.Unmarshal(data, &stored); err != nil {
		return 0, fmt.Errorf("解析旧凭据文件失败: %w", err)
	}
	legacy := NewDPCredentialStoreAt(legacyPath)
	migrated := 0
	for id := range stored.Entries {
		cred, loadErr := legacy.Load(id)
		if loadErr != nil {
			// 旧条目可能属于其他 Windows 用户或已损坏，跳过并继续迁移其余条目。
			continue
		}
		if saveErr := target.Save(id, cred); saveErr != nil {
			return migrated, fmt.Errorf("迁移主机 %s 凭据失败: %w", id, saveErr)
		}
		migrated++
	}
	if err := os.Rename(legacyPath, legacyPath+".migrated"); err != nil {
		return migrated, fmt.Errorf("备份旧凭据文件失败: %w", err)
	}
	return migrated, nil
}
