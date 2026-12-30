package windterm

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/pbkdf2"
	"golang.org/x/crypto/sha3"
)

// encryptForTest 用与 DecryptAutoLogin 相同的算法加密测试样本。
func encryptForTest(t *testing.T, plain []byte, fingerprint, masterPassword string) []byte {
	t.Helper()
	derived := pbkdf2.Key(
		[]byte(masterPassword),
		[]byte(fingerprint),
		windtermPBKDF2Iterations,
		windtermDerivedKeySize,
		sha3.New512,
	)
	block, err := aes.NewCipher(derived[:windtermAESKeySize])
	if err != nil {
		t.Fatalf("aes.NewCipher: %v", err)
	}
	padding := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(padding)}, padding)...)
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, derived[windtermAESKeySize:windtermDerivedKeySize]).CryptBlocks(out, padded)
	return out
}

func TestDecryptAutoLoginRoundTrip(t *testing.T) {
	fingerprint := "demo-fingerprint-123"
	payload := []byte(`{"username":"root","password":"p@ssw0rd"}`)

	cases := []struct {
		name       string
		masterPass string
		encode     func([]byte) string
	}{
		{"no-master-password", "", base64.StdEncoding.EncodeToString},
		{"with-master-password", "master-secret", base64.StdEncoding.EncodeToString},
		{"hex-encoded", "master-secret", hex.EncodeToString},
		{"raw-base64", "", func(raw []byte) string {
			return base64.RawStdEncoding.EncodeToString(raw)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cipherText := tc.encode(encryptForTest(t, payload, fingerprint, tc.masterPass))
			plain, err := DecryptAutoLogin(cipherText, fingerprint, tc.masterPass)
			if err != nil {
				t.Fatalf("DecryptAutoLogin: %v", err)
			}
			user, pass := ParseAutoLoginPlain(plain)
			if pass != "p@ssw0rd" {
				t.Fatalf("password = %q, want p@ssw0rd", pass)
			}
			if tc.name != "with-master-password" && user != "root" {
				t.Fatalf("username = %q, want root", user)
			}
		})
	}
}

func TestDecryptAutoLoginFailures(t *testing.T) {
	fingerprint := "demo-fingerprint-123"
	cipherText := base64.StdEncoding.EncodeToString(
		encryptForTest(t, []byte("secret"), fingerprint, "right-master"),
	)

	if _, err := DecryptAutoLogin(cipherText, fingerprint, "wrong-master"); !errors.Is(err, ErrWindTermDecrypt) {
		t.Fatalf("wrong password error = %v, want ErrWindTermDecrypt", err)
	}
	if _, err := DecryptAutoLogin("not-base64-not-hex", fingerprint, "right-master"); !errors.Is(err, ErrWindTermDecrypt) {
		t.Fatalf("corrupted ciphertext error = %v, want ErrWindTermDecrypt", err)
	}
	if _, err := DecryptAutoLogin(cipherText, "", "right-master"); !errors.Is(err, ErrWindTermDecrypt) {
		t.Fatalf("missing fingerprint error = %v, want ErrWindTermDecrypt", err)
	}
	if _, err := DecryptAutoLogin("", fingerprint, "right-master"); !errors.Is(err, ErrWindTermDecrypt) {
		t.Fatalf("empty ciphertext error = %v, want ErrWindTermDecrypt", err)
	}
	// 密文长度不是块大小的倍数。
	badLength := base64.StdEncoding.EncodeToString([]byte("short"))
	if _, err := DecryptAutoLogin(badLength, fingerprint, "right-master"); !errors.Is(err, ErrWindTermDecrypt) {
		t.Fatalf("bad length error = %v, want ErrWindTermDecrypt", err)
	}
}

func TestParseAutoLoginPlainVariants(t *testing.T) {
	cases := []struct {
		name     string
		plain    string
		wantUser string
		wantPass string
	}{
		{"json", `{"username":"ops","password":"secret"}`, "ops", "secret"},
		{"json-short-keys", `{"user":"ops","pwd":"secret"}`, "ops", "secret"},
		{"windterm-real-format", `{"session.user":"root","Password":"secret","PasswordEnabled":true,"uuidSalt":"x"}`, "root", "secret"},
		{"windterm-password-disabled", `{"session.user":"root","Password":"secret","PasswordEnabled":false}`, "root", ""},
		{"windterm-password-enabled-string", `{"session.user":"root","Password":"secret","PasswordEnabled":"true"}`, "root", "secret"},
		{"single-line-password", "only-pass", "", "only-pass"},
		{"two-lines", "ops\r\nsecret-line", "ops", "secret-line"},
		{"key-value", "username=ops\npassword=secret", "ops", "secret"},
		{"with-trailing-nul", "secret\x00", "", "secret"},
		{"empty", "   \n\t", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			user, pass := ParseAutoLoginPlain([]byte(tc.plain))
			if user != tc.wantUser || pass != tc.wantPass {
				t.Fatalf("ParseAutoLoginPlain(%q) = (%q, %q), want (%q, %q)",
					tc.plain, user, pass, tc.wantUser, tc.wantPass)
			}
		})
	}
}

func TestReadFingerprint(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "user.config")
	if err := os.WriteFile(jsonPath, []byte(`{"application":{"fingerprint":"fp-json"}}`), 0o600); err != nil {
		t.Fatalf("write json config: %v", err)
	}
	if got, ok := ReadFingerprint(jsonPath); !ok || got != "fp-json" {
		t.Fatalf("ReadFingerprint(json) = (%q, %v)", got, ok)
	}

	flatPath := filepath.Join(dir, "flat.config")
	if err := os.WriteFile(flatPath, []byte("application.name = WindTerm\napplication.fingerprint = fp-flat\n"), 0o600); err != nil {
		t.Fatalf("write flat config: %v", err)
	}
	if got, ok := ReadFingerprint(flatPath); !ok || got != "fp-flat" {
		t.Fatalf("ReadFingerprint(flat) = (%q, %v)", got, ok)
	}

	if got, ok := ReadFingerprint(filepath.Join(dir, "missing.config")); ok || got != "" {
		t.Fatalf("ReadFingerprint(missing) = (%q, %v)", got, ok)
	}
}
