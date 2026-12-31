// Package domain 定义 SSH 终端的核心模型与端口接口。
// 该包不依赖 Wails 或任何具体传输实现，以便独立单元测试与复用。
package domain

// AuthMethod 表示 SSH 认证方式。
type AuthMethod string

const (
	// AuthPassword 使用口令认证。
	AuthPassword AuthMethod = "password"
	// AuthPrivateKey 使用私钥认证。
	AuthPrivateKey AuthMethod = "privatekey"
)

// HostProfile 描述一台远程 Linux 主机，禁止包含口令或私钥内容。
type HostProfile struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Host       string     `json:"host"`
	Port       int        `json:"port"`
	Username   string     `json:"username"`
	AuthMethod AuthMethod `json:"authMethod"`
	KeyPath    string     `json:"keyPath,omitempty"`
	// Group 是主机所属文件夹路径，如 "生产/Web"；空值表示未分组。
	Group string `json:"group,omitempty"`
	// ImportOrigin 记录外部导入来源（如 WindTerm 会话 UUID），用于重复导入幂等。
	ImportOrigin string `json:"importOrigin,omitempty"`
	// CreatedAt 使用 RFC3339 字符串：前端新建主机时该字段为空，
	// 若声明为 time.Time，Wails 绑定层会因解析空字符串而报错。
	CreatedAt string `json:"createdAt,omitempty"`
}

// Validate 校验主机配置的基本合法性。
func (p *HostProfile) Validate() error {
	if p.Host == "" {
		return ErrInvalidProfile
	}
	if p.Port < 1 || p.Port > 65535 {
		return ErrInvalidProfile
	}
	if p.Username == "" {
		return ErrInvalidProfile
	}
	if p.AuthMethod != AuthPassword && p.AuthMethod != AuthPrivateKey {
		return ErrInvalidProfile
	}
	if p.AuthMethod == AuthPrivateKey && p.KeyPath == "" {
		return ErrInvalidProfile
	}
	return nil
}

// Credential 是一次性连接凭据，仅存在于内存中，不写入磁盘。
type Credential struct {
	Password             string
	PrivateKeyPassphrase string
}

// SessionState 表示会话生命周期状态。
type SessionState string

const (
	// StateConnecting 表示正在建立 SSH 连接。
	StateConnecting SessionState = "connecting"
	// StateActive 表示会话可读写。
	StateActive SessionState = "active"
	// StateDisconnected 表示会话已正常断开。
	StateDisconnected SessionState = "disconnected"
	// StateFailed 表示会话建立失败。
	StateFailed SessionState = "failed"
)

// SessionKind 区分远程 SSH 会话与本地伪终端会话。
type SessionKind string

const (
	// SessionKindSSH 表示远程 SSH 会话。
	SessionKindSSH SessionKind = "ssh"
	// SessionKindLocal 表示本机 shell 的本地终端会话。
	SessionKindLocal SessionKind = "local"
)

// LocalShell 描述一种可用本机 shell，用于向前端提供菜单项。
type LocalShell struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SessionInfo 是面向前端的会话状态快照。
type SessionInfo struct {
	ID        string       `json:"id"`
	ProfileID string       `json:"profileId"`
	Kind      SessionKind  `json:"kind"`
	Name      string       `json:"name"`
	Host      string       `json:"host,omitempty"`
	Port      int          `json:"port,omitempty"`
	Username  string       `json:"username,omitempty"`
	State     SessionState `json:"state"`
	Cols      uint16       `json:"cols"`
	Rows      uint16       `json:"rows"`
	Message   string       `json:"message,omitempty"`
}

// TerminalOutput 是推送给前端的终端输出事件载荷。
// Data 为原始字节流的 base64 编码：终端渲染前由前端解码为 UTF-8，
// ZMODEM 等二进制协议则需保留原始字节以避免数据损坏。
type TerminalOutput struct {
	SessionID string `json:"sessionId"`
	Data      string `json:"data"`
}

// SFTPEntry 表示 SFTP 目录中的单个文件或目录条目。
type SFTPEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime,omitempty"`
	Mode    string `json:"mode,omitempty"`
}

// HostKeyInfo 描述服务端主机密钥的指纹与信任状态。
type HostKeyInfo struct {
	Address     string `json:"address"`
	Fingerprint string `json:"fingerprint"`
	KeyType     string `json:"keyType"`
	Known       bool   `json:"known"`
	Changed     bool   `json:"changed"`
}

