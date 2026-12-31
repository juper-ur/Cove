package windterm

import (
	"errors"
	"fmt"
	"strings"

	"github.com/juper-ur/Cove/internal/domain"
)

// Importer 把 WindTerm 的会话与凭据导入到本应用的主机配置和凭据保险库。
type Importer struct {
	repo  domain.ProfileRepository
	creds domain.CredentialStore
}

// NewImporter 创建导入器。
func NewImporter(repo domain.ProfileRepository, creds domain.CredentialStore) *Importer {
	return &Importer{repo: repo, creds: creds}
}

// Scan 定位并解析 WindTerm 数据目录，返回不含口令的会话预览。
func (i *Importer) Scan(folder string) (domain.WindTermScanResult, error) {
	layout, err := Locate(folder)
	if err != nil {
		return domain.WindTermScanResult{}, err
	}
	parsed, err := ParseSessionsFile(layout.SessionsFile)
	if err != nil {
		return domain.WindTermScanResult{}, err
	}
	_, hasFingerprint := ReadFingerprint(layout.ConfigFile)
	result := domain.WindTermScanResult{
		Folder:         layout.Root,
		SessionsFile:   layout.SessionsFile,
		ConfigFile:     layout.ConfigFile,
		HasFingerprint: hasFingerprint,
		Sessions:       make([]domain.WindTermSession, 0, len(parsed.Sessions)),
	}
	for index := range parsed.Sessions {
		session := &parsed.Sessions[index].Session
		session.IdentityFileExists = session.IdentityFile != "" && isFile(session.IdentityFile)
		if session.IdentityFile != "" && !session.IdentityFileExists {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("会话 %s 的私钥文件不存在：%s", session.Name, session.IdentityFile))
		}
		result.Sessions = append(result.Sessions, *session)
	}
	for _, failure := range parsed.Failures {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("会话 %s 解析失败：%s", failure.Name, failure.Message))
	}
	return result, nil
}

// Import 按选项导入会话与（可选的）加密凭据，返回不含明文的汇总报告。
func (i *Importer) Import(opts domain.WindTermImportOptions) (domain.WindTermImportReport, error) {
	if i.repo == nil {
		return domain.WindTermImportReport{}, errors.New("主机配置仓库未配置")
	}
	layout, err := Locate(opts.Folder)
	if err != nil {
		return domain.WindTermImportReport{}, err
	}
	parsed, err := ParseSessionsFile(layout.SessionsFile)
	if err != nil {
		return domain.WindTermImportReport{}, err
	}
	existing, err := i.repo.List()
	if err != nil {
		return domain.WindTermImportReport{}, fmt.Errorf("读取主机配置失败: %w", err)
	}
	fingerprint, hasFingerprint := ReadFingerprint(layout.ConfigFile)
	ctx := newImportContext(opts, existing, fingerprint, hasFingerprint)
	report := domain.WindTermImportReport{
		Items: make([]domain.WindTermImportItem, 0, len(parsed.Sessions)+len(parsed.Failures)),
	}
	for _, failure := range parsed.Failures {
		if !ctx.selected(failure.ID) {
			continue
		}
		item := domain.WindTermImportItem{
			SessionID: failure.ID,
			Name:      failure.Name,
			Status:    domain.WindTermStatusParseFailed,
			Message:   failure.Message,
		}
		accumulate(&report, &item)
	}
	for index := range parsed.Sessions {
		item := &parsed.Sessions[index]
		if !ctx.selected(item.Session.ID) {
			continue
		}
		reportItem := i.importSession(ctx, item)
		accumulate(&report, &reportItem)
	}
	return report, nil
}

type importContext struct {
	opts           domain.WindTermImportOptions
	fingerprint    string
	hasFingerprint bool
	selectedIDs    map[string]bool
	byOrigin       map[string]*domain.HostProfile
	byAddress      map[string]*domain.HostProfile
	names          map[string]bool
}

func newImportContext(
	opts domain.WindTermImportOptions,
	existing []domain.HostProfile,
	fingerprint string,
	hasFingerprint bool,
) *importContext {
	ctx := &importContext{
		opts:           opts,
		fingerprint:    fingerprint,
		hasFingerprint: hasFingerprint,
		selectedIDs:    map[string]bool{},
		byOrigin:       map[string]*domain.HostProfile{},
		byAddress:      map[string]*domain.HostProfile{},
		names:          map[string]bool{},
	}
	for idx := range existing {
		profile := existing[idx]
		ctx.names[profile.Name] = true
		ctx.byAddress[addressKey(&profile)] = &profile
		if profile.ImportOrigin != "" {
			ctx.byOrigin[profile.ImportOrigin] = &profile
		}
	}
	for _, id := range opts.SessionIDs {
		if id != "" {
			ctx.selectedIDs[id] = true
		}
	}
	return ctx
}

