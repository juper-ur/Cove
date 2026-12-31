package domain

import (
	"context"
	"errors"
)

// 领域错误哨兵，供上层进行类型化的错误判断。
var (
	ErrInvalidProfile      = errors.New("主机配置无效")
	ErrProfileNotFound     = errors.New("主机配置不存在")
	ErrSessionNotFound     = errors.New("会话不存在")
	ErrInvalidTerminalSize = errors.New("终端尺寸超出允许范围")
	ErrCredentialNotFound  = errors.New("凭据不存在")
	ErrLocalShellNotFound  = errors.New("本地终端类型不可用")
)

// ProfileRepository 负责主机配置的持久化，隔离存储细节。
type ProfileRepository interface {
	List() ([]HostProfile, error)
	Save(profile *HostProfile) (*HostProfile, error)
	Delete(id string) error
}

// SSHConnection 抽象一条已建立的 SSH 交互会话。
type SSHConnection interface {
	Write(data []byte) (int, error)
	Resize(cols, rows uint16) error
	Close() error
}

// Connector 负责建立 SSH 连接并转发远端输出。
// onOutput 由实现方在独立 goroutine 中调用，调用方需保证线程安全。
type Connector interface {
	Connect(ctx context.Context, profile *HostProfile, cred Credential, onOutput func([]byte)) (SSHConnection, error)
}

// SFTPClient 抽象一条已打开的 SFTP 通道，用于远程文件浏览与传输。
type SFTPClient interface {
	Getwd() (string, error)
	List(remotePath string) ([]SFTPEntry, error)
	Mkdir(remotePath string) error
	Rename(oldPath, newPath string) error
	Delete(remotePath string) error
	Upload(localPath, remoteDir string) error
	Download(remotePath, localPath string) error
	Close() error
}

// SFTPOpener 由支持 SFTP 子系统的 SSH 连接实现。
type SFTPOpener interface {
	OpenSFTP() (SFTPClient, error)
}

// HostKeyInspector 提供主机密钥指纹检查与显式信任能力。
// 与 Connector 分离，遵循接口隔离原则，便于单独测试与替换。
type HostKeyInspector interface {
	InspectHostKey(ctx context.Context, profile *HostProfile) (HostKeyInfo, error)
	TrustHostKey(ctx context.Context, profile *HostProfile) (HostKeyInfo, error)
}

// LocalShellConnector 启动本机伪终端 shell 并转发输出。
// onExit 在子进程自然退出后回调一次，用于让会话管理器清理会话并通知前端。
type LocalShellConnector interface {
	AvailableShells() []LocalShell
	Start(ctx context.Context, shellID string, onOutput func([]byte), onExit func(error)) (SSHConnection, error)
}

// SettingsRepository 负责应用级界面偏好设置的持久化。
type SettingsRepository interface {
	Load() (AppSettings, error)
	Save(settings AppSettings) (AppSettings, error)
}

// CredentialStore 负责加密保存与读取连接口令，隔离 DPAPI 等平台细节。
type CredentialStore interface {
	Save(profileID string, cred Credential) error
	Load(profileID string) (Credential, error)
	Has(profileID string) bool
	Delete(profileID string) error
}

// Publisher 将领域事件发布到 UI 层，避免领域层直接依赖 Wails。
type Publisher interface {
	PublishOutput(output TerminalOutput)
	PublishState(info *SessionInfo)
}
