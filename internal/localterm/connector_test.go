package localterm

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juper-ur/Cove/internal/domain"
)

func TestConnector_AvailableShells(t *testing.T) {
	connector := NewConnector()
	shells := connector.AvailableShells()
	if len(shells) == 0 {
		t.Skip("当前环境未探测到可用本地 shell")
	}
	for _, shell := range shells {
		if shell.ID == "" || shell.Name == "" {
			t.Fatalf("shell 缺少 ID 或名称: %+v", shell)
		}
	}
}

func TestConnector_StartUnknownShell(t *testing.T) {
	connector := NewConnector()
	if _, err := connector.Start(context.Background(), "no-such-shell", nil, nil); !errors.Is(err, domain.ErrLocalShellNotFound) {
		t.Fatalf("期望 ErrLocalShellNotFound，实际为 %v", err)
	}
}

func TestConnector_StartShellRoundTrip(t *testing.T) {
	connector := NewConnector()
	shells := connector.AvailableShells()
	if len(shells) == 0 {
		t.Skip("当前环境未探测到可用本地 shell")
	}
	for _, shell := range shells {
		t.Run(shell.ID, func(t *testing.T) {
			runShellRoundTrip(t, connector, shell)
		})
	}
}

func runShellRoundTrip(t *testing.T, connector *Connector, shell domain.LocalShell) {
	t.Helper()
	var mu sync.Mutex
	var out bytes.Buffer
	exited := make(chan error, 1)

	conn, err := connector.Start(
		context.Background(),
		shell.ID,
		func(data []byte) {
			mu.Lock()
			out.Write(data)
			mu.Unlock()
		},
		func(exitErr error) {
			exited <- exitErr
		},
	)
	if err != nil {
		t.Fatalf("启动 shell 失败: %v", err)
	}
	defer func() { _ = conn.Close() }()

	marker := "LOCAL_TERM_" + strings.ToUpper(shell.ID) + "_OK"
	lineEnd := "\r\n"
	if runtime.GOOS != "windows" {
		lineEnd = "\n"
	}
	// 等待 shell 初始化完成后再输入命令，避免部分 shell 丢弃过早的输入。
	time.Sleep(200 * time.Millisecond)
	if _, err := conn.Write([]byte("echo " + marker + lineEnd + "exit" + lineEnd)); err != nil {
		t.Fatalf("写入输入失败: %v", err)
	}

	deadline := time.Now().Add(20 * time.Second)
	for {
		mu.Lock()
		got := out.String()
		mu.Unlock()
		select {
		case exitErr := <-exited:
			_ = exitErr
			if !strings.Contains(got, marker) {
				t.Fatalf("shell 已退出但未收到回显输出，实际输出: %q", got)
			}
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 shell 退出超时，实际输出: %q", got)
		}
		time.Sleep(30 * time.Millisecond)
	}
}
