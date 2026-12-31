package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/juper-ur/Cove/internal/domain"
	"github.com/juper-ur/Cove/internal/session"
)

// ConnectionService 暴露 SSH 会话的连接、输入输出与断开操作。
type ConnectionService struct {
	manager   *session.Manager
	repo      domain.ProfileRepository
	inspector domain.HostKeyInspector
	creds     domain.CredentialStore
}

// NewConnectionService 创建连接服务。
func NewConnectionService(
	manager *session.Manager,
	repo domain.ProfileRepository,
	inspector domain.HostKeyInspector,
	creds domain.CredentialStore,
) *ConnectionService {
	return &ConnectionService{
		manager:   manager,
		repo:      repo,
		inspector: inspector,
		creds:     creds,
	}
}

// Connect 根据已保存的主机配置建立会话；缺省凭据从加密存储读取。
func (s *ConnectionService) Connect(profileID, password, keyPassphrase string) (domain.SessionInfo, error) {
	profile, err := s.findProfile(profileID)
	if err != nil {
		return domain.SessionInfo{}, err
	}
	cred, err := s.resolveCredential(profileID, password, keyPassphrase)
	if err != nil {
		return domain.SessionInfo{}, err
	}
	return s.connectProfile(profile, cred)
}

// ConnectQuick 使用临时主机配置直接建立会话，不写入配置仓库。
func (s *ConnectionService) ConnectQuick(
	profile *domain.HostProfile,
	password, keyPassphrase string,
) (domain.SessionInfo, error) {
	return s.connectProfile(profile, domain.Credential{
		Password:             password,
		PrivateKeyPassphrase: keyPassphrase,
	})
}

// SaveCredentials 在用户勾选「记住口令」后加密持久化凭据。
func (s *ConnectionService) SaveCredentials(profileID, password, keyPassphrase string) error {
	if s.creds == nil {
		return errors.New("加密凭据存储未配置")
	}
	if _, err := s.findProfile(profileID); err != nil {
		return err
	}
	if err := s.creds.Save(profileID, domain.Credential{
		Password:             password,
		PrivateKeyPassphrase: keyPassphrase,
	}); err != nil {
		return fmt.Errorf("保存加密凭据失败: %w", err)
	}
	return nil
}

// HasCredentials 返回指定主机是否存有可解密的凭据。
func (s *ConnectionService) HasCredentials(profileID string) bool {
	return s.creds != nil && s.creds.Has(profileID)
}

// DeleteCredentials 删除指定主机的加密凭据。
func (s *ConnectionService) DeleteCredentials(profileID string) error {
	if s.creds == nil {
		return nil
	}
	if err := s.creds.Delete(profileID); err != nil {
		return fmt.Errorf("删除加密凭据失败: %w", err)
	}
	return nil
}

// InspectHostKey 检查已保存主机的密钥指纹与信任状态。
func (s *ConnectionService) InspectHostKey(profileID string) (domain.HostKeyInfo, error) {
	profile, err := s.findProfile(profileID)
	if err != nil {
		return domain.HostKeyInfo{}, err
	}
	return s.inspectProfile(profile)
}

// InspectHostKeyQuick 检查临时主机配置的密钥指纹与信任状态。
func (s *ConnectionService) InspectHostKeyQuick(profile *domain.HostProfile) (domain.HostKeyInfo, error) {
	return s.inspectProfile(profile)
}

// TrustHostKey 在用户确认后信任已保存主机的密钥。
func (s *ConnectionService) TrustHostKey(profileID string) (domain.HostKeyInfo, error) {
	profile, err := s.findProfile(profileID)
	if err != nil {
		return domain.HostKeyInfo{}, err
	}
	return s.trustProfile(profile)
}

// TrustHostKeyQuick 在用户确认后信任临时主机的密钥。
func (s *ConnectionService) TrustHostKeyQuick(profile *domain.HostProfile) (domain.HostKeyInfo, error) {
	return s.trustProfile(profile)
}

// Disconnect 断开指定会话。
func (s *ConnectionService) Disconnect(id string) error {
	if err := s.manager.Disconnect(id); err != nil {
		return fmt.Errorf("断开会话失败: %w", err)
	}
	return nil
}

