package session

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/juper-ur/Cove/internal/domain"
)

type fakeConnection struct {
	writes []byte
	cols   uint16
	rows   uint16
	closed bool
}

func (f *fakeConnection) Write(data []byte) (int, error) {
	f.writes = append(f.writes, data...)
	return len(data), nil
}

func (f *fakeConnection) Resize(cols, rows uint16) error {
	f.cols = cols
	f.rows = rows
	return nil
}

func (f *fakeConnection) Close() error {
	f.closed = true
	return nil
}

type fakeConnector struct {
	conn     *fakeConnection
	onOutput func([]byte)
	fail     error
}

func (f *fakeConnector) Connect(
	_ context.Context,
	_ *domain.HostProfile,
	_ domain.Credential,
	onOutput func([]byte),
) (domain.SSHConnection, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	f.onOutput = onOutput
	return f.conn, nil
}

type fakePublisher struct {
	mu      sync.Mutex
	outputs []domain.TerminalOutput
	states  []domain.SessionInfo
}

func (f *fakePublisher) PublishOutput(output domain.TerminalOutput) {
	f.mu.Lock()
	f.outputs = append(f.outputs, output)
	f.mu.Unlock()
}

func (f *fakePublisher) PublishState(info *domain.SessionInfo) {
	f.mu.Lock()
	f.states = append(f.states, *info)
	f.mu.Unlock()
}

func (f *fakePublisher) stateSnapshot() []domain.SessionInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.SessionInfo(nil), f.states...)
}

func TestManager_Lifecycle(t *testing.T) {
	conn := &fakeConnection{}
	connector := &fakeConnector{conn: conn}
	publisher := &fakePublisher{}
	manager := NewManager(connector, publisher)

	profile := domain.HostProfile{
		ID: "p1", Name: "dev", Host: "10.0.0.1", Port: 22,
		Username: "ops", AuthMethod: domain.AuthPassword,
	}
	info, err := manager.Connect(&profile, domain.Credential{Password: "secret"})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if info.State != domain.StateActive {
		t.Fatalf("expected active, got %s", info.State)
	}
	connector.onOutput([]byte("hello"))
	if len(publisher.outputs) != 1 || publisher.outputs[0].Data != "aGVsbG8=" {
		t.Fatalf("output not published as base64: %+v", publisher.outputs)
	}
	if err := manager.SendInput(info.ID, "ls\n"); err != nil {
		t.Fatalf("SendInput: %v", err)
	}
	if string(conn.writes) != "ls\n" {
		t.Fatalf("unexpected input: %q", conn.writes)
	}
	if err := manager.Resize(info.ID, 120, 40); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if conn.cols != 120 || conn.rows != 40 {
		t.Fatalf("unexpected resize: %d x %d", conn.cols, conn.rows)
	}
	if err := manager.Disconnect(info.ID); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if !conn.closed {
		t.Fatal("connection was not closed")
	}
	if len(manager.List()) != 0 {
		t.Fatal("session was not removed")
	}
	if err := manager.Disconnect(info.ID); !errors.Is(err, domain.ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound, got %v", err)
	}
}

func TestManager_SendInputBytes(t *testing.T) {
	conn := &fakeConnection{}
	manager := NewManager(&fakeConnector{conn: conn}, &fakePublisher{})
	profile := domain.HostProfile{
		Host: "10.0.0.1", Port: 22, Username: "ops", AuthMethod: domain.AuthPassword,
	}
	info, err := manager.Connect(&profile, domain.Credential{Password: "secret"})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := manager.SendInputBytes(info.ID, []byte{0xff, 0x00, 0x18}); err != nil {
		t.Fatalf("SendInputBytes: %v", err)
	}
	if len(conn.writes) != 3 || conn.writes[0] != 0xff || conn.writes[1] != 0x00 || conn.writes[2] != 0x18 {
		t.Fatalf("unexpected binary input: %v", conn.writes)
	}
}

func TestManager_ConnectFailurePublishesState(t *testing.T) {
	connector := &fakeConnector{fail: errors.New("auth failed")}
	publisher := &fakePublisher{}
	manager := NewManager(connector, publisher)
	profile := domain.HostProfile{
		Host: "10.0.0.1", Port: 22, Username: "ops", AuthMethod: domain.AuthPassword,
	}
	if _, err := manager.Connect(&profile, domain.Credential{Password: "bad"}); err == nil {
		t.Fatal("expected connect error")
	}
	last := publisher.states[len(publisher.states)-1]
	if last.State != domain.StateFailed {
		t.Fatalf("expected failed state, got %s", last.State)
	}
}

type fakeLocalConnector struct {
	shells   []domain.LocalShell
	conn     *fakeConnection
	onOutput func([]byte)
	onExit   func(error)
	fail     error
}

func (f *fakeLocalConnector) AvailableShells() []domain.LocalShell {
	return f.shells
}

func (f *fakeLocalConnector) Start(
	_ context.Context,
	_ string,
	onOutput func([]byte),
	onExit func(error),
) (domain.SSHConnection, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	f.onOutput = onOutput
	f.onExit = onExit
	return f.conn, nil
}