func (c *importContext) selected(sessionID string) bool {
	if len(c.selectedIDs) == 0 {
		return true
	}
	return c.selectedIDs[sessionID]
}

type credentialResolution struct {
	username string
	password string
	status   domain.WindTermImportStatus
	message  string
}

func (c *importContext) resolveCredential(item *ParsedSession) credentialResolution {
	if item.AutoLogin == "" {
		return credentialResolution{}
	}
	if !c.opts.ReadPasswords {
		return credentialResolution{
			status:  domain.WindTermStatusNeedsReauth,
			message: "未读取 WindTerm 已保存的密码，需重录",
		}
	}
	if !c.hasFingerprint {
		return credentialResolution{
			status:  domain.WindTermStatusDecryptFailed,
			message: "缺少 user.config 中的 application.fingerprint，无法解密",
		}
	}
	plain, err := DecryptAutoLogin(item.AutoLogin, c.fingerprint, c.opts.MasterPassword)
	if err != nil {
		return credentialResolution{
			status:  domain.WindTermStatusDecryptFailed,
			message: "解密失败（主密码可能不正确或数据格式不兼容）",
		}
	}
	defer zeroBytes(plain)
	username, password := ParseAutoLoginPlain(plain)
	if password == "" {
		return credentialResolution{
			status:  domain.WindTermStatusNeedsReauth,
			message: "已解密但未能解析出密码，需重录",
		}
	}
	return credentialResolution{username: username, password: password}
}

func resolveAuth(session *domain.WindTermSession, password string) (domain.AuthMethod, string, bool) {
	keyPath := strings.TrimSpace(session.IdentityFile)
	if keyPath == "" {
		return domain.AuthPassword, "", false
	}
	if isFile(keyPath) {
		return domain.AuthPrivateKey, keyPath, false
	}
	if password == "" {
		return domain.AuthPrivateKey, keyPath, true
	}
	// 私钥文件缺失但成功解密出密码时改用口令认证，避免导入后必然连接失败。
	return domain.AuthPassword, "", true
}

func (i *Importer) importSession(ctx *importContext, item *ParsedSession) domain.WindTermImportItem {
	session := &item.Session
	address := formatAddress(session)
	existing := ctx.byOrigin[session.ID]
	if existing != nil && !ctx.opts.Overwrite {
		return skippedItem(session, address, "已导入过该会话")
	}
	conflict := ctx.byAddress[addressKeyOf(session.Group, session.Host, session.Port, session.Username)]
	if conflict != nil && !ctx.opts.Overwrite && (existing == nil || conflict.ID != existing.ID) {
		return skippedItem(session, address, "已存在相同地址与用户的主机")
	}

	cred := ctx.resolveCredential(item)
	username := firstNonEmpty(session.Username, cred.username)
	if username == "" {
		return domain.WindTermImportItem{
			SessionID: session.ID,
			Name:      session.Name,
			Address:   address,
			Status:    domain.WindTermStatusParseFailed,
			Message:   "缺少登录用户名",
		}
	}
	authMethod, keyPath, keyMissing := resolveAuth(session, cred.password)
	profile := ctx.buildProfile(session, existing, conflict, username, authMethod, keyPath)
	saved, err := i.repo.Save(profile)
	if err != nil {
		return domain.WindTermImportItem{
			SessionID: session.ID,
			Name:      session.Name,
			Address:   address,
			Status:    domain.WindTermStatusParseFailed,
			Message:   fmt.Sprintf("保存主机配置失败：%v", err),
		}
	}
	ctx.remember(saved)

	status, message := finalStatus(cred, authMethod, keyPath, keyMissing)
	if status == domain.WindTermStatusImported || status == domain.WindTermStatusNeedsReauth {
		if saveErr := i.persistCredential(saved.ID, authMethod, cred.password); saveErr != nil {
			status = domain.WindTermStatusNeedsReauth
			message = saveErr.Error()
		} else if cred.password != "" {
			status = domain.WindTermStatusImported
			message = ""
		}
	}
	return domain.WindTermImportItem{
		SessionID: saved.ImportOrigin,
		Name:      saved.Name,
		Address:   formatAddressOf(saved.Host, saved.Port, saved.Username),
		Status:    status,
		Message:   message,
	}
}

