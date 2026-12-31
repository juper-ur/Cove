package service

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"

	"github.com/juper-ur/Cove/internal/domain"
)

// sftpSessionOpener 抽象按会话打开 SFTP 通道的能力，便于服务层单元测试。
type sftpSessionOpener interface {
	OpenSFTP(sessionID string) (domain.SFTPClient, error)
}

// SFTPFileService 暴露当前 SSH 会话上的 SFTP 文件浏览与传输能力。
// 每个终端会话最多复用一个 SFTP 通道，会话断开时由底层连接统一关闭。
type SFTPFileService struct {
	manager sftpSessionOpener
	dialogs FileDialogs

	mu      sync.Mutex
	clients map[string]domain.SFTPClient
}

// NewSFTPFileService 创建 SFTP 文件服务。
func NewSFTPFileService(manager sftpSessionOpener, dialogs FileDialogs) *SFTPFileService {
	return &SFTPFileService{
		manager: manager,
		dialogs: dialogs,
		clients: make(map[string]domain.SFTPClient),
	}
}

// Open 为指定会话打开 SFTP 通道并返回远端初始工作目录。
func (s *SFTPFileService) Open(sessionID string) (string, error) {
	client, err := s.clientFor(sessionID)
	if err != nil {
		return "", err
	}
	dir, err := client.Getwd()
	if err != nil {
		return "", fmt.Errorf("获取远端当前目录失败: %w", err)
	}
	return dir, nil
}

// List 返回指定远端目录的条目列表。
func (s *SFTPFileService) List(sessionID, remotePath string) ([]domain.SFTPEntry, error) {
	client, err := s.clientFor(sessionID)
	if err != nil {
		return nil, err
	}
	entries, err := client.List(remotePath)
	if err != nil {
		return nil, fmt.Errorf("读取远端目录失败: %w", err)
	}
	return entries, nil
}

// Upload 弹出本地多选对话框，把所选文件上传到远端目录，返回已上传的文件名。
func (s *SFTPFileService) Upload(sessionID, remoteDir string) ([]string, error) {
	if s.dialogs == nil {
		return nil, errors.New("文件对话框未配置")
	}
	client, err := s.clientFor(sessionID)
	if err != nil {
		return nil, err
	}
	paths, err := s.dialogs.ChooseOpenPaths()
	if err != nil {
		return nil, fmt.Errorf("选择本地文件失败: %w", err)
	}
	uploaded := make([]string, 0, len(paths))
	for _, localPath := range paths {
		if uploadErr := client.Upload(localPath, remoteDir); uploadErr != nil {
			return uploaded, fmt.Errorf("上传 %s 失败: %w", path.Base(localPath), uploadErr)
		}
		uploaded = append(uploaded, path.Base(localPath))
	}
	return uploaded, nil
}

// Download 弹出保存对话框，把指定远端文件下载到本地，返回实际保存路径。
// 用户取消对话框时返回空字符串且不视为错误。
func (s *SFTPFileService) Download(sessionID, remotePath string) (string, error) {
	if s.dialogs == nil {
		return "", errors.New("文件对话框未配置")
	}
	if remotePath == "" {
		return "", errors.New("远端文件路径不能为空")
	}
	client, err := s.clientFor(sessionID)
	if err != nil {
		return "", err
	}
	localPath, err := s.dialogs.ChooseSavePath(path.Base(remotePath))
	if err != nil {
		return "", fmt.Errorf("选择保存路径失败: %w", err)
	}
	if localPath == "" {
		return "", nil
	}
	if err := client.Download(remotePath, localPath); err != nil {
		return "", fmt.Errorf("下载远端文件失败: %w", err)
	}
	return localPath, nil
}

// Mkdir 在远端父目录下创建新目录，名称限制为单个路径段。
func (s *SFTPFileService) Mkdir(sessionID, parentPath, name string) error {
	if err := validateEntryName(name); err != nil {
		return err
	}
	client, err := s.clientFor(sessionID)
	if err != nil {
		return err
	}
	if err := client.Mkdir(path.Join(parentPath, name)); err != nil {
		return fmt.Errorf("创建远端目录失败: %w", err)
	}
	return nil
}

// Rename 将远端条目重命名为同一目录下的新名称。
func (s *SFTPFileService) Rename(sessionID, remotePath, newName string) error {
	if remotePath == "" {
		return errors.New("远端路径不能为空")
	}
	if err := validateEntryName(newName); err != nil {
		return err
	}
	client, err := s.clientFor(sessionID)
	if err != nil {
		return err
	}
	if err := client.Rename(remotePath, path.Join(path.Dir(remotePath), newName)); err != nil {
		return fmt.Errorf("重命名远端条目失败: %w", err)
	}
	return nil
}

// Delete 删除远端文件、符号链接或空目录。
func (s *SFTPFileService) Delete(sessionID, remotePath string) error {
	cleaned := path.Clean(remotePath)
	if cleaned == "" || cleaned == "/" || cleaned == "." || cleaned == ".." {
		return errors.New("拒绝删除根目录或无效路径")
	}
	client, err := s.clientFor(sessionID)
	if err != nil {
		return err
	}
	if err := client.Delete(remotePath); err != nil {
		return fmt.Errorf("删除远端条目失败: %w", err)
	}
	return nil
}

// Close 关闭并移除指定会话的 SFTP 通道。
func (s *SFTPFileService) Close(sessionID string) error {
	s.mu.Lock()
	client, ok := s.clients[sessionID]
	if ok {
		delete(s.clients, sessionID)
	}
	s.mu.Unlock()
	if !ok {
		return nil
	}
	if err := client.Close(); err != nil {
		return fmt.Errorf("关闭 SFTP 通道失败: %w", err)
	}
	return nil
}

func (s *SFTPFileService) clientFor(sessionID string) (domain.SFTPClient, error) {
	if sessionID == "" {
		return nil, domain.ErrSessionNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if client, ok := s.clients[sessionID]; ok {
		return client, nil
	}
	client, err := s.manager.OpenSFTP(sessionID)
	if err != nil {
		return nil, fmt.Errorf("获取 SFTP 通道失败: %w", err)
	}
	s.clients[sessionID] = client
	return client, nil
}

func validateEntryName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("名称不能为空")
	}
	if name == "." || name == ".." {
		return errors.New("名称不能为单点或双点目录")
	}
	if strings.ContainsAny(name, "/\\\x00") {
		return errors.New("名称不能包含路径分隔符")
	}
	return nil
}