// UpdateInfo 描述一次更新检查的结果。
type UpdateInfo struct {
	Available      bool   `json:"available"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	ReleaseNotes   string `json:"releaseNotes,omitempty"`
	PublishedAt    string `json:"publishedAt,omitempty"`
	Size           int64  `json:"size,omitempty"`
	AssetName      string `json:"assetName,omitempty"`
}

// UpdateStage 表示更新流程所处阶段。
type UpdateStage string

const (
	// UpdateStageDownloading 正在下载安装包。
	UpdateStageDownloading UpdateStage = "downloading"
	// UpdateStageVerifying 正在校验安装包完整性。
	UpdateStageVerifying UpdateStage = "verifying"
	// UpdateStageInstalling 正在启动安装程序。
	UpdateStageInstalling UpdateStage = "installing"
	// UpdateStageError 更新过程中发生错误。
	UpdateStageError UpdateStage = "error"
)

// UpdateProgress 是更新流程推送给前端的进度事件载荷。
type UpdateProgress struct {
	Stage         UpdateStage `json:"stage"`
	LatestVersion string      `json:"latestVersion,omitempty"`
	Written       int64       `json:"written"`
	Total         int64       `json:"total"`
	Percent       int         `json:"percent"`
	Message       string      `json:"message,omitempty"`
}

// WindTermSession 是从 WindTerm user.sessions 解析出的会话预览项。
// 该结构只包含非敏感字段，autoLogin 密文与解密后的口令绝不进入前端 DTO。
type WindTermSession struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Host               string `json:"host"`
	Port               int    `json:"port"`
	Username           string `json:"username"`
	Group              string `json:"group,omitempty"`
	IdentityFile       string `json:"identityFile,omitempty"`
	IdentityFileExists bool   `json:"identityFileExists"`
	HasAutoLogin       bool   `json:"hasAutoLogin"`
}

// WindTermScanResult 是一次目录扫描的预览结果。
type WindTermScanResult struct {
	Folder         string            `json:"folder"`
	SessionsFile   string            `json:"sessionsFile"`
	ConfigFile     string            `json:"configFile,omitempty"`
	HasFingerprint bool              `json:"hasFingerprint"`
	Sessions       []WindTermSession `json:"sessions"`
	Warnings       []string          `json:"warnings,omitempty"`
}

// WindTermImportOptions 是执行导入时的选项；MasterPassword 仅在内存中使用。
type WindTermImportOptions struct {
	Folder         string   `json:"folder"`
	SessionIDs     []string `json:"sessionIds,omitempty"`
	MasterPassword string   `json:"masterPassword"`
	ReadPasswords  bool     `json:"readPasswords"`
	Overwrite      bool     `json:"overwrite"`
}

// WindTermImportStatus 表示单条会话的导入结果类型。
type WindTermImportStatus string

const (
	// WindTermStatusImported 表示会话与凭据均导入成功。
	WindTermStatusImported WindTermImportStatus = "imported"
	// WindTermStatusNeedsReauth 表示会话已导入，但凭据需要用户后续重录。
	WindTermStatusNeedsReauth WindTermImportStatus = "needs_reauth"
	// WindTermStatusDecryptFailed 表示 autoLogin 解密失败，会话仍已导入。
	WindTermStatusDecryptFailed WindTermImportStatus = "decrypt_failed"
	// WindTermStatusParseFailed 表示该条记录无法解析出必要字段。
	WindTermStatusParseFailed WindTermImportStatus = "parse_failed"
	// WindTermStatusSkipped 表示因重复或用户未勾选而跳过。
	WindTermStatusSkipped WindTermImportStatus = "skipped"
)

// WindTermImportItem 是导入报告中单条会话的处理结果。
type WindTermImportItem struct {
	SessionID string               `json:"sessionId"`
	Name      string               `json:"name"`
	Address   string               `json:"address,omitempty"`
	Status    WindTermImportStatus `json:"status"`
	Message   string               `json:"message,omitempty"`
}

// WindTermImportReport 汇总一次导入的结果，不包含任何明文口令。
type WindTermImportReport struct {
	Imported      int                  `json:"imported"`
	NeedsReauth   int                  `json:"needsReauth"`
	Skipped       int                  `json:"skipped"`
	ParseFailed   int                  `json:"parseFailed"`
	DecryptFailed int                  `json:"decryptFailed"`
	Items         []WindTermImportItem `json:"items"`
}
