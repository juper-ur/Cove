// Package sshclient 基于 golang.org/x/crypto/ssh 实现 SSH 连接器。
package sshclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/juper-ur/Cove/internal/domain"
	"github.com/juper-ur/Cove/internal/sftpclient"
	"github.com/juper-ur/Cove/internal/store"
)

const (
	defaultCols      = 100
	defaultRows      = 30
	defaultTimeout   = 15 * time.Second
	outputBufferSize = 4096
)

// CryptoConnector 使用标准 crypto/ssh 建立连接并执行 known_hosts 校验。
type CryptoConnector struct {
	knownHostsPath func() (string, error)
	timeout        time.Duration
}

// NewCryptoConnector 创建使用用户配置目录 known_hosts 的连接器。
func NewCryptoConnector() *CryptoConnector {
	return &CryptoConnector{
		knownHostsPath: store.KnownHostsPath,
		timeout:        defaultTimeout,
	}
}

// NewCryptoConnectorWithKnownHosts 允许注入 known_hosts 路径，便于测试。
func NewCryptoConnectorWithKnownHosts(pathFunc func() (string, error)) *CryptoConnector {
	return &CryptoConnector{
		knownHostsPath: pathFunc,
		timeout:        defaultTimeout,
	}
}

// Connect 建立 SSH 连接、申请 PTY 并启动 shell。
// 输出通过 onOutput 回调异步推送；回调由后台 goroutine 调用，需线程安全。
func (c *CryptoConnector) Connect(
	ctx context.Context,
	profile *domain.HostProfile,
	cred domain.Credential,
	onOutput func([]byte),
) (domain.SSHConnection, error) {
	if err := profile.Validate(); err != nil {
		return nil, fmt.Errorf("校验主机配置失败: %w", err)
	}
	client, err := c.dialSSHClient(ctx, profile, cred)
	if err != nil {
		return nil, err
	}
	session, pipes, err := startShell(client)
	if err != nil {
		_ = client.Close()
		return nil, err
	}

	conn := &cryptoConnection{
		client:        client,
		session:       session,
		stdin:         pipes.stdin,
		stopKeepalive: make(chan struct{}),
	}
	// stdout 与 stderr 各自独立 pump，Close 会等待两者退出，
	// 确保会话销毁后不会再向前端推送迟到的输出事件。
	conn.wg.Add(2)
	go pumpOutput(pipes.stdout, onOutput, &conn.wg)
	go pumpOutput(pipes.stderr, onOutput, &conn.wg)
	go keepAlive(client, conn.stopKeepalive)
	return conn, nil
}

// dialSSHClient 完成认证材料构造、known_hosts 校验与 SSH 握手。
func (c *CryptoConnector) dialSSHClient(
	ctx context.Context,
	profile *domain.HostProfile,
	cred domain.Credential,
) (*ssh.Client, error) {
	authMethods, err := buildAuthMethods(profile, cred)
	if err != nil {
		return nil, err
	}
	// 使用 known_hosts 校验服务端主机密钥，首次连接的未知主机直接拒绝，
	// 避免中间人攻击；用户可先通过指纹核对后把条目加入 known_hosts。
	knownHostsFile, err := c.ensureKnownHostsFile()
	if err != nil {
		return nil, err
	}
	hostKeyCallback, err := knownhosts.New(knownHostsFile)
	if err != nil {
		return nil, fmt.Errorf("加载 known_hosts 失败: %w", err)
	}

	addr := net.JoinHostPort(profile.Host, strconv.Itoa(profile.Port))
	dialer := net.Dialer{Timeout: c.timeout}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, formatDialError(addr, err)
	}
	// 握手阶段单独设置截止时间，避免服务端无响应时永久阻塞；
	// 握手完成后清除该截止时间，长连接不受此限制。
	if err := rawConn.SetDeadline(time.Now().Add(c.timeout)); err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("设置握手超时失败: %w", err)
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(rawConn, addr, &ssh.ClientConfig{
		User:            profile.Username,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         c.timeout,
	})
	if err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("SSH 握手失败: %w", err)
	}
	if err := rawConn.SetDeadline(time.Time{}); err != nil {
		_ = sshConn.Close()
		_ = rawConn.Close()
		return nil, fmt.Errorf("清除握手超时失败: %w", err)
	}
	return ssh.NewClient(sshConn, chans, reqs), nil
}

type shellPipes struct {
	stdin  io.WriteCloser
	stdout io.Reader
	stderr io.Reader
}

