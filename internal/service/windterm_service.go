package service

import (
	"errors"
	"fmt"

	"github.com/juper-ur/Cove/internal/domain"
	"github.com/juper-ur/Cove/internal/windterm"
)

// DirectoryChooser 抽象原生目录选择对话框，使服务层不直接依赖 Wails。
type DirectoryChooser interface {
	ChooseDirectory(title string) (string, error)
}

// WindTermService 暴露 WindTerm 导入向导所需的目录选择、扫描与导入操作。
type WindTermService struct {
	importer *windterm.Importer
	chooser  DirectoryChooser
}

// NewWindTermService 创建 WindTerm 导入服务。
func NewWindTermService(importer *windterm.Importer, chooser DirectoryChooser) *WindTermService {
	return &WindTermService{importer: importer, chooser: chooser}
}

// ChooseFolder 弹出原生目录选择对话框，返回所选目录；取消时返回空字符串。
func (s *WindTermService) ChooseFolder() (string, error) {
	if s.chooser == nil {
		return "", errors.New("目录选择对话框未配置")
	}
	path, err := s.chooser.ChooseDirectory("选择 WindTerm 数据目录（.wind 或安装目录）")
	if err != nil {
		return "", fmt.Errorf("选择 WindTerm 目录失败: %w", err)
	}
	return path, nil
}

// Scan 扫描所选目录并返回会话预览，结果不包含任何口令或密文。
func (s *WindTermService) Scan(folder string) (domain.WindTermScanResult, error) {
	if s.importer == nil {
		return domain.WindTermScanResult{}, errors.New("WindTerm 导入器未配置")
	}
	result, err := s.importer.Scan(folder)
	if err != nil {
		return domain.WindTermScanResult{}, fmt.Errorf("扫描 WindTerm 数据失败: %w", err)
	}
	return result, nil
}

// Import 执行导入并返回不含明文口令的汇总报告。
func (s *WindTermService) Import(opts domain.WindTermImportOptions) (domain.WindTermImportReport, error) {
	if s.importer == nil {
		return domain.WindTermImportReport{}, errors.New("WindTerm 导入器未配置")
	}
	report, err := s.importer.Import(opts)
	if err != nil {
		return domain.WindTermImportReport{}, fmt.Errorf("导入 WindTerm 会话失败: %w", err)
	}
	return report, nil
}
