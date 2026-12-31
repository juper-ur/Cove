package service

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// FileDialogs 抽象本机文件对话框，使服务层不直接依赖 Wails。
type FileDialogs interface {
	ChooseSavePath(defaultName string) (string, error)
	ChooseOpenPaths() ([]string, error)
}

// SelectedFile 表示通过系统对话框选择的本地文件，内容以 base64 传回前端。
type SelectedFile struct {
	Name         string `json:"name"`
	Size         int64  `json:"size"`
	LastModified int64  `json:"lastModified"`
	DataBase64   string `json:"dataBase64"`
}

// FileService 提供 ZMODEM 传输所需的本地文件选择、保存对话框与读取落盘能力。
type FileService struct {
	dialogs FileDialogs

	mu                sync.Mutex
	approvedSavePaths map[string]struct{}
}

// NewFileService 创建文件服务。
func NewFileService(dialogs FileDialogs) *FileService {
	return &FileService{dialogs: dialogs, approvedSavePaths: make(map[string]struct{})}
}

// ChooseSavePath 弹出系统保存对话框，返回用户选择的路径；取消时返回空字符串。
func (s *FileService) ChooseSavePath(defaultName string) (string, error) {
	if s.dialogs == nil {
		return "", errors.New("保存对话框未配置")
	}
	path, err := s.dialogs.ChooseSavePath(defaultName)
	if err != nil {
		return "", fmt.Errorf("选择保存路径失败: %w", err)
	}
	if path != "" {
		// 记录经用户确认的路径，后续 WriteFileBase64 只允许写入该路径，
		// 防止前端在未经对话框确认的情况下任意写本地文件。
		s.mu.Lock()
		s.approvedSavePaths[path] = struct{}{}
		s.mu.Unlock()
	}
	return path, nil
}

// OpenFiles 弹出系统多选文件对话框，读取所选文件内容并以 base64 返回。
func (s *FileService) OpenFiles() ([]SelectedFile, error) {
	if s.dialogs == nil {
		return nil, errors.New("打开文件对话框未配置")
	}
	paths, err := s.dialogs.ChooseOpenPaths()
	if err != nil {
		return nil, fmt.Errorf("选择本地文件失败: %w", err)
	}
	result := make([]SelectedFile, 0, len(paths))
	for _, path := range paths {
		file, err := readSelectedFile(path)
		if err != nil {
			return nil, err
		}
		result = append(result, file)
	}
	return result, nil
}

func readSelectedFile(path string) (SelectedFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return SelectedFile{}, fmt.Errorf("读取文件信息失败: %w", err)
	}
	if info.IsDir() {
		return SelectedFile{}, fmt.Errorf("不支持选择目录: %s", path)
	}
	//nolint:gosec // 路径由用户在系统文件对话框中选择，不接受远端主机传入
	raw, err := os.ReadFile(path)
	if err != nil {
		return SelectedFile{}, fmt.Errorf("读取所选文件失败: %w", err)
	}
	return SelectedFile{
		Name:         filepath.Base(path),
		Size:         info.Size(),
		LastModified: info.ModTime().UnixMilli(),
		DataBase64:   base64.StdEncoding.EncodeToString(raw),
	}, nil
}

// WriteFileBase64 将 base64 编码的原始字节写入用户选择的本地文件。
func (s *FileService) WriteFileBase64(path, dataB64 string) error {
	if path == "" {
		return errors.New("保存路径不能为空")
	}
	if !s.consumeApprovedSavePath(path) {
		return errors.New("保存路径未经系统保存对话框确认，已拒绝写入")
	}
	raw, err := base64.StdEncoding.DecodeString(dataB64)
	if err != nil {
		return fmt.Errorf("解码待保存文件失败: %w", err)
	}
	//nolint:gosec // 路径由用户在系统保存对话框中选择，不接受远端主机传入
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("写入本地文件失败: %w", err)
	}
	return nil
}

// consumeApprovedSavePath 校验并消费一次保存路径授权，避免路径授权被复用。
func (s *FileService) consumeApprovedSavePath(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.approvedSavePaths[path]; !ok {
		return false
	}
	delete(s.approvedSavePaths, path)
	return true
}
