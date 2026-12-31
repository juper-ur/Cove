// Package session 管理多个 SSH 会话的生命周期与状态发布。
package session

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"

	"github.com/juper-ur/Cove/internal/domain"
)

const (
	maxTerminalCols = 500
	maxTerminalRows = 500
)

type entry struct {
	info domain.SessionInfo
	conn domain.SSHConnection

	// sftp 为会话级复用的 SFTP 通道，由会话管理器统一持有与释放。
	sftpMu sync.Mutex
	sftp   domain.SFTPClient
}

// Manager 协调 SSH 连接器与事件发布器，同时维护会话表。
// 所有对会话表的访问都由 mu 保护；外部 I/O 在锁外执行，避免阻塞其他会话。
type Manager struct {
	mu             sync.RWMutex
	connector      domain.Connector
	localConnector domain.LocalShellConnector
	publisher      domain.Publisher
	sessions       map[string]*entry
}

// NewManager 创建会话管理器。
func NewManager(connector domain.Connector, publisher domain.Publisher) *Manager {
	return &Manager{
		connector: connector,
		publisher: publisher,
		sessions:  make(map[string]*entry),
	}
}

// SetLocalConnector 注入本地 shell 连接器；未注入时本地终端功能不可用。
func (m *Manager) SetLocalConnector(localConnector domain.LocalShellConnector) {
	m.mu.Lock()
	m.localConnector = localConnector
	m.mu.Unlock()
}

// Connect 建立一个新会话，并按「connecting → active/failed」发布状态变更。
// 输出事件携带会话 ID，由前端路由到对应的终端实例。
func (m *Manager) Connect(profile *domain.HostProfile, cred domain.Credential) (domain.SessionInfo, error) {
	if err := profile.Validate(); err != nil {
		return domain.SessionInfo{}, fmt.Errorf("校验主机配置失败: %w", err)
	}
	id, err := newSessionID()
	if err != nil {
		return domain.SessionInfo{}, err
	}
	name := profile.Name
	if name == "" {
		name = profile.Host
	}
	info := domain.SessionInfo{
		ID:        id,
		ProfileID: profile.ID,
		Kind:      domain.SessionKindSSH,
		Name:      name,
		Host:      profile.Host,
		Port:      profile.Port,
		Username:  profile.Username,
		State:     domain.StateConnecting,
	}
	m.publishState(&info)

	// 会话 ID 在连接建立前即确定，使后台输出回调可以将数据绑定到本会话。
	conn, err := m.connector.Connect(context.Background(), profile, cred, func(data []byte) {
		// 终端流按原始字节 base64 编码传输，避免 JSON/UTF-8 转换破坏
		// ZMODEM 等二进制协议数据。
		m.publishOutput(domain.TerminalOutput{
			SessionID: id,
			Data:      base64.StdEncoding.EncodeToString(data),
		})
	})
	if err != nil {
		info.State = domain.StateFailed
		info.Message = err.Error()
		m.publishState(&info)
		return info, fmt.Errorf("建立 SSH 会话失败: %w", err)
	}

	info.State = domain.StateActive
	m.mu.Lock()
	m.sessions[id] = &entry{info: info, conn: conn}
	m.mu.Unlock()
	m.publishState(&info)
	return info, nil
}

// LocalShells 返回当前可用的本地 shell 列表。
func (m *Manager) LocalShells() []domain.LocalShell {
	m.mu.RLock()
	connector := m.localConnector
	m.mu.RUnlock()
	if connector == nil {
		return []domain.LocalShell{}
	}
	return connector.AvailableShells()
}

// ConnectLocal 打开一个本地终端会话，事件流与 SSH 会话一致。
// 子进程自然退出后由退出回调发布 disconnected 并清理会话。
func (m *Manager) ConnectLocal(shellID string) (domain.SessionInfo, error) {
	m.mu.RLock()
	connector := m.localConnector
	m.mu.RUnlock()
	if connector == nil {
		return domain.SessionInfo{}, fmt.Errorf("本地终端不可用: %w", domain.ErrLocalShellNotFound)
	}
	shell, ok := findLocalShell(connector.AvailableShells(), shellID)
	if !ok {
		return domain.SessionInfo{}, domain.ErrLocalShellNotFound
	}
	id, err := newSessionID()
	if err != nil {
		return domain.SessionInfo{}, err
	}
	info := domain.SessionInfo{
		ID:    id,
		Kind:  domain.SessionKindLocal,
		Name:  shell.Name,
		State: domain.StateConnecting,
	}
	m.publishState(&info)

	// 使用带缓冲的退出通道：即使 shell 启动后立即退出，也能在会话注册完成后
	// 按序处理退出事件，避免状态事件乱序。
	exitCh := make(chan error, 1)
	conn, err := connector.Start(
		context.Background(),
		shellID,
		func(data []byte) {
			m.publishOutput(domain.TerminalOutput{
				SessionID: id,
				Data:      base64.StdEncoding.EncodeToString(data),
			})
		},
		func(exitErr error) {
			exitCh <- exitErr
		},
	)
	if err != nil {
		info.State = domain.StateFailed
		info.Message = err.Error()
		m.publishState(&info)
		return info, fmt.Errorf("启动本地终端失败: %w", err)
	}

	info.State = domain.StateActive
	m.mu.Lock()
	m.sessions[id] = &entry{info: info, conn: conn}
	m.mu.Unlock()
	m.publishState(&info)

	go func() {
		exitErr := <-exitCh
		m.handleLocalExit(id, exitErr)
	}()
	return info, nil
}

