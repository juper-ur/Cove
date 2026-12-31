package sshclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/juper-ur/Cove/internal/domain"
)

// InspectHostKey 只完成密钥交换以获取服务端主机密钥指纹，不发送任何用户凭据。
// 返回值明确区分「首次未知」与「密钥已变更」，避免把中间人攻击误当成新主机。
func (c *CryptoConnector) InspectHostKey(
	ctx context.Context,
	profile *domain.HostProfile,
) (domain.HostKeyInfo, error) {
	if err := profile.Validate(); err != nil {
		return domain.HostKeyInfo{}, fmt.Errorf("校验主机配置失败: %w", err)
	}
	addr := net.JoinHostPort(profile.Host, strconv.Itoa(profile.Port))
	key, err := c.fetchHostKey(ctx, addr)
	if err != nil {
		return domain.HostKeyInfo{}, err
	}
	info := domain.HostKeyInfo{
		Address:     addr,
		Fingerprint: ssh.FingerprintSHA256(key),
		KeyType:     key.Type(),
	}

	knownHostsFile, err := c.ensureKnownHostsFile()
	if err != nil {
		return domain.HostKeyInfo{}, err
	}
	callback, err := knownhosts.New(knownHostsFile)
	if err != nil {
		return domain.HostKeyInfo{}, fmt.Errorf("加载 known_hosts 失败: %w", err)
	}
	if err := callback(addr, &net.TCPAddr{}, key); err != nil {
		var keyErr *knownhosts.KeyError
		if errors.As(err, &keyErr) && len(keyErr.Want) > 0 {
			info.Changed = true
			return info, nil
		}
		info.Known = false
		return info, nil
	}
	info.Known = true
	return info, nil
}

// TrustHostKey 在用户确认指纹后把主机密钥追加到 known_hosts；
// 若检测到密钥已变更则拒绝写入，强制人工排查，防止覆盖既有可信条目。
func (c *CryptoConnector) TrustHostKey(
	ctx context.Context,
	profile *domain.HostProfile,
) (domain.HostKeyInfo, error) {
	info, err := c.InspectHostKey(ctx, profile)
	if err != nil {
		return domain.HostKeyInfo{}, err
	}
	if info.Changed {
		return info, errors.New("远端主机密钥与 known_hosts 不一致，拒绝覆盖，请人工核对")
	}
	if info.Known {
		return info, nil
	}

	key, err := c.fetchHostKey(ctx, info.Address)
	if err != nil {
		return domain.HostKeyInfo{}, err
	}
	// 确认期间再次抓取密钥后必须核对指纹与用户确认时一致，
	// 防止两次 TCP 连接期间服务端密钥被替换而写入未经确认的密钥。
	if got := ssh.FingerprintSHA256(key); got != info.Fingerprint {
		return domain.HostKeyInfo{}, errors.New("主机密钥在确认期间发生变化，已取消写入 known_hosts")
	}
	line := knownhosts.Line([]string{info.Address}, key)
	knownHostsFile, err := c.ensureKnownHostsFile()
	if err != nil {
		return domain.HostKeyInfo{}, err
	}
	//nolint:gosec // 路径由用户配置目录与固定文件名构造，不接受外部输入
	existing, err := os.ReadFile(knownHostsFile)
	if err != nil {
		return domain.HostKeyInfo{}, fmt.Errorf("读取 known_hosts 失败: %w", err)
	}
	if strings.Contains(string(existing), line) {
		info.Known = true
		return info, nil
	}

	//nolint:gosec // 仅向用户配置目录下的 known_hosts 追加已确认的主机密钥行
	file, err := os.OpenFile(knownHostsFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return domain.HostKeyInfo{}, fmt.Errorf("打开 known_hosts 失败: %w", err)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.WriteString(line + "\n"); err != nil {
		return domain.HostKeyInfo{}, fmt.Errorf("写入 known_hosts 失败: %w", err)
	}
	info.Known = true
	return info, nil
}

// fetchHostKey 建立 TCP 连接并完成 SSH 密钥交换，仅捕获服务端公钥。
// 不提供认证方法，因此 NewClientConn 会在认证阶段返回错误，此时公钥已获取。
func (c *CryptoConnector) fetchHostKey(ctx context.Context, addr string) (ssh.PublicKey, error) {
	dialer := net.Dialer{Timeout: c.timeout}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, formatDialError(addr, err)
	}
	defer func() { _ = rawConn.Close() }()
	if err := rawConn.SetDeadline(time.Now().Add(c.timeout)); err != nil {
		return nil, fmt.Errorf("设置密钥交换超时失败: %w", err)
	}

	var captured ssh.PublicKey
	_, _, _, err = ssh.NewClientConn(rawConn, addr, &ssh.ClientConfig{
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			captured = key
			return nil
		},
		Timeout: c.timeout,
	})
	if captured == nil {
		if err != nil {
			return nil, fmt.Errorf("获取服务端主机密钥失败: %w", err)
		}
		return nil, errors.New("服务端未提供主机密钥")
	}
	return captured, nil
}
