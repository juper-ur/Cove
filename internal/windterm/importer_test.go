package windterm

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juper-ur/Cove/internal/domain"
)

type fakeRepo struct {
	items []domain.HostProfile
	seq   int
}

func (r *fakeRepo) List() ([]domain.HostProfile, error) {
	return append([]domain.HostProfile(nil), r.items...), nil
}

func (r *fakeRepo) Save(profile *domain.HostProfile) (*domain.HostProfile, error) {
	if err := profile.Validate(); err != nil {
		return nil, fmt.Errorf("校验主机配置失败: %w", err)
	}
	saved := *profile
	if saved.ID == "" {
		r.seq++
		saved.ID = fmt.Sprintf("id-%d", r.seq)
	}
	if saved.CreatedAt == "" {
		saved.CreatedAt = "2026-01-01T00:00:00Z"
	}
	for i := range r.items {
		if r.items[i].ID == saved.ID {
			r.items[i] = saved
			return &saved, nil
		}
	}
	r.items = append(r.items, saved)
	return &saved, nil
}

func (r *fakeRepo) Delete(id string) error {
	for i := range r.items {
		if r.items[i].ID == id {
			r.items = append(r.items[:i], r.items[i+1:]...)
			return nil
		}
	}
	return nil
}

type fakeCreds struct {
	values map[string]domain.Credential
}

func newFakeCreds() *fakeCreds {
	return &fakeCreds{values: map[string]domain.Credential{}}
}

func (f *fakeCreds) Save(profileID string, cred domain.Credential) error {
	f.values[profileID] = cred
	return nil
}

func (f *fakeCreds) Load(profileID string) (domain.Credential, error) {
	cred, ok := f.values[profileID]
	if !ok {
		return domain.Credential{}, domain.ErrCredentialNotFound
	}
	return cred, nil
}

func (f *fakeCreds) Has(profileID string) bool {
	_, ok := f.values[profileID]
	return ok
}

func (f *fakeCreds) Delete(profileID string) error {
	delete(f.values, profileID)
	return nil
}

type fixtureOptions struct {
	encryptMaster string
}

// buildFixture 构造临时 WindTerm 数据目录；真实 WindTerm 数据格式需由现场样本复核，
// 这里用文档给出的算法与字段名生成离线测试样本。
func buildFixture(t *testing.T, opts fixtureOptions) (root, keyFile string) {
	t.Helper()
	root = t.TempDir()
	fingerprint := "fp-test-001"
	keyFile = filepath.Join(root, "id_ed25519")
	writeFile(t, keyFile, "-----BEGIN OPENSSH PRIVATE KEY-----\n")

	encrypt := func(plain, master string) string {
		return base64.StdEncoding.EncodeToString(encryptForTest(t, []byte(plain), fingerprint, master))
	}
	enc := encrypt(`{"username":"root","password":"vault-pass"}`, opts.encryptMaster)
	badPass := encrypt(`{"username":"dev","password":"wrong-layer"}`, "other-master")

	sessions := map[string]any{
		"s-pass": map[string]any{
			"id": "s-pass", "name": "prod-web", "type": "session", "group": `生产\Web`,
			"session": map[string]any{
				"host": "10.0.0.1", "port": 22, "userName": "root", "autoLogin": enc,
			},
		},
		"s-key": map[string]any{
			"id": "s-key", "name": "bastion", "type": "session",
			"session": map[string]any{
				"host": "10.0.0.2", "port": "2200", "userName": "ops", "identityfilePath": keyFile,
			},
		},
		"s-badpass": map[string]any{
			"id": "s-badpass", "name": "legacy", "type": "session",
			"session": map[string]any{
				"host": "10.0.0.3", "port": 22, "userName": "dev", "autoLogin": badPass,
			},
		},
		"s-nopass": map[string]any{
			"id": "s-nopass", "name": "nopass", "type": "session",
			"session": map[string]any{"host": "10.0.0.4", "port": 22, "userName": "guest"},
		},
		"s-broken": map[string]any{
			"id": "s-broken", "name": "broken", "type": "session",
			"session": map[string]any{"userName": "nohost"},
		},
		"s-folder": map[string]any{"id": "s-folder", "name": "folder", "type": "folder"},
	}
	raw, err := json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		t.Fatalf("marshal sessions: %v", err)
	}
	windRoot := filepath.Join(root, ".wind")
	writeFile(t, filepath.Join(windRoot, "profiles", "default.v10", "terminal", "user.sessions"), string(raw))
	writeFile(t, filepath.Join(windRoot, "profiles", "default.v10", "user.config"),
		fmt.Sprintf(`{"application":{"fingerprint":%q}}`, fingerprint))
	return root, keyFile
}