// handleLocalExit 处理本地 shell 自然退出：摘除会话、发布断开状态并释放连接。
func (m *Manager) handleLocalExit(id string, exitErr error) {
	m.mu.Lock()
	item, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	delete(m.sessions, id)
	info := item.info
	info.State = domain.StateDisconnected
	if exitErr != nil {
		info.Message = exitErr.Error()
	}
	m.mu.Unlock()

	m.publishState(&info)
	_ = item.conn.Close()
}

func findLocalShell(shells []domain.LocalShell, id string) (domain.LocalShell, bool) {
	for _, shell := range shells {
		if shell.ID == id {
			return shell, true
		}
	}
	return domain.LocalShell{}, false
}

// SendInput 将会话输入转发到远端 PTY。
func (m *Manager) SendInput(id, data string) error {
	return m.SendInputBytes(id, []byte(data))
}

// SendInputBytes 将原始字节写入远端 PTY，供 ZMODEM 等二进制协议回包使用。
func (m *Manager) SendInputBytes(id string, data []byte) error {
	conn, err := m.lookupConn(id)
	if err != nil {
		return err
	}
	if _, err := conn.Write(data); err != nil {
		return fmt.Errorf("发送输入失败: %w", err)
	}
	return nil
}

// Resize 同步前端终端尺寸到远端 PTY。
func (m *Manager) Resize(id string, cols, rows uint16) error {
	if cols == 0 || rows == 0 || cols > maxTerminalCols || rows > maxTerminalRows {
		return domain.ErrInvalidTerminalSize
	}
	conn, err := m.lookupConn(id)
	if err != nil {
		return err
	}
	if err := conn.Resize(cols, rows); err != nil {
		return fmt.Errorf("同步窗口尺寸失败: %w", err)
	}

	// 只在尺寸合法且同步成功时更新快照，避免前端展示与实际 PTY 不一致。
	m.mu.Lock()
	if item, ok := m.sessions[id]; ok {
		item.info.Cols = cols
		item.info.Rows = rows
	}
	m.mu.Unlock()
	return nil
}

// OpenSFTP 返回指定 SSH 会话的 SFTP 通道；同一会话首次调用时创建，之后复用，
// 会话关闭时由底层连接统一释放。本地终端会话不支持。
func (m *Manager) OpenSFTP(id string) (domain.SFTPClient, error) {
	m.mu.RLock()
	item, ok := m.sessions[id]
	m.mu.RUnlock()
	if !ok {
		return nil, domain.ErrSessionNotFound
	}
	item.sftpMu.Lock()
	defer item.sftpMu.Unlock()
	if item.sftp != nil {
		return item.sftp, nil
	}
	opener, ok := item.conn.(domain.SFTPOpener)
	if !ok {
		return nil, fmt.Errorf("当前会话不支持 SFTP（仅 SSH 会话可用）")
	}
	client, err := opener.OpenSFTP()
	if err != nil {
		return nil, fmt.Errorf("打开 SFTP 通道失败: %w", err)
	}
	item.sftp = client
	return client, nil
}

// Disconnect 关闭指定会话并发布断开状态。
// 先从会话表摘除再关闭连接，保证关闭期间的新输出仍按原会话 ID 路由。
func (m *Manager) Disconnect(id string) error {
	m.mu.Lock()
	item, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return domain.ErrSessionNotFound
	}
	delete(m.sessions, id)
	info := item.info
	info.State = domain.StateDisconnected
	conn := item.conn
	m.mu.Unlock()

	m.publishState(&info)
	if err := conn.Close(); err != nil {
		return fmt.Errorf("关闭 SSH 会话失败: %w", err)
	}
	return nil
}

// List 返回当前会话状态快照，按会话 ID 排序以保证前端展示稳定。
func (m *Manager) List() []domain.SessionInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]domain.SessionInfo, 0, len(m.sessions))
	for _, item := range m.sessions {
		result = append(result, item.info)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].ID < result[j].ID
	})
	return result
}

// CloseAll 关闭全部会话，供应用退出时调用。
func (m *Manager) CloseAll() {
	items := m.List()
	for i := range items {
		_ = m.Disconnect(items[i].ID)
	}
}

func (m *Manager) lookupConn(id string) (domain.SSHConnection, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	item, ok := m.sessions[id]
	if !ok {
		return nil, domain.ErrSessionNotFound
	}
	return item.conn, nil
}

func (m *Manager) publishState(info *domain.SessionInfo) {
	if m.publisher != nil {
		m.publisher.PublishState(info)
	}
}

func (m *Manager) publishOutput(output domain.TerminalOutput) {
	if m.publisher != nil {
		m.publisher.PublishOutput(output)
	}
}

func newSessionID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成会话 ID 失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
