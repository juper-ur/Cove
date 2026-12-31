package service

import (
	"errors"
	"testing"

	"github.com/juper-ur/Cove/internal/domain"
)

type fakeSettingsRepo struct {
	settings domain.AppSettings
	loadErr  error
	saveErr  error
}

func (f *fakeSettingsRepo) Load() (domain.AppSettings, error) {
	if f.loadErr != nil {
		return domain.AppSettings{}, f.loadErr
	}
	return f.settings, nil
}

func (f *fakeSettingsRepo) Save(settings domain.AppSettings) (domain.AppSettings, error) {
	if f.saveErr != nil {
		return domain.AppSettings{}, f.saveErr
	}
	f.settings = settings.Normalized()
	return f.settings, nil
}

func TestSettingsService_GetAndSave(t *testing.T) {
	repo := &fakeSettingsRepo{settings: domain.DefaultAppSettings()}
	svc := NewSettingsService(repo)

	got, err := svc.Get()
	if err != nil || got != domain.DefaultAppSettings() {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	saved, err := svc.Save(domain.AppSettings{Theme: "nord", FontSize: 99, SidebarWidth: 10})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.Theme != "nord" || saved.FontSize != domain.MaxFontSize || saved.SidebarWidth != domain.MinSidebarWidth {
		t.Fatalf("Save normalization = %+v", saved)
	}
}

func TestSettingsService_WrapsRepositoryErrors(t *testing.T) {
	svc := NewSettingsService(&fakeSettingsRepo{loadErr: errors.New("boom"), saveErr: errors.New("boom")})
	if _, err := svc.Get(); err == nil {
		t.Fatal("expected Get error")
	}
	if _, err := svc.Save(domain.DefaultAppSettings()); err == nil {
		t.Fatal("expected Save error")
	}
}
