package session

import (
	"context"
	"errors"
	"testing"

	"ssh-terminal/internal/domain"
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
	outputs []domain.TerminalOutput
	states  []domain.SessionInfo
}

func (f *fakePublisher) PublishOutput(output domain.TerminalOutput) {
	f.outputs = append(f.outputs, output)
}

func (f *fakePublisher) PublishState(info *domain.SessionInfo) {
	f.states = append(f.states, *info)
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
