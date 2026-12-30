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

// SessionInfo 是面向前端的会话状态快照。
type SessionInfo struct {
	ID        string       `json:"id"`
	ProfileID string       `json:"profileId"`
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