func (c *importContext) buildProfile(
	session *domain.WindTermSession,
	existing, conflict *domain.HostProfile,
	username string,
	authMethod domain.AuthMethod,
	keyPath string,
) *domain.HostProfile {
	name := strings.TrimSpace(session.Name)
	if name == "" {
		name = session.Host
	}
	group := normalizeGroup(session.Group)
	if existing != nil {
		profile := *existing
		profile.Name = name
		profile.Host = session.Host
		profile.Port = session.Port
		profile.Username = username
		profile.AuthMethod = authMethod
		profile.KeyPath = keyPath
		profile.Group = group
		return &profile
	}
	if conflict != nil {
		profile := *conflict
		profile.Name = uniqueProfileName(c.names, name, conflict.Name)
		profile.Host = session.Host
		profile.Port = session.Port
		profile.Username = username
		profile.AuthMethod = authMethod
		profile.KeyPath = keyPath
		profile.Group = group
		profile.ImportOrigin = session.ID
		return &profile
	}
	return &domain.HostProfile{
		Name:         uniqueProfileName(c.names, name, ""),
		Host:         session.Host,
		Port:         session.Port,
		Username:     username,
		AuthMethod:   authMethod,
		KeyPath:      keyPath,
		Group:        group,
		ImportOrigin: session.ID,
	}
}

func (c *importContext) remember(saved *domain.HostProfile) {
	profile := *saved
	c.byOrigin[profile.ImportOrigin] = &profile
	c.byAddress[addressKey(&profile)] = &profile
	c.names[profile.Name] = true
}

func (i *Importer) persistCredential(profileID string, authMethod domain.AuthMethod, password string) error {
	if password == "" || i.creds == nil {
		return nil
	}
	var cred domain.Credential
	if authMethod == domain.AuthPrivateKey {
		cred.PrivateKeyPassphrase = password
	} else {
		cred.Password = password
	}
	if err := i.creds.Save(profileID, cred); err != nil {
		return fmt.Errorf("保存加密凭据失败：%w", err)
	}
	return nil
}

func finalStatus(
	cred credentialResolution,
	authMethod domain.AuthMethod,
	keyPath string,
	keyMissing bool,
) (status domain.WindTermImportStatus, message string) {
	if cred.status == domain.WindTermStatusDecryptFailed {
		return domain.WindTermStatusDecryptFailed, cred.message
	}
	if cred.password != "" {
		return domain.WindTermStatusImported, ""
	}
	if keyMissing {
		return domain.WindTermStatusNeedsReauth, "私钥文件不存在：" + keyPath + "，需重录凭据"
	}
	if cred.status == domain.WindTermStatusNeedsReauth {
		return cred.status, cred.message
	}
	if authMethod == domain.AuthPrivateKey && keyPath != "" && isFile(keyPath) {
		return domain.WindTermStatusImported, ""
	}
	return domain.WindTermStatusNeedsReauth, "未保存密码，需重录"
}

func skippedItem(session *domain.WindTermSession, address, message string) domain.WindTermImportItem {
	return domain.WindTermImportItem{
		SessionID: session.ID,
		Name:      session.Name,
		Address:   address,
		Status:    domain.WindTermStatusSkipped,
		Message:   message,
	}
}

func uniqueProfileName(used map[string]bool, base, keep string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "imported"
	}
	if keep != "" && keep == base {
		return base
	}
	if !used[base] {
		return base
	}
	candidate := base + " (imported)"
	if !used[candidate] {
		return candidate
	}
	for index := 2; ; index++ {
		candidate = fmt.Sprintf("%s (imported %d)", base, index)
		if !used[candidate] {
			return candidate
		}
	}
}

// normalizeGroup 规格化分组名：缺失或空白统一落入默认分组「未分组」。
func normalizeGroup(group string) string {
	trimmed := filepathToSlash(group)
	if trimmed == "" {
		return DefaultGroup
	}
	return trimmed
}

// addressKeyOf 构造同组内去重键：分组 + 主机 + 端口 + 用户名。
// 分组不同的相同地址允许共存，因此分组必须参与键计算。
func addressKeyOf(group, host string, port int, username string) string {
	return fmt.Sprintf("%s|%s|%d|%s",
		normalizeGroup(group), strings.ToLower(strings.TrimSpace(host)), port, username)
}

func addressKey(profile *domain.HostProfile) string {
	return addressKeyOf(profile.Group, profile.Host, profile.Port, profile.Username)
}

func formatAddress(session *domain.WindTermSession) string {
	return formatAddressOf(session.Host, session.Port, session.Username)
}

func formatAddressOf(host string, port int, username string) string {
	if username == "" {
		return fmt.Sprintf("%s:%d", host, port)
	}
	return fmt.Sprintf("%s@%s:%d", username, host, port)
}

func accumulate(report *domain.WindTermImportReport, item *domain.WindTermImportItem) {
	switch item.Status {
	case domain.WindTermStatusImported:
		report.Imported++
	case domain.WindTermStatusNeedsReauth:
		report.NeedsReauth++
	case domain.WindTermStatusSkipped:
		report.Skipped++
	case domain.WindTermStatusParseFailed:
		report.ParseFailed++
	case domain.WindTermStatusDecryptFailed:
		report.DecryptFailed++
	}
	report.Items = append(report.Items, *item)
}
