//go:build windows

package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juper-ur/Cove/internal/domain"
)

func TestDPCredentialStore_RoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	s := NewDPCredentialStoreAt(path)
	if s.Has("p1") {
		t.Fatal("expected no credentials initially")
	}

	want := domain.Credential{Password: "s3cr3t-pass", PrivateKeyPassphrase: "key-pass"}
	if err := s.Save("p1", want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := s.Load("p1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Password != want.Password || got.PrivateKeyPassphrase != want.PrivateKeyPassphrase {
		t.Fatalf("credential mismatch: %+v", got)
	}

	//nolint:gosec // 路径来自 t.TempDir，仅用于验证密文不泄露明文
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read credentials file: %v", err)
	}
	if strings.Contains(string(raw), want.Password) {
		t.Fatal("plaintext password leaked into credentials file")
	}

	if err := s.Save("p1", domain.Credential{}); err != nil {
		t.Fatalf("Save empty: %v", err)
	}
	if _, err := s.Load("p1"); !errors.Is(err, domain.ErrCredentialNotFound) {
		t.Fatalf("expected ErrCredentialNotFound after clear, got %v", err)
	}
}

func TestDPAPIUnprotectLegacyEntropy(t *testing.T) {
	plain := []byte(`{"password":"legacy-secret"}`)
	cipher, err := dpapiProtectWithEntropy(plain, dpapiEntropyFor(legacyDpapiEntropyTag, "p1"))
	if err != nil {
		t.Fatalf("protect legacy: %v", err)
	}
	got, err := dpapiUnprotect(cipher, "p1")
	if err != nil {
		t.Fatalf("unprotect legacy: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("legacy plaintext = %q, want %q", got, plain)
	}
}

func TestDPCredentialStore_EntropyBoundToProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	s := NewDPCredentialStoreAt(path)
	if err := s.Save("p1", domain.Credential{Password: "secret"}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// 把 p1 的密文复制到 p2：附加熵包含 profileID，因此必须解密失败。
	//nolint:gosec // 路径来自 t.TempDir
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var stored encryptedCredentials
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	stored.Entries["p2"] = stored.Entries["p1"]
	if err := s.writeLocked(stored.Entries); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := s.Load("p2"); err == nil {
		t.Fatal("expected DPAPI decryption failure when profile ID differs")
	}
	if err := s.Delete("p2"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if s.Has("p2") {
		t.Fatal("expected deleted credential to be absent")
	}
}
