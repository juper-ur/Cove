//go:build windows

package store

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/juper-ur/Cove/internal/domain"
)

const (
	credentialsFile       = "credentials.json"
	dpapiEntropyTag       = "cove-credentials-v1:"
	legacyDpapiEntropyTag = "ssh-terminal-credentials-v1:"
	dpapiEntropyLimit     = 256
)

type encryptedCredentials struct {
	Entries map[string]string `json:"entries"`
}

// DPCredentialStore 使用 Windows DPAPI 加密保存口令与私钥口令。
// 密文与当前 Windows 用户及本机绑定，并混入 profileID 作为附加熵，
// 因此复制到其他用户、其他机器或绑定到其他主机都无法解密。
type DPCredentialStore struct {
	mu   sync.Mutex
	path string
}

// NewDPCredentialStore 创建基于用户配置目录的加密凭据仓库。
func NewDPCredentialStore() (*DPCredentialStore, error) {
	dir, err := ConfigDir()
	if err != nil {
		return nil, err
	}
	return &DPCredentialStore{path: filepath.Join(dir, credentialsFile)}, nil
}

// NewDPCredentialStoreAt 使用指定路径创建仓库，主要用于单元测试。
func NewDPCredentialStoreAt(path string) *DPCredentialStore {
	return &DPCredentialStore{path: path}
}

// Save 加密保存指定主机的凭据；两个口令均为空时删除既有条目。
func (s *DPCredentialStore) Save(profileID string, cred domain.Credential) error {
	if profileID == "" {
		return errors.New("主机 ID 不能为空")
	}
	if cred.Password == "" && cred.PrivateKeyPassphrase == "" {
		return s.Delete(profileID)
	}
	plain, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("序列化凭据失败: %w", err)
	}
	cipher, err := dpapiProtect(plain, profileID)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.readLocked()
	if err != nil {
		return err
	}
	entries[profileID] = base64.StdEncoding.EncodeToString(cipher)
	return s.writeLocked(entries)
}

// Load 解密读取指定主机的凭据；不存在时返回 ErrCredentialNotFound。
func (s *DPCredentialStore) Load(profileID string) (domain.Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.readLocked()
	if err != nil {
		return domain.Credential{}, err
	}
	encoded, ok := entries[profileID]
	if !ok || encoded == "" {
		return domain.Credential{}, domain.ErrCredentialNotFound
	}
	cipher, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return domain.Credential{}, fmt.Errorf("解码凭据失败: %w", err)
	}
	plain, err := dpapiUnprotect(cipher, profileID)
	if err != nil {
		return domain.Credential{}, err
	}
	var cred domain.Credential
	if err := json.Unmarshal(plain, &cred); err != nil {
		return domain.Credential{}, fmt.Errorf("解析凭据失败: %w", err)
	}
	return cred, nil
}

// Has 判断指定主机是否存有可解密的凭据。
func (s *DPCredentialStore) Has(profileID string) bool {
	_, err := s.Load(profileID)
	return err == nil
}

// Delete 移除指定主机的加密凭据；条目不存在时静默返回。
func (s *DPCredentialStore) Delete(profileID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.readLocked()
	if err != nil {
		return err
	}
	if _, ok := entries[profileID]; !ok {
		return nil
	}
	delete(entries, profileID)
	return s.writeLocked(entries)
}

func (s *DPCredentialStore) readLocked() (map[string]string, error) {
	//nolint:gosec // 路径由用户配置目录与固定文件名构造，不接受外部输入
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取加密凭据文件失败: %w", err)
	}
	if len(data) == 0 {
		return map[string]string{}, nil
	}
	var stored encryptedCredentials
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("解析加密凭据文件失败: %w", err)
	}
	if stored.Entries == nil {
		stored.Entries = map[string]string{}
	}
	return stored.Entries, nil
}

func (s *DPCredentialStore) writeLocked(entries map[string]string) error {
	data, err := json.MarshalIndent(encryptedCredentials{Entries: entries}, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化加密凭据文件失败: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".credentials-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时凭据文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入临时凭据文件失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("同步临时凭据文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时凭据文件失败: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("替换加密凭据文件失败: %w", err)
	}
	return nil
}

// dpapiEntropy 按主机 ID 构造附加熵，防止密文被挪用到其他主机条目。
func dpapiEntropyFor(tag, profileID string) []byte {
	entropy := tag + profileID
	if len(entropy) > dpapiEntropyLimit {
		entropy = entropy[:dpapiEntropyLimit]
	}
	return []byte(entropy)
}

func dpapiEntropy(profileID string) []byte {
	return dpapiEntropyFor(dpapiEntropyTag, profileID)
}

func dpapiProtect(plain []byte, profileID string) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("待加密凭据为空")
	}
	return dpapiProtectWithEntropy(plain, dpapiEntropy(profileID))
}

func dpapiProtectWithEntropy(plain, entropy []byte) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(plain)), Data: &plain[0]}
	ent := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, &ent, 0, nil, 0, &out); err != nil {
		return nil, fmt.Errorf("DPAPI 加密失败: %w", err)
	}
	defer func() { _, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data))) }()
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

func dpapiUnprotect(cipher []byte, profileID string) ([]byte, error) {
	if len(cipher) == 0 {
		return nil, errors.New("待解密凭据为空")
	}
	plain, err := dpapiUnprotectWithEntropy(cipher, dpapiEntropy(profileID))
	if err == nil {
		return plain, nil
	}
	// 兼容旧版熵标签加密的历史密文。
	legacy, legacyErr := dpapiUnprotectWithEntropy(cipher, dpapiEntropyFor(legacyDpapiEntropyTag, profileID))
	if legacyErr == nil {
		return legacy, nil
	}
	return nil, err
}

func dpapiUnprotectWithEntropy(cipher, entropy []byte) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(cipher)), Data: &cipher[0]}
	ent := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, &ent, 0, nil, 0, &out); err != nil {
		return nil, fmt.Errorf("DPAPI 解密失败（可能已更换 Windows 用户或机器）: %w", err)
	}
	defer func() { _, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data))) }()
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
