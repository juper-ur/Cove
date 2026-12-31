package security

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juper-ur/Cove/internal/domain"
)

type memoryKeys struct {
	values map[string]string
}

func (m *memoryKeys) Load(service, account string) (string, error) {
	if m.values == nil {
		return "", ErrKeyNotFound
	}
	value, ok := m.values[service+"/"+account]
	if !ok {
		return "", ErrKeyNotFound
	}
	return value, nil
}

func (m *memoryKeys) Save(service, account, value string) error {
	if m.values == nil {
		m.values = map[string]string{}
	}
	m.values[service+"/"+account] = value
	return nil
}

func newTestVault(t *testing.T, keys KeyProvider) (vault *Vault, dbPath string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vault.db")
	vault, err := OpenVault(path, keys)
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	return vault, path
}

func TestVaultSaveLoadDelete(t *testing.T) {
	keys := &memoryKeys{}
	vault, dbPath := newTestVault(t, keys)

	cred := domain.Credential{Password: "s3cret-pass", PrivateKeyPassphrase: "key-pass"}
	if err := vault.Save("host-1", cred); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !vault.Has("host-1") {
		t.Fatal("expected Has to be true")
	}
	got, err := vault.Load("host-1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != cred {
		t.Fatalf("Load = %+v, want %+v", got, cred)
	}

	// 落盘文件中不得出现明文口令。
	//nolint:gosec // 测试读取自己创建的临时数据库文件
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), "s3cret-pass") || strings.Contains(string(raw), "key-pass") {
		t.Fatal("plaintext credential leaked into vault file")
	}

	if err := vault.Delete("host-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := vault.Load("host-1"); err != domain.ErrCredentialNotFound {
		t.Fatalf("Load after delete = %v, want ErrCredentialNotFound", err)
	}
}

func TestVaultEmptyCredentialDeletes(t *testing.T) {
	vault, _ := newTestVault(t, &memoryKeys{})
	if err := vault.Save("h", domain.Credential{Password: "p"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := vault.Save("h", domain.Credential{}); err != nil {
		t.Fatalf("Save empty: %v", err)
	}
	if vault.Has("h") {
		t.Fatal("empty credential should delete existing entry")
	}
}

func TestVaultScopeBinding(t *testing.T) {
	keys := &memoryKeys{}
	vault, _ := newTestVault(t, keys)
	if err := vault.Save("host-a", domain.Credential{Password: "p"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	var sealed string
	if err := vault.db.QueryRow(`SELECT ciphertext FROM credentials WHERE scope = ?`, "host-a").Scan(&sealed); err != nil {
		t.Fatalf("query sealed: %v", err)
	}
	// 把 host-a 的密文挪到 host-b，AAD 不匹配必须解密失败。
	if _, err := vault.db.Exec(
		`INSERT INTO credentials (scope, ciphertext, updated_at) VALUES (?, ?, ?)`,
		"host-b", sealed, "2026-01-01T00:00:00Z",
	); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := vault.Load("host-b"); err == nil {
		t.Fatal("expected scope mismatch to fail decryption")
	}
}

func TestVaultReopensWithSameKey(t *testing.T) {
	keys := &memoryKeys{}
	path := filepath.Join(t.TempDir(), "vault.db")
	first, err := OpenVault(path, keys)
	if err != nil {
		t.Fatalf("open first: %v", err)
	}
	if err := first.Save("h", domain.Credential{Password: "p"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	second, err := OpenVault(path, keys)
	if err != nil {
		t.Fatalf("open second: %v", err)
	}
	defer func() { _ = second.Close() }()
	cred, err := second.Load("h")
	if err != nil || cred.Password != "p" {
		t.Fatalf("Load after reopen = %+v, %v", cred, err)
	}
}

func TestVaultMigratesLegacyKeyringEntry(t *testing.T) {
	dek := strings.Repeat("ab", dekSize)
	keys := &memoryKeys{values: map[string]string{
		legacyKeyringService + "/" + keyringAccount: dek,
	}}
	_, dbPath := newTestVault(t, keys)
	if keys.values[keyringService+"/"+keyringAccount] != dek {
		t.Fatal("expected legacy DEK to be copied to new keyring service")
	}
	// 旧钥匙串条目保留作为备份，不影响新服务名重新打开同一保险库。
	reopened, err := OpenVault(dbPath, keys)
	if err != nil {
		t.Fatalf("reopen with migrated key: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	if got := hex.EncodeToString(reopened.dek); got != dek {
		t.Fatalf("reopened DEK = %s, want %s", got, dek)
	}
}