func TestScanFixture(t *testing.T) {
	root, keyFile := buildFixture(t, fixtureOptions{encryptMaster: "right-master"})
	importer := NewImporter(&fakeRepo{}, newFakeCreds())
	result, err := importer.Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if !result.HasFingerprint || result.ConfigFile == "" {
		t.Fatalf("fingerprint not detected: %+v", result)
	}
	if len(result.Sessions) != 4 {
		t.Fatalf("sessions = %d, want 4", len(result.Sessions))
	}
	var keySession domain.WindTermSession
	for _, item := range result.Sessions {
		if item.ID == "s-key" {
			keySession = item
		}
	}
	if keySession.IdentityFile != keyFile || !keySession.IdentityFileExists {
		t.Fatalf("identity file detection failed: %+v", keySession)
	}
	if !containsWarning(result.Warnings, "解析失败") {
		t.Fatalf("expected parse failure warning: %v", result.Warnings)
	}
}

func TestImportFullAndIdempotent(t *testing.T) {
	root, _ := buildFixture(t, fixtureOptions{encryptMaster: "right-master"})
	repo := &fakeRepo{}
	creds := newFakeCreds()
	importer := NewImporter(repo, creds)
	opts := domain.WindTermImportOptions{
		Folder: root, MasterPassword: "right-master", ReadPasswords: true,
	}
	report, err := importer.Import(opts)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	assertFullImport(t, &report, repo, creds)

	// 重复导入必须幂等：已有会话全部跳过，不新增主机。
	second, err := importer.Import(opts)
	if err != nil {
		t.Fatalf("second Import: %v", err)
	}
	if second.Skipped != 4 || second.Imported != 0 || len(repo.items) != 4 {
		t.Fatalf("second import not idempotent: %+v, profiles=%d", second, len(repo.items))
	}
}

func assertFullImport(t *testing.T, report *domain.WindTermImportReport, repo *fakeRepo, creds *fakeCreds) {
	t.Helper()
	if report.Imported != 2 || report.NeedsReauth != 1 || report.DecryptFailed != 1 || report.ParseFailed != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(repo.items) != 4 {
		t.Fatalf("saved profiles = %d, want 4", len(repo.items))
	}
	assertImportedProfiles(t, repo, creds)
}

func assertImportedProfiles(t *testing.T, repo *fakeRepo, creds *fakeCreds) {
	t.Helper()
	byOrigin := map[string]domain.HostProfile{}
	for index := range repo.items {
		item := &repo.items[index]
		byOrigin[item.ImportOrigin] = *item
	}
	passProfile := byOrigin["s-pass"]
	if passProfile.AuthMethod != domain.AuthPassword || passProfile.Group != "生产/Web" {
		t.Fatalf("unexpected password profile: %+v", passProfile)
	}
	cred, err := creds.Load(passProfile.ID)
	if err != nil || cred.Password != "vault-pass" {
		t.Fatalf("credential not imported: %+v, err=%v", cred, err)
	}
	assertKeyAndFailedProfiles(t, byOrigin, creds)
}

func assertKeyAndFailedProfiles(t *testing.T, byOrigin map[string]domain.HostProfile, creds *fakeCreds) {
	t.Helper()
	keyProfile := byOrigin["s-key"]
	if keyProfile.AuthMethod != domain.AuthPrivateKey || keyProfile.KeyPath == "" || keyProfile.Port != 2200 {
		t.Fatalf("unexpected key profile: %+v", keyProfile)
	}
	if keyProfile.Group != DefaultGroup {
		t.Fatalf("missing session.group should map to %q, got %q", DefaultGroup, keyProfile.Group)
	}
	if creds.Has(keyProfile.ID) {
		t.Fatal("key profile without passphrase should not store credential")
	}
	if _, ok := creds.values[byOrigin["s-badpass"].ID]; ok {
		t.Fatal("decrypt-failed session must not store credential")
	}
}

