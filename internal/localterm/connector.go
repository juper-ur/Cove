package localterm

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/aymanbagabas/go-pty"

	"github.com/juper-ur/Cove/internal/domain"
)

const (
	defaultShellCols = 120
	defaultShellRows = 30
	shellReadBuffer  = 4096
)

// Connector 启动本地伪终端 shell，实现 domain.LocalShellConnector。
type Connector struct{}

// NewConnector 创建本地 shell 连接器。
func NewConnector() *Connector {
	return &Connector{}
}

// AvailableShells 返回当前平台可用的 shell，仅暴露 ID 与显示名称。
func (c *Connector) AvailableShells() []domain.LocalShell {
	return toShells(availableSpecs())
}

// Start 在伪终端中启动指定 shell，后台转发输出并在进程退出时回调 onExit。
// ctx 仅用于启动前检查取消状态，shell 生命周期由返回的连接控制。
func (c *Connector) Start(
	ctx context.Context,
	shellID string,
	onOutput func([]byte),
	onExit func(error),
) (domain.SSHConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("启动本地终端已取消: %w", err)
	}
	spec, ok := findSpec(shellID)
	if !ok {
		return nil, domain.ErrLocalShellNotFound
	}
	return startShell(spec, onOutput, onExit)
}

func startShell(spec shellSpec, onOutput func([]byte), onExit func(error)) (domain.SSHConnection, error) {
	p, err := pty.New()
	if err != nil {
		return nil, fmt.Errorf("创建本地伪终端失败: %w", err)
	}
	//nolint:gosec // 启动路径来自平台白名单探测结果，不接受外部输入
	cmd := p.Command(spec.Path, spec.Args...)
	cmd.Env = shellEnv()
	if home, err := os.UserHomeDir(); err == nil {
		// 本地终端与系统终端一致，默认从用户主目录启动。
		cmd.Dir = home
	}
	if err := cmd.Start(); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("启动 %s 失败: %w", spec.Name, err)
	}
	// 初始尺寸失败不影响使用，前端打开终端后会立即按实际尺寸重新同步。
	_ = p.Resize(defaultShellCols, defaultShellRows)

	conn := &localConnection{pty: p, cmd: cmd, onOutput: onOutput, onExit: onExit}
	conn.readWG.Add(1)
	go conn.readLoop()
	go conn.waitLoop()
	return conn, nil
}

// shellEnv 复制当前环境变量并统一设置终端类型，保证颜色与宽字符正常渲染。
func shellEnv() []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(name, "TERM") || strings.EqualFold(name, "COLORTERM") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
}

// localConnection 把伪终端读写与子进程生命周期适配为 domain.SSHConnection。
type localConnection struct {
	pty      pty.Pty
	cmd      *pty.Cmd
	onOutput func([]byte)
	onExit   func(error)

	readWG       sync.WaitGroup
	closePtyOnce sync.Once
	closeOnce    sync.Once
}

// readLoop 持续读取伪终端输出并回调上层，PTY 关闭后退出。
func (c *localConnection) readLoop() {
	defer c.readWG.Done()
	buf := make([]byte, shellReadBuffer)
	for {
		n, err := c.pty.Read(buf)
		if n > 0 && c.onOutput != nil {
			// onOutput 在返回前完成编码，可安全复用缓冲区。
			c.onOutput(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// waitLoop 等待子进程退出，随后关闭 PTY 解除读阻塞并通知上层。
func (c *localConnection) waitLoop() {
	err := c.cmd.Wait()
	c.closePty()
	c.readWG.Wait()
	if c.onExit != nil {
		c.onExit(err)
	}
}

func (c *localConnection) closePty() {
	c.closePtyOnce.Do(func() {
		_ = c.pty.Close()
	})
}

// Write 将键盘输入写入本地伪终端。
func (c *localConnection) Write(data []byte) (int, error) {
	n, err := c.pty.Write(data)
	if err != nil {
		return n, fmt.Errorf("写入本地终端失败: %w", err)
	}
	return n, nil
}

// Resize 同步终端行列数到本地伪终端；go-pty 参数顺序为宽（列）、高（行）。
func (c *localConnection) Resize(cols, rows uint16) error {
	if err := c.pty.Resize(int(cols), int(rows)); err != nil {
		return fmt.Errorf("同步本地终端尺寸失败: %w", err)
	}
	return nil
}

// Close 终止 shell 进程并关闭伪终端，幂等可重复调用。
func (c *localConnection) Close() error {
	c.closeOnce.Do(func() {
		if c.cmd.Process != nil {
			// 进程可能已自然退出，终止失败可忽略。
			_ = c.cmd.Process.Kill()
		}
		c.closePty()
		c.readWG.Wait()
	})
	return nil
}
