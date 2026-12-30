package windterm

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSessionsLenient(t *testing.T) {
	sample := `{
		"uuid-1": {
			"id": "uuid-1",
			"name": "prod-web",
			"type": "session",
			"unknownField": {"nested": [1, 2, 3]},
			"group": "生产/Web",
			"session": {
				"host": "10.0.0.1",
				"port": "2222",
				"userName": "root",
				"identityfilePath": "/home/root/.ssh/id_ed25519",
				"autoLogin": "cipher-text",
				"extra": true
			}
		},
		"uuid-folder": {
			"name": "server-group",
			"type": "folder"
		},
		"uuid-broken": {
			"name": "no-host",
			"session": {"userName": "ops"}
		},
		"uuid-2": {
			"name": "db",
			"session": {"host": "10.0.0.2", "username": "ops"}
		},
		"uuid-bad-port": {
			"session": {"host": "10.0.0.3", "port": 70000, "username": "ops"}
		}
	}`
	result, err := ParseSessions([]byte(sample))
	if err != nil {
		t.Fatalf("ParseSessions: %v", err)
	}
	if len(result.Sessions) != 2 {
		t.Fatalf("sessions = %d, want 2", len(result.Sessions))
	}
	first := result.Sessions[0]
	if first.Session.ID != "uuid-1" || first.Session.Port != 2222 || first.Session.Username != "root" {
		t.Fatalf("unexpected first session: %+v", first.Session)
	}
	if first.Session.Group != "生产/Web" || !first.Session.HasAutoLogin || first.AutoLogin != "cipher-text" {
		t.Fatalf("unexpected group/autoLogin: %+v", first)
	}
	if first.Session.IdentityFile != "/home/root/.ssh/id_ed25519" {
		t.Fatalf("identity file = %q", first.Session.IdentityFile)
	}
	second := result.Sessions[1]
	if second.Session.Port != 22 || second.Session.HasAutoLogin || second.Session.Name != "db" {
		t.Fatalf("unexpected second session: %+v", second.Session)
	}
	if len(result.Failures) != 2 {
		t.Fatalf("failures = %d, want 2: %+v", len(result.Failures), result.Failures)
	}
}

func TestParseSessionsNestedAndArray(t *testing.T) {
	nested := `{"sessions": {"a": {"session": {"host": "h1", "userName": "u"}}}}`
	result, err := ParseSessions([]byte(nested))
	if err != nil || len(result.Sessions) != 1 || result.Sessions[0].Session.Host != "h1" {
		t.Fatalf("nested parse = %+v, err=%v", result, err)
	}
	array := `[{"id": "x", "name": "x", "session": {"host": "h2", "userName": "u"}}]`
	result, err = ParseSessions([]byte(array))
	if err != nil || len(result.Sessions) != 1 || result.Sessions[0].Session.ID != "x" {
		t.Fatalf("array parse = %+v, err=%v", result, err)
	}
	if _, err := ParseSessions([]byte("{broken")); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
	if _, err := ParseSessions([]byte("   ")); err == nil {
		t.Fatal("expected error for empty input")
	}
}

func TestParseSessionsFileMissing(t *testing.T) {
	if _, err := ParseSessionsFile(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestLocateVariants(t *testing.T) {
	installDir := t.TempDir()
	sessionsRel := filepath.Join(".wind", "profiles", "default.v10", "terminal", "user.sessions")
	writeFile(t, filepath.Join(installDir, sessionsRel), `{}`)
	writeFile(t, filepath.Join(installDir, ".wind", "profiles", "default.v10", "user.config"), `{}`)

	windDir := filepath.Join(installDir, ".wind")
	profilesDir := filepath.Join(windDir, "profiles")
	cases := []string{installDir, windDir, profilesDir}
	for _, folder := range cases {
		layout, err := Locate(folder)
		if err != nil {
			t.Fatalf("Locate(%s): %v", folder, err)
		}
		if layout.SessionsFile != filepath.Join(installDir, sessionsRel) {
			t.Fatalf("Locate(%s) sessions = %s", folder, layout.SessionsFile)
		}
		if layout.ConfigFile == "" || filepath.Base(layout.ConfigFile) != "user.config" {
			t.Fatalf("Locate(%s) config = %s", folder, layout.ConfigFile)
		}
	}
}

func TestLocateVersionGlob(t *testing.T) {
	dir := t.TempDir()
	expected := filepath.Join(dir, ".wind", "profiles", "default.v9", "terminal", "user.sessions")
	writeFile(t, expected, `{}`)
	layout, err := Locate(dir)
	if err != nil {
		t.Fatalf("Locate: %v", err)
	}
	if layout.SessionsFile != expected {
		t.Fatalf("sessions = %s, want %s", layout.SessionsFile, expected)
	}
}

func TestLocateErrors(t *testing.T) {
	if _, err := Locate(""); err == nil {
		t.Fatal("expected error for empty folder")
	}
	if _, err := Locate(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected error for missing folder")
	}
	file := filepath.Join(t.TempDir(), "file.txt")
	writeFile(t, file, "x")
	if _, err := Locate(file); err == nil {
		t.Fatal("expected error for file path")
	}
	_, err := Locate(t.TempDir())
	if !errors.Is(err, ErrWindTermNotFound) {
		t.Fatalf("err = %v, want ErrWindTermNotFound", err)
	}
	if !strings.Contains(err.Error(), "已尝试") {
		t.Fatalf("error should list tried paths: %v", err)
	}
}