func TestImportSelectedSubset(t *testing.T) {
	root, _ := buildFixture(t, fixtureOptions{encryptMaster: "right-master"})
	repo := &fakeRepo{}
	importer := NewImporter(repo, newFakeCreds())
	report, err := importer.Import(domain.WindTermImportOptions{
		Folder: root, SessionIDs: []string{"s-key"}, ReadPasswords: false,
	})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(report.Items) != 1 || report.Items[0].SessionID != "s-key" || report.Imported != 1 {
		t.Fatalf("unexpected subset import: %+v", report)
	}
	if len(repo.items) != 1 {
		t.Fatalf("saved profiles = %d, want 1", len(repo.items))
	}
}

func TestImportWrongMasterPassword(t *testing.T) {
	root, _ := buildFixture(t, fixtureOptions{encryptMaster: "right-master"})
	repo := &fakeRepo{}
	importer := NewImporter(repo, newFakeCreds())
	report, err := importer.Import(domain.WindTermImportOptions{
		Folder: root, MasterPassword: "wrong-master", ReadPasswords: true,
	})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Imported != 1 || report.DecryptFailed != 2 || report.NeedsReauth != 1 {
		t.Fatalf("unexpected report with wrong master password: %+v", report)
	}
}

func TestImportNameAndAddressConflict(t *testing.T) {
	// 只保留两条会话用于冲突场景。
	root := t.TempDir()
	keyFile := filepath.Join(root, "id_ed25519")
	writeFile(t, keyFile, "key")
	fingerprint := "fp-conflict"
	enc := base64.StdEncoding.EncodeToString(
		encryptForTest(t, []byte(`{"password":"p"}`), fingerprint, ""),
	)
	sessions := map[string]any{
		"s1": map[string]any{"name": "web", "session": map[string]any{
			"host": "10.0.0.1", "port": 22, "userName": "root", "autoLogin": enc}},
		"s2": map[string]any{"name": "web", "session": map[string]any{
			"host": "10.0.0.2", "port": 22, "userName": "root", "identityfilePath": keyFile}},
	}
	raw, _ := json.Marshal(sessions)
	writeFile(t, filepath.Join(root, ".wind", "profiles", "default.v10", "terminal", "user.sessions"), string(raw))
	writeFile(t, filepath.Join(root, ".wind", "profiles", "default.v10", "user.config"),
		fmt.Sprintf(`{"application":{"fingerprint":%q}}`, fingerprint))

	repo := &fakeRepo{items: []domain.HostProfile{{
		ID: "pre", Name: "web", Host: "10.0.0.9", Port: 22, Username: "root", AuthMethod: domain.AuthPassword,
	}}}
	importer := NewImporter(repo, newFakeCreds())
	report, err := importer.Import(domain.WindTermImportOptions{Folder: root, ReadPasswords: true})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	names := map[string]bool{}
	for _, item := range repo.items {
		names[item.Name] = true
	}
	if !names["web"] || !names["web (imported)"] || !names["web (imported 2)"] {
		t.Fatalf("expected imported suffix names, got %v (%+v)", names, report.Items)
	}

	// 相同地址冲突：未开启覆盖时跳过。
	repo2 := &fakeRepo{items: []domain.HostProfile{{
		ID: "addr", Name: "existing", Host: "10.0.0.1", Port: 22, Username: "root", AuthMethod: domain.AuthPassword,
	}}}
	report2, err := NewImporter(repo2, newFakeCreds()).Import(domain.WindTermImportOptions{Folder: root})
	if err != nil {
		t.Fatalf("Import conflict: %v", err)
	}
	if report2.Skipped != 1 {
		t.Fatalf("expected address conflict skipped, got %+v", report2)
	}
	// 开启覆盖后更新原主机而不是新增。
	report3, err := NewImporter(repo2, newFakeCreds()).Import(domain.WindTermImportOptions{
		Folder: root, ReadPasswords: false, Overwrite: true,
	})
	if err != nil {
		t.Fatalf("Import overwrite: %v", err)
	}
	if len(repo2.items) != 2 {
		t.Fatalf("profiles after overwrite = %d, want 2", len(repo2.items))
	}
	if repo2.items[0].ID != "addr" || repo2.items[0].ImportOrigin != "s1" {
		t.Fatalf("overwrite should keep existing ID: %+v", repo2.items[0])
	}
	if report3.Skipped != 0 {
		t.Fatalf("overwrite should not skip: %+v", report3)
	}
}

