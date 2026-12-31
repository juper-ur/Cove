package sshclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/juper-ur/Cove/internal/domain"
)

// startTestSSHServer 在本地回环地址启动一个最小 SSH 服务端，用于端到端验证连接器。
func startTestSSHServer(t *testing.T, hostSigner ssh.Signer) (addr string, resizeCh chan [2]int) {
	t.Helper()
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if conn.User() == "ops" && string(password) == "secret" {
				return nil, nil
			}
			return nil, errors.New("authentication failed")
		},
	}
	cfg.AddHostKey(hostSigner)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	resizeCh = make(chan [2]int, 8)

	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go serveTestSSH(raw, cfg, resizeCh)
		}
	}()
	return listener.Addr().String(), resizeCh
}

func serveTestSSH(raw net.Conn, cfg *ssh.ServerConfig, resizeCh chan [2]int) {
	defer func() { _ = raw.Close() }()
	_, chans, reqs, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)

	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, "only session supported")
			continue
		}
		channel, requests, err := newChan.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = channel.Close() }()
			for req := range requests {
				switch req.Type {
				case "pty-req":
					_ = req.Reply(true, nil)
				case "window-change":
					if len(req.Payload) >= 8 {
						cols := binary.BigEndian.Uint32(req.Payload[0:4])
						rows := binary.BigEndian.Uint32(req.Payload[4:8])
						select {
						case resizeCh <- [2]int{int(cols), int(rows)}:
						default:
						}
					}
					_ = req.Reply(true, nil)
				case "shell":
					_ = req.Reply(true, nil)
					go echoShell(channel)
				default:
					_ = req.Reply(false, nil)
				}
			}
		}()
	}
}

func echoShell(channel ssh.Channel) {
	_, _ = channel.Write([]byte("READY\n"))
	buf := make([]byte, 256)
	for {
		n, err := channel.Read(buf)
		if err != nil {
			return
		}
		if _, err := channel.Write(buf[:n]); err != nil {
			return
		}
	}
}

func newTestHostSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatalf("create signer: %v", err)
	}
	return signer
}

func testProfileForAddr(addr string) *domain.HostProfile {
	host, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)
	return &domain.HostProfile{
		Name:       "test-host",
		Host:       host,
		Port:       port,
		Username:   "ops",
		AuthMethod: domain.AuthPassword,
	}
}

func knownhostsLineForTest(addr string, key ssh.PublicKey) string {
	return knownhosts.Line([]string{addr}, key)
}

func writeKnownHostsForTest(path, line string) error {
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		return fmt.Errorf("写入测试 known_hosts 失败: %w", err)
	}
	return nil
}

func waitForOutput(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	var buf strings.Builder
	deadline := time.After(5 * time.Second)
	for {
		select {
		case part := <-ch:
			buf.WriteString(part)
			if strings.Contains(buf.String(), want) {
				return
			}
		case <-deadline:
			t.Fatalf("超时未收到 %q，实际输出 %q", want, buf.String())
		}
	}
}

func TestCryptoConnector_EndToEnd(t *testing.T) {
	signer := newTestHostSigner(t)
	addr, resizeCh := startTestSSHServer(t, signer)
	profile := testProfileForAddr(addr)
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	connector := NewCryptoConnectorWithKnownHosts(func() (string, error) {
		return knownHosts, nil
	})
	ctx := context.Background()

	info, err := connector.InspectHostKey(ctx, profile)
	if err != nil {
		t.Fatalf("InspectHostKey: %v", err)
	}
	if info.Known || info.Changed || !strings.HasPrefix(info.Fingerprint, "SHA256:") {
		t.Fatalf("expected unknown host key with fingerprint, got %+v", info)
	}

	info, err = connector.TrustHostKey(ctx, profile)
	if err != nil {
		t.Fatalf("TrustHostKey: %v", err)
	}
	if !info.Known || info.Changed {
		t.Fatalf("expected trusted host key, got %+v", info)
	}

	out := make(chan string, 64)
	conn, err := connector.Connect(ctx, profile, domain.Credential{Password: "secret"}, func(data []byte) {
		out <- string(data)
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = conn.Close() }()

	waitForOutput(t, out, "READY")
	if _, err := conn.Write([]byte("ping\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	waitForOutput(t, out, "ping\n")
	if err := conn.Resize(120, 40); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	select {
	case size := <-resizeCh:
		if size[0] != 120 || size[1] != 40 {
			t.Fatalf("unexpected window-change: %v", size)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for window-change")
	}
}

func TestCryptoConnector_ChangedHostKeyIsRejected(t *testing.T) {
	signer := newTestHostSigner(t)
	addr, _ := startTestSSHServer(t, signer)
	profile := testProfileForAddr(addr)
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	connector := NewCryptoConnectorWithKnownHosts(func() (string, error) {
		return knownHosts, nil
	})
	ctx := context.Background()

	// 写入另一把主机密钥对应的条目，模拟远端密钥被替换或中间人攻击。
	otherSigner := newTestHostSigner(t)
	line := knownhostsLineForTest(addr, otherSigner.PublicKey())
	if err := writeKnownHostsForTest(knownHosts, line); err != nil {
		t.Fatalf("write known_hosts: %v", err)
	}

	info, err := connector.InspectHostKey(ctx, profile)
	if err != nil {
		t.Fatalf("InspectHostKey: %v", err)
	}
	if !info.Changed {
		t.Fatalf("expected changed key, got %+v", info)
	}
	if _, err := connector.TrustHostKey(ctx, profile); err == nil {
		t.Fatal("TrustHostKey should refuse changed key")
	}
	if _, err := connector.Connect(ctx, profile, domain.Credential{Password: "secret"}, nil); err == nil {
		t.Fatal("Connect should refuse changed key")
	}
}
