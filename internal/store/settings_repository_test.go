package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juper-ur/Cove/internal/domain"
)

func TestJSONSettingsRepository_DefaultsWhenMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	repo := NewJSONSettingsRepositoryAt(path)
	got, err := repo.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != domain.DefaultAppSettings() {
		t.Fatalf("Load defaults = %+v, want %+v", got, domain.DefaultAppSettings())
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("Load should create default settings file: %v", err)
	}
}

func TestJSONSettingsRepository_SaveAndLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	repo := NewJSONSettingsRepositoryAt(path)
	want := domain.AppSettings{
		Theme:             "dracula",
		FontSize:          16,
		Scrollback:        12000,
		CursorBlink:       false,
		SidebarWidth:      320,
		SidebarCollapsed:  true,
		SkipUpdateVersion: "0.3.0",
	}
	saved, err := repo.Save(want)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved != want {
		t.Fatalf("Save returned %+v, want %+v", saved, want)
	}
	//nolint:gosec // 路径来自 t.TempDir
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings file: %v", err)
	}
	if !strings.Contains(string(raw), `"sidebarCollapsed": true`) {
		t.Fatalf("settings file missing expected field:\n%s", raw)
	}
	got, err := repo.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != want {
		t.Fatalf("Load = %+v, want %+v", got, want)
	}
}

func TestJSONSettingsRepository_PartialFileKeepsDefaultsAndClamps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	// 手工编辑只保留部分字段，并写入越界数值。
	//nolint:gosec // 路径来自 t.TempDir
	if err := os.WriteFile(path, []byte(`{"theme":"nord","fontSize":99,"sidebarWidth":10}`), 0o600); err != nil {
		t.Fatalf("write partial settings: %v", err)
	}
	repo := NewJSONSettingsRepositoryAt(path)
	got, err := repo.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := domain.AppSettings{
		Theme:        "nord",
		FontSize:     domain.MaxFontSize,
		Scrollback:   domain.DefaultAppSettings().Scrollback,
		CursorBlink:  true,
		SidebarWidth: domain.MinSidebarWidth,
	}
	if got != want {
		t.Fatalf("Load partial = %+v, want %+v", got, want)
	}
}

func TestJSONSettingsRepository_InvalidJSONReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	//nolint:gosec // 路径来自 t.TempDir
	if err := os.WriteFile(path, []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("write invalid settings: %v", err)
	}
	if _, err := NewJSONSettingsRepositoryAt(path).Load(); err == nil {
		t.Fatal("expected error for invalid JSON settings file")
	}
}
