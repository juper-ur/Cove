package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/juper-ur/Cove/internal/domain"
)

func TestJSONProfileRepository_CRUD(t *testing.T) {
	repo := NewJSONProfileRepositoryAt(filepath.Join(t.TempDir(), "profiles.json"))

	profile, err := repo.Save(&domain.HostProfile{
		Name:       "dev",
		Host:       "10.0.0.1",
		Port:       22,
		Username:   "ops",
		AuthMethod: domain.AuthPassword,
		Group:      " /生产//web/ ",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if profile.ID == "" {
		t.Fatal("expected generated ID")
	}
	if profile.Group != "生产/web" {
		t.Fatalf("expected normalized group, got %q", profile.Group)
	}
	// 前端新建主机时 CreatedAt 为空，保存后必须是可被 time.Time 解析的 RFC3339 字符串。
	if _, err := time.Parse(time.RFC3339, profile.CreatedAt); err != nil {
		t.Fatalf("invalid CreatedAt %q: %v", profile.CreatedAt, err)
	}

	items, err := repo.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 || items[0].Host != "10.0.0.1" {
		t.Fatalf("unexpected list: %+v", items)
	}

	profile.Name = "dev-renamed"
	if _, err := repo.Save(profile); err != nil {
		t.Fatalf("Save update: %v", err)
	}
	items, err = repo.List()
	if err != nil {
		t.Fatalf("List after update: %v", err)
	}
	if len(items) != 1 || items[0].Name != "dev-renamed" {
		t.Fatalf("update failed: %+v", items)
	}

	if err := repo.Delete(profile.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	items, err = repo.List()
	if err != nil {
		t.Fatalf("List after delete: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("expected empty list, got %+v", items)
	}
}

func TestJSONProfileRepository_RejectsInvalidProfile(t *testing.T) {
	repo := NewJSONProfileRepositoryAt(filepath.Join(t.TempDir(), "profiles.json"))
	if _, err := repo.Save(&domain.HostProfile{
		Host:       "10.0.0.1",
		Port:       0,
		Username:   "ops",
		AuthMethod: domain.AuthPassword,
	}); err == nil {
		t.Fatal("expected validation error for port 0")
	}
}
