// Package store 提供主机配置的本地持久化实现。
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/juper-ur/Cove/internal/domain"
)

const (
	appDirName       = "cove"
	legacyAppDirName = "ssh-terminal"
	profilesFile     = "profiles.json"
	knownHostsFile   = "known_hosts"
	filePermissions  = 0o600
	dirPermissions   = 0o700
)

// ConfigDir 返回当前用户的配置目录，并在必要时创建。
// 首次以 Cove 名称启动时，若新目录不存在而旧版 ssh-terminal 目录存在，
// 会整体重命名迁移，保留原有主机配置、known_hosts 与 vault.db。
func ConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("获取用户配置目录失败: %w", err)
	}
	dir := filepath.Join(base, appDirName)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		legacyDir := filepath.Join(base, legacyAppDirName)
		if _, legacyErr := os.Stat(legacyDir); legacyErr == nil {
			// 同卷重命名为原子操作；失败时继续创建新目录，不阻塞应用启动。
			_ = os.Rename(legacyDir, dir)
		}
	}
	if err := os.MkdirAll(dir, dirPermissions); err != nil {
		return "", fmt.Errorf("创建应用配置目录失败: %w", err)
	}
	return dir, nil
}

// KnownHostsPath 返回 known_hosts 文件路径，不存在时创建空文件。
func KnownHostsPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, knownHostsFile)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(path, nil, filePermissions); err != nil {
			return "", fmt.Errorf("创建 known_hosts 失败: %w", err)
		}
	} else if err != nil {
		return "", fmt.Errorf("检查 known_hosts 失败: %w", err)
	}
	return path, nil
}

// JSONProfileRepository 以 JSON 文件保存主机配置，使用互斥锁保证并发安全。
type JSONProfileRepository struct {
	mu   sync.Mutex
	path string
}

// NewJSONProfileRepository 创建基于用户配置目录的仓库。
func NewJSONProfileRepository() (*JSONProfileRepository, error) {
	dir, err := ConfigDir()
	if err != nil {
		return nil, err
	}
	return &JSONProfileRepository{path: filepath.Join(dir, profilesFile)}, nil
}

// NewJSONProfileRepositoryAt 使用指定路径创建仓库，主要用于单元测试。
func NewJSONProfileRepositoryAt(path string) *JSONProfileRepository {
	return &JSONProfileRepository{path: path}
}

// List 返回按名称排序的主机配置列表。
func (r *JSONProfileRepository) List() ([]domain.HostProfile, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	items, err := r.readLocked()
	if err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].Name < items[j].Name
	})
	return items, nil
}

// Save 新增或更新主机配置，使用临时文件加原子重命名以避免半写入损坏。
func (r *JSONProfileRepository) Save(profile *domain.HostProfile) (*domain.HostProfile, error) {
	if err := profile.Validate(); err != nil {
		return nil, fmt.Errorf("校验主机配置失败: %w", err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	items, err := r.readLocked()
	if err != nil {
		return nil, err
	}

	if profile.ID == "" {
		id, err := newID()
		if err != nil {
			return nil, err
		}
		profile.ID = id
		profile.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	profile.Name = normalizeName(profile.Name, profile.Host)
	profile.Group = normalizeGroup(profile.Group)

	replaced := false
	for i := range items {
		if items[i].ID == profile.ID {
			items[i] = *profile
			replaced = true
			break
		}
	}
	if !replaced {
		items = append(items, *profile)
	}

	if err := r.writeLocked(items); err != nil {
		return nil, err
	}
	return profile, nil
}

// Delete 按 ID 删除主机配置；ID 不存在时返回 ErrProfileNotFound。
func (r *JSONProfileRepository) Delete(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	items, err := r.readLocked()
	if err != nil {
		return err
	}
	remaining := make([]domain.HostProfile, 0, len(items))
	for i := range items {
		if items[i].ID != id {
			remaining = append(remaining, items[i])
		}
	}
	if len(remaining) == len(items) {
		return domain.ErrProfileNotFound
	}
	return r.writeLocked(remaining)
}

// readLocked 读取并解析配置文件，调用方必须持有 mu。
// 文件不存在视作空列表，属于首次运行的正常状态。
func (r *JSONProfileRepository) readLocked() ([]domain.HostProfile, error) {
	//nolint:gosec // 路径由用户配置目录与固定文件名构造，不接受外部输入
	data, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return []domain.HostProfile{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取主机配置失败: %w", err)
	}
	if len(data) == 0 {
		return []domain.HostProfile{}, nil
	}
	var items []domain.HostProfile
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, fmt.Errorf("解析主机配置失败: %w", err)
	}
	return items, nil
}

// writeLocked 原子写入配置文件，调用方必须持有 mu。
// 先落盘到同目录临时文件再重命名，保证断电或崩溃时原文件不被破坏。
func (r *JSONProfileRepository) writeLocked(items []domain.HostProfile) error {
	if items == nil {
		items = []domain.HostProfile{}
	}
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化主机配置失败: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(r.path), ".profiles-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时配置文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入临时配置文件失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("同步临时配置文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时配置文件失败: %w", err)
	}
	if err := os.Rename(tmpName, r.path); err != nil {
		return fmt.Errorf("替换主机配置文件失败: %w", err)
	}
	return nil
}

func normalizeName(name, host string) string {
	if name != "" {
		return name
	}
	return host
}

// normalizeGroup 规范化文件夹路径：反斜杠转正斜杠，并去除首尾与重复分隔符。
func normalizeGroup(group string) string {
	parts := strings.Split(strings.ReplaceAll(group, "\\", "/"), "/")
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			cleaned = append(cleaned, part)
		}
	}
	return strings.Join(cleaned, "/")
}

func newID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成主机 ID 失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