func TestManager_ConnectLocal(t *testing.T) {
	conn := &fakeConnection{}
	local := &fakeLocalConnector{
		shells: []domain.LocalShell{{ID: "powershell", Name: "PowerShell"}},
		conn:   conn,
	}
	publisher := &fakePublisher{}
	manager := NewManager(&fakeConnector{}, publisher)
	manager.SetLocalConnector(local)

	info, err := manager.ConnectLocal("powershell")
	if err != nil {
		t.Fatalf("ConnectLocal: %v", err)
	}
	if info.Kind != domain.SessionKindLocal || info.Name != "PowerShell" || info.State != domain.StateActive {
		t.Fatalf("unexpected session info: %+v", info)
	}
	if len(manager.LocalShells()) != 1 {
		t.Fatalf("expected 1 local shell, got %d", len(manager.LocalShells()))
	}

	local.onOutput([]byte("hi"))
	publisher.mu.Lock()
	outputs := append([]domain.TerminalOutput(nil), publisher.outputs...)
	publisher.mu.Unlock()
	if len(outputs) != 1 || outputs[0].Data != "aGk=" {
		t.Fatalf("local output not published as base64: %+v", outputs)
	}
	if err := manager.SendInput(info.ID, "dir\n"); err != nil {
		t.Fatalf("SendInput: %v", err)
	}
	if string(conn.writes) != "dir\n" {
		t.Fatalf("unexpected input: %q", conn.writes)
	}
	if err := manager.Disconnect(info.ID); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if !conn.closed {
		t.Fatal("local connection was not closed")
	}
	if len(manager.List()) != 0 {
		t.Fatal("local session was not removed")
	}
}

func TestManager_ConnectLocalUnknownShell(t *testing.T) {
	local := &fakeLocalConnector{shells: []domain.LocalShell{{ID: "cmd", Name: "命令提示符"}}}
	manager := NewManager(&fakeConnector{}, &fakePublisher{})
	manager.SetLocalConnector(local)
	if _, err := manager.ConnectLocal("powershell"); !errors.Is(err, domain.ErrLocalShellNotFound) {
		t.Fatalf("expected ErrLocalShellNotFound, got %v", err)
	}
}

func TestManager_ConnectLocalFailurePublishesState(t *testing.T) {
	local := &fakeLocalConnector{
		shells: []domain.LocalShell{{ID: "cmd", Name: "命令提示符"}},
		fail:   errors.New("conpty unavailable"),
	}
	publisher := &fakePublisher{}
	manager := NewManager(&fakeConnector{}, publisher)
	manager.SetLocalConnector(local)
	if _, err := manager.ConnectLocal("cmd"); err == nil {
		t.Fatal("expected local start error")
	}
	states := publisher.stateSnapshot()
	last := states[len(states)-1]
	if last.State != domain.StateFailed {
		t.Fatalf("expected failed state, got %s", last.State)
	}
}

func TestManager_LocalExitPublishesDisconnected(t *testing.T) {
	conn := &fakeConnection{}
	local := &fakeLocalConnector{
		shells: []domain.LocalShell{{ID: "cmd", Name: "命令提示符"}},
		conn:   conn,
	}
	publisher := &fakePublisher{}
	manager := NewManager(&fakeConnector{}, publisher)
	manager.SetLocalConnector(local)

	info, err := manager.ConnectLocal("cmd")
	if err != nil {
		t.Fatalf("ConnectLocal: %v", err)
	}
	local.onExit(nil)

	deadline := time.Now().Add(3 * time.Second)
	for {
		states := publisher.stateSnapshot()
		if len(states) > 0 && states[len(states)-1].State == domain.StateDisconnected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for disconnected state: %+v", states)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(manager.List()) != 0 {
		t.Fatalf("session %s was not removed after exit", info.ID)
	}
}

type stubSFTPClient struct {
	domain.SFTPClient
}

type sftpCapableConnection struct {
	*fakeConnection
	opens  int
	client domain.SFTPClient
}

func (c *sftpCapableConnection) OpenSFTP() (domain.SFTPClient, error) {
	c.opens++
	return c.client, nil
}

type singleConnector struct {
	conn domain.SSHConnection
}

func (c *singleConnector) Connect(
	_ context.Context,
	_ *domain.HostProfile,
	_ domain.Credential,
	_ func([]byte),
) (domain.SSHConnection, error) {
	return c.conn, nil
}

func TestManager_OpenSFTPCachesClientPerSession(t *testing.T) {
	client := &stubSFTPClient{}
	conn := &sftpCapableConnection{fakeConnection: &fakeConnection{}, client: client}
	manager := NewManager(&singleConnector{conn: conn}, &fakePublisher{})
	profile := &domain.HostProfile{
		Host: "example.com", Port: 22, Username: "demo", AuthMethod: domain.AuthPassword,
	}
	info, err := manager.Connect(profile, domain.Credential{Password: "p"})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}

	first, err := manager.OpenSFTP(info.ID)
	if err != nil {
		t.Fatalf("OpenSFTP first: %v", err)
	}
	second, err := manager.OpenSFTP(info.ID)
	if err != nil {
		t.Fatalf("OpenSFTP second: %v", err)
	}
	if first != second || conn.opens != 1 {
		t.Fatalf("OpenSFTP should reuse client: opens=%d, same=%v", conn.opens, first == second)
	}

	if err := manager.Disconnect(info.ID); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if _, err := manager.OpenSFTP(info.ID); !errors.Is(err, domain.ErrSessionNotFound) {
		t.Fatalf("OpenSFTP after disconnect = %v, want ErrSessionNotFound", err)
	}
}