// startShell 申请 PTY 与初始窗口尺寸并启动远端 shell。
func startShell(client *ssh.Client) (*ssh.Session, *shellPipes, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, nil, fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty("xterm-256color", defaultRows, defaultCols, modes); err != nil {
		_ = session.Close()
		return nil, nil, fmt.Errorf("申请 PTY 失败: %w", err)
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		return nil, nil, fmt.Errorf("获取标准输入管道失败: %w", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		return nil, nil, fmt.Errorf("获取标准输出管道失败: %w", err)
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		_ = session.Close()
		return nil, nil, fmt.Errorf("获取标准错误管道失败: %w", err)
	}
	if err := session.Shell(); err != nil {
		_ = session.Close()
		return nil, nil, fmt.Errorf("启动远端 shell 失败: %w", err)
	}
	return session, &shellPipes{stdin: stdin, stdout: stdout, stderr: stderr}, nil
}

func buildAuthMethods(profile *domain.HostProfile, cred domain.Credential) ([]ssh.AuthMethod, error) {
	switch profile.AuthMethod {
	case domain.AuthPassword:
		if cred.Password == "" {
			return nil, errors.New("口令为空")
		}
		return []ssh.AuthMethod{ssh.Password(cred.Password)}, nil
	case domain.AuthPrivateKey:
		//nolint:gosec // 私钥路径由用户显式配置，仅读取用户指定的本地文件
		keyBytes, err := os.ReadFile(profile.KeyPath)
		if err != nil {
			return nil, fmt.Errorf("读取私钥失败: %w", err)
		}
		var signer ssh.Signer
		if cred.PrivateKeyPassphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(cred.PrivateKeyPassphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(keyBytes)
		}
		if err != nil {
			return nil, fmt.Errorf("解析私钥失败: %w", err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	default:
		return nil, domain.ErrInvalidProfile
	}
}

// formatDialError 把底层网络错误转换为更易理解的连接错误提示。
// 超时是最常见场景，单独给出中文说明；其他错误保留原始原因便于排查。
func formatDialError(addr string, err error) error {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("连接 %s 超时，请检查主机地址、端口或网络是否可达", addr)
	}
	return fmt.Errorf("连接 %s 失败: %w", addr, err)
}

// ensureKnownHostsFile 确保 known_hosts 文件存在，避免 knownhosts.New 因文件缺失而报错。
func (c *CryptoConnector) ensureKnownHostsFile() (string, error) {
	path, err := c.knownHostsPath()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		//nolint:gosec // 路径由用户配置目录与固定文件名构造，不接受外部输入
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			return "", fmt.Errorf("创建 known_hosts 失败: %w", err)
		}
	} else if err != nil {
		return "", fmt.Errorf("检查 known_hosts 失败: %w", err)
	}
	return path, nil
}

// pumpOutput 持续读取远端字节流并回调上层，遇到 EOF 或读取错误即结束。
func pumpOutput(reader io.Reader, onOutput func([]byte), wg *sync.WaitGroup) {
	defer wg.Done()
	buf := make([]byte, outputBufferSize)
	for {
		n, err := reader.Read(buf)
		if n > 0 && onOutput != nil {
			onOutput(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

type cryptoConnection struct {
	client        *ssh.Client
	session       *ssh.Session
	stdin         io.WriteCloser
	stopKeepalive chan struct{}

	sftpMu      sync.Mutex
	sftpClients []domain.SFTPClient
	closed      bool

	closeOnce sync.Once
	closeErr  error
	wg        sync.WaitGroup
}

// keepAlive 周期性发送 SSH 保活请求，及时发现断链并维持 NAT/防火墙映射。
func keepAlive(client *ssh.Client, stop <-chan struct{}) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			// 服务端不支持该请求时返回错误，视为链路不可用并退出保活循环。
			if _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
				return
			}
		}
	}
}

// Write 将前端键盘输入写入远端标准输入。
func (c *cryptoConnection) Write(data []byte) (int, error) {
	n, err := c.stdin.Write(data)
	if err != nil {
		return n, fmt.Errorf("写入 SSH 标准输入失败: %w", err)
	}
	return n, nil
}

// Resize 通知远端 PTY 窗口尺寸变化；x/crypto/ssh 的参数顺序为高(行)、宽(列)。
func (c *cryptoConnection) Resize(cols, rows uint16) error {
	if err := c.session.WindowChange(int(rows), int(cols)); err != nil {
		return fmt.Errorf("同步远端窗口尺寸失败: %w", err)
	}
	return nil
}

// OpenSFTP 在已有 SSH 连接上打开独立 SFTP 通道，并登记以便会话关闭时一起释放。
func (c *cryptoConnection) OpenSFTP() (domain.SFTPClient, error) {
	c.sftpMu.Lock()
	defer c.sftpMu.Unlock()
	if c.closed {
		return nil, errors.New("SSH 会话已关闭")
	}
	client, err := sftpclient.New(c.client)
	if err != nil {
		return nil, fmt.Errorf("创建 SFTP 客户端失败: %w", err)
	}
	c.sftpClients = append(c.sftpClients, client)
	return client, nil
}

// Close 按「输入管道 → 会话 → SFTP 通道 → 客户端 → 等待输出 goroutine」顺序关闭，
// 避免底层连接先关闭导致输出泵提前退出或事件乱序。
func (c *cryptoConnection) Close() error {
	c.closeOnce.Do(func() {
		close(c.stopKeepalive)
		_ = c.stdin.Close()
		_ = c.session.Close()
		c.sftpMu.Lock()
		c.closed = true
		sftpClients := c.sftpClients
		c.sftpClients = nil
		c.sftpMu.Unlock()
		for _, client := range sftpClients {
			_ = client.Close()
		}
		_ = c.client.Close()
		c.wg.Wait()
	})
	return c.closeErr
}
