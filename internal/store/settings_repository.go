package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/juper-ur/Cove/internal/domain"
)

const settingsFile = "settings.json"

// JSONSettingsRepository 把界面偏好设置保存为配置目录下的 settings.json。
// 文件可手工编辑，加载时自动补齐缺失字段并收敛非法数值。
type JSONSettingsRepository struct {
	mu   sync.Mutex
	path string
}

// NewJSONSettingsRepository 创建基于用户配置目录的设置仓库。
func NewJSONSettingsRepository() (*JSONSettingsRepository, error) {
	dir, err := ConfigDir()
	if err != nil {
		return nil, err
	}
	return &JSONSettingsRepository{path: filepath.Join(dir, settingsFile)}, nil
}

// NewJSONSettingsRepositoryAt 使用指定路径创建仓库，主要用于单元测试。
func NewJSONSettingsRepositoryAt(path string) *JSONSettingsRepository {
	return &JSONSettingsRepository{path: path}
}

// Path 返回设置文件的完整路径。
func (r *JSONSettingsRepository) Path() string {
	return r.path
}

// Load 读取设置；文件不存在时返回默认设置并生成默认配置文件。
func (r *JSONSettingsRepository) Load() (domain.AppSettings, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	settings := domain.DefaultAppSettings()
	//nolint:gosec // 路径来自应用配置目录固定文件名，不接受外部输入
	data, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		// 首次运行时落盘默认配置，便于用户直接查看和手工编辑 settings.json；
		// 写盘失败不阻塞启动，仍返回默认设置。
		_ = r.writeLocked(settings.Normalized())
		return settings.Normalized(), nil
	}
	if err != nil {
		return domain.AppSettings{}, fmt.Errorf("读取设置文件失败: %w", err)
	}
	if len(data) > 0 {
		// 先以默认值初始化再解析，缺失字段保持默认，显式 false/0 可正确覆盖。
		if err := json.Unmarshal(data, &settings); err != nil {
			return domain.AppSettings{}, fmt.Errorf("解析设置文件失败（%s）: %w", r.path, err)
		}
	}
	return settings.Normalized(), nil
}

// Save 规范化并原子写入设置文件，返回实际生效的设置。
func (r *JSONSettingsRepository) Save(settings domain.AppSettings) (domain.AppSettings, error) {
	normalized := settings.Normalized()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writeLocked(normalized); err != nil {
		return domain.AppSettings{}, err
	}
	return normalized, nil
}

// writeLocked 原子写入设置文件，调用方必须持有 mu。
func (r *JSONSettingsRepository) writeLocked(settings domain.AppSettings) error {
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化设置文件失败: %w", err)
	}
	// JSON 末尾补换行，便于手工编辑。
	data = append(data, '\n')

	if err := os.MkdirAll(filepath.Dir(r.path), dirPermissions); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(r.path), ".settings-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时设置文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入临时设置文件失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("同步临时设置文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时设置文件失败: %w", err)
	}
	if err := os.Rename(tmpName, r.path); err != nil {
		return fmt.Errorf("替换设置文件失败: %w", err)
	}
	return nil
}
