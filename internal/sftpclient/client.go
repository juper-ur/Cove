// Package sftpclient 基于 github.com/pkg/sftp 实现远程文件浏览与传输。
// 所有操作复用当前 SSH 会话已建立的底层连接，不重复认证。
package sftpclient

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/juper-ur/Cove/internal/domain"
)

// Client 包装 pkg/sftp 客户端，实现 domain.SFTPClient。
type Client struct {
	raw *sftp.Client
}

// New 在既有 SSH 客户端上打开 SFTP 子系统通道。
func New(sshClient *ssh.Client) (*Client, error) {
	if sshClient == nil {
		return nil, errors.New("SSH 客户端为空")
	}
	raw, err := sftp.NewClient(sshClient)
	if err != nil {
		return nil, fmt.Errorf("打开 SFTP 子系统失败（请确认服务端启用 sftp-server）: %w", err)
	}
	return &Client{raw: raw}, nil
}

func cleanRemote(remotePath string) string {
	if remotePath == "" {
		return "."
	}
	return path.Clean(remotePath)
}

// Getwd 返回远端登录用户的初始工作目录。
func (c *Client) Getwd() (string, error) {
	dir, err := c.raw.Getwd()
	if err != nil {
		return "", fmt.Errorf("获取远端当前目录失败: %w", err)
	}
	return dir, nil
}

// List 列出指定远端目录的直接子项。
func (c *Client) List(remotePath string) ([]domain.SFTPEntry, error) {
	dir := cleanRemote(remotePath)
	infos, err := c.raw.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取远端目录失败: %w", err)
	}
	entries := make([]domain.SFTPEntry, 0, len(infos))
	for _, info := range infos {
		entries = append(entries, domain.SFTPEntry{
			Name:    info.Name(),
			Path:    path.Join(dir, info.Name()),
			IsDir:   info.IsDir(),
			Size:    info.Size(),
			ModTime: info.ModTime().Format(time.RFC3339),
			Mode:    info.Mode().String(),
		})
	}
	return entries, nil
}

// Mkdir 在远端创建单个目录；父目录不存在时返回错误。
func (c *Client) Mkdir(remotePath string) error {
	if err := c.raw.Mkdir(cleanRemote(remotePath)); err != nil {
		return fmt.Errorf("创建远端目录失败: %w", err)
	}
	return nil
}

// Rename 重命名或移动远端文件/目录。
func (c *Client) Rename(oldPath, newPath string) error {
	if err := c.raw.Rename(cleanRemote(oldPath), cleanRemote(newPath)); err != nil {
		return fmt.Errorf("重命名远端条目失败: %w", err)
	}
	return nil
}

// Delete 删除远端文件、符号链接或空目录；非空目录会被拒绝，避免误删整棵目录树。
func (c *Client) Delete(remotePath string) error {
	target := cleanRemote(remotePath)
	info, err := c.raw.Lstat(target)
	if err != nil {
		return fmt.Errorf("读取远端条目信息失败: %w", err)
	}
	if info.IsDir() {
		if err := c.raw.RemoveDirectory(target); err != nil {
			return fmt.Errorf("删除远端目录失败（仅支持删除空目录，请先清空目录内容）: %w", err)
		}
		return nil
	}
	if err := c.raw.Remove(target); err != nil {
		return fmt.Errorf("删除远端文件失败: %w", err)
	}
	return nil
}

// Upload 将本地文件上传到远端目录，同名文件会被覆盖。
func (c *Client) Upload(localPath, remoteDir string) error {
	info, err := os.Stat(localPath)
	if err != nil {
		return fmt.Errorf("读取本地文件信息失败: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("暂不支持上传目录：%s", filepath.Base(localPath))
	}
	//nolint:gosec // 本地路径由用户在系统文件对话框中选择
	local, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("打开本地文件失败: %w", err)
	}
	defer func() { _ = local.Close() }()

	remotePath := path.Join(cleanRemote(remoteDir), filepath.Base(localPath))
	// pkg/sftp 的 OpenFile 不接受权限位参数，远端按服务端 umask 默认权限创建。
	remote, err := c.raw.OpenFile(remotePath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("创建远端文件失败: %w", err)
	}
	if _, err := io.Copy(remote, local); err != nil {
		_ = remote.Close()
		return fmt.Errorf("上传到 %s 失败: %w", remotePath, err)
	}
	if err := remote.Close(); err != nil {
		return fmt.Errorf("关闭远端文件失败: %w", err)
	}
	return nil
}

// Download 将远端文件下载到本地路径。
func (c *Client) Download(remotePath, localPath string) error {
	remote, err := c.raw.Open(cleanRemote(remotePath))
	if err != nil {
		return fmt.Errorf("打开远端文件失败: %w", err)
	}
	defer func() { _ = remote.Close() }()

	//nolint:gosec // 本地路径由用户在系统保存对话框中选择
	local, err := os.OpenFile(localPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("创建本地文件失败: %w", err)
	}
	if _, err := io.Copy(local, remote); err != nil {
		_ = local.Close()
		return fmt.Errorf("下载到 %s 失败: %w", localPath, err)
	}
	if err := local.Close(); err != nil {
		return fmt.Errorf("关闭本地文件失败: %w", err)
	}
	return nil
}

// Close 关闭 SFTP 通道，不关闭底层 SSH 连接。
func (c *Client) Close() error {
	if err := c.raw.Close(); err != nil {
		return fmt.Errorf("关闭 SFTP 通道失败: %w", err)
	}
	return nil
}