// SendInput 转发键盘输入到远端 PTY。
func (s *ConnectionService) SendInput(id, data string) error {
	if err := s.manager.SendInput(id, data); err != nil {
		return fmt.Errorf("发送输入失败: %w", err)
	}
	return nil
}

// SendInputBytes 转发 base64 编码的原始字节到远端 PTY，供 ZMODEM 协议回包使用。
func (s *ConnectionService) SendInputBytes(id, dataB64 string) error {
	raw, err := base64.StdEncoding.DecodeString(dataB64)
	if err != nil {
		return fmt.Errorf("解码二进制输入失败: %w", err)
	}
	if err := s.manager.SendInputBytes(id, raw); err != nil {
		return fmt.Errorf("发送二进制输入失败: %w", err)
	}
	return nil
}

// Resize 同步前端终端行列数到远端 PTY。
func (s *ConnectionService) Resize(id string, cols, rows uint16) error {
	if err := s.manager.Resize(id, cols, rows); err != nil {
		return fmt.Errorf("同步终端尺寸失败: %w", err)
	}
	return nil
}

// Sessions 返回当前活跃会话列表。
func (s *ConnectionService) Sessions() []domain.SessionInfo {
	return s.manager.List()
}

// DisconnectAll 断开全部会话，供应用退出前调用。
func (s *ConnectionService) DisconnectAll() error {
	s.manager.CloseAll()
	return nil
}

func (s *ConnectionService) findProfile(id string) (*domain.HostProfile, error) {
	items, err := s.repo.List()
	if err != nil {
		return nil, fmt.Errorf("读取主机配置失败: %w", err)
	}
	for i := range items {
		if items[i].ID == id {
			return &items[i], nil
		}
	}
	return nil, domain.ErrProfileNotFound
}

// resolveCredential 优先使用本次输入，缺省项从加密存储补齐，避免双击连接重复输入口令。
func (s *ConnectionService) resolveCredential(
	profileID, password, keyPassphrase string,
) (domain.Credential, error) {
	cred := domain.Credential{Password: password, PrivateKeyPassphrase: keyPassphrase}
	if s.creds == nil || (password != "" && keyPassphrase != "") {
		return cred, nil
	}
	stored, err := s.creds.Load(profileID)
	if errors.Is(err, domain.ErrCredentialNotFound) {
		return cred, nil
	}
	if err != nil {
		return domain.Credential{}, fmt.Errorf("读取加密凭据失败: %w", err)
	}
	if cred.Password == "" {
		cred.Password = stored.Password
	}
	if cred.PrivateKeyPassphrase == "" {
		cred.PrivateKeyPassphrase = stored.PrivateKeyPassphrase
	}
	return cred, nil
}

func (s *ConnectionService) connectProfile(
	profile *domain.HostProfile, cred domain.Credential,
) (domain.SessionInfo, error) {
	info, err := s.manager.Connect(profile, cred)
	if err != nil {
		return domain.SessionInfo{}, fmt.Errorf("连接主机失败: %w", err)
	}
	return info, nil
}

func (s *ConnectionService) inspectProfile(profile *domain.HostProfile) (domain.HostKeyInfo, error) {
	if s.inspector == nil {
		return domain.HostKeyInfo{}, fmt.Errorf("主机密钥检查器未配置")
	}
	info, err := s.inspector.InspectHostKey(context.Background(), profile)
	if err != nil {
		return domain.HostKeyInfo{}, fmt.Errorf("检查主机密钥失败: %w", err)
	}
	return info, nil
}

func (s *ConnectionService) trustProfile(profile *domain.HostProfile) (domain.HostKeyInfo, error) {
	if s.inspector == nil {
		return domain.HostKeyInfo{}, fmt.Errorf("主机密钥检查器未配置")
	}
	info, err := s.inspector.TrustHostKey(context.Background(), profile)
	if err != nil {
		return domain.HostKeyInfo{}, fmt.Errorf("信任主机密钥失败: %w", err)
	}
	return info, nil
}
