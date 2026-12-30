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

	"ssh-terminal/internal/domain"
)

const (
	maxTerminalCols = 500
	maxTerminalRows = 500
)

type entry struct {
	info domain.SessionInfo
	conn domain.SSHConnection
}

// Manager 协调 SSH 连接器与事件发布器，同时维护会话表。
// 所有对会话表的访问都由 mu 保护；外部 I/O 在锁外执行，避免阻塞其他会话。
type Manager struct {
	mu        sync.RWMutex
	connector domain.Connector
	publisher domain.Publisher
	sessions  map[string]*entry
}

// NewManager 创建会话管理器。
func NewManager(connector domain.Connector, publisher domain.Publisher) *Manager {
	return &Manager{
		connector: connector,
		publisher: publisher,
		sessions:  make(map[string]*entry),
	}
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