func TestImporterValidation(t *testing.T) {
	if _, err := NewImporter(nil, nil).Import(domain.WindTermImportOptions{}); err == nil {
		t.Fatal("expected error without repo")
	}
	if _, err := NewImporter(&fakeRepo{}, nil).Scan(""); err == nil {
		t.Fatal("expected error for empty folder")
	}
}

func containsWarning(warnings []string, keyword string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, keyword) {
			return true
		}
	}
	return false
}

func writeGroupFixture(t *testing.T, root string) {
	t.Helper()
	sessions := map[string]any{
		"g1": map[string]any{"name": "web-prod", "session.group": "生产/Web", "session": map[string]any{
			"host": "10.2.0.1", "port": 22, "userName": "root"}},
		"g2": map[string]any{"name": "web-prod", "session": map[string]any{
			"host": "10.2.0.1", "port": 22, "userName": "root"}},
		"g3": map[string]any{"name": "web-prod-dup", "session.group": "生产/Web", "session": map[string]any{
			"host": "10.2.0.1", "port": 22, "userName": "root"}},
	}
	raw, err := json.Marshal(sessions)
	if err != nil {
		t.Fatalf("marshal group fixture: %v", err)
	}
	writeFile(t, filepath.Join(root, ".wind", "profiles", "default.v10", "terminal", "user.sessions"), string(raw))
}

func TestImportGroupMappingAndGroupScopedDedup(t *testing.T) {
	root := t.TempDir()
	writeGroupFixture(t, root)
	repo := &fakeRepo{}
	report, err := NewImporter(repo, newFakeCreds()).Import(domain.WindTermImportOptions{Folder: root})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.NeedsReauth != 2 || report.Skipped != 1 || len(repo.items) != 2 {
		t.Fatalf("unexpected report/profiles: %+v, profiles=%d", report, len(repo.items))
	}
	groups := map[string]string{}
	for index := range repo.items {
		item := &repo.items[index]
		groups[item.ImportOrigin] = item.Group
	}
	if groups["g1"] != "生产/Web" || groups["g2"] != DefaultGroup {
		t.Fatalf("unexpected group mapping: %v", groups)
	}
}

func TestImportOverwriteWithinSameGroupOnly(t *testing.T) {
	root := t.TempDir()
	writeGroupFixture(t, root)
	repo := &fakeRepo{items: []domain.HostProfile{{
		ID: "existing", Name: "preexisting", Host: "10.2.0.1", Port: 22, Username: "root",
		AuthMethod: domain.AuthPassword, Group: DefaultGroup,
	}}}
	// g2 缺失分组 → 归入「未分组」，与已有主机同组同地址：未开启覆盖时跳过。
	report, err := NewImporter(repo, newFakeCreds()).Import(domain.WindTermImportOptions{
		Folder: root, SessionIDs: []string{"g2"},
	})
	if err != nil {
		t.Fatalf("Import g2: %v", err)
	}
	if report.Skipped != 1 || len(repo.items) != 1 {
		t.Fatalf("expected same-group conflict skipped: %+v, profiles=%d", report, len(repo.items))
	}
	// g1 属于「生产/Web」：与「未分组」的已有主机不同组，允许并存。
	reportG1, err := NewImporter(repo, newFakeCreds()).Import(domain.WindTermImportOptions{
		Folder: root, SessionIDs: []string{"g1"},
	})
	if err != nil {
		t.Fatalf("Import g1: %v", err)
	}
	if reportG1.Skipped != 0 || len(repo.items) != 2 {
		t.Fatalf("different group should coexist: %+v, profiles=%d", reportG1, len(repo.items))
	}
	// 开启覆盖后，g2 更新已有记录并保留原 ID。
	reportOverwrite, err := NewImporter(repo, newFakeCreds()).Import(domain.WindTermImportOptions{
		Folder: root, SessionIDs: []string{"g2"}, Overwrite: true,
	})
	if err != nil {
		t.Fatalf("Import overwrite: %v", err)
	}
	if reportOverwrite.Skipped != 0 || len(repo.items) != 2 {
		t.Fatalf("overwrite should update in place: %+v, profiles=%d", reportOverwrite, len(repo.items))
	}
	if repo.items[0].ID != "existing" || repo.items[0].ImportOrigin != "g2" || repo.items[0].Group != DefaultGroup {
		t.Fatalf("overwrite should keep existing ID and default group: %+v", repo.items[0])
	}
}
