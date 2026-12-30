package adapter

import (
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// WailsFileDialogs 使用 Wails 原生保存对话框选择本地路径。
type WailsFileDialogs struct {
	app *application.App
}

// NewWailsFileDialogs 创建对话框适配器；app 可在应用创建后通过 SetApp 注入。
func NewWailsFileDialogs(app *application.App) *WailsFileDialogs {
	return &WailsFileDialogs{app: app}
}

// SetApp 在应用实例创建后绑定对话框管理器。
func (d *WailsFileDialogs) SetApp(app *application.App) {
	d.app = app
}

// ChooseSavePath 弹出保存对话框并返回用户选择的路径；取消时返回空字符串。
func (d *WailsFileDialogs) ChooseSavePath(defaultName string) (string, error) {
	if d.app == nil {
		return "", nil
	}
	path, err := d.app.Dialog.SaveFile().SetFilename(defaultName).PromptForSingleSelection()
	if err != nil {
		return "", fmt.Errorf("打开保存对话框失败: %w", err)
	}
	return path, nil
}

// ChooseOpenPaths 弹出多选文件对话框并返回用户选择的路径；取消时返回空列表。
func (d *WailsFileDialogs) ChooseOpenPaths() ([]string, error) {
	if d.app == nil {
		return nil, nil
	}
	paths, err := d.app.Dialog.OpenFile().PromptForMultipleSelection()
	if err != nil {
		return nil, fmt.Errorf("打开文件选择对话框失败: %w", err)
	}
	return paths, nil
}

// ChooseDirectory 弹出目录选择对话框并返回用户选择的目录；取消时返回空字符串。
func (d *WailsFileDialogs) ChooseDirectory(title string) (string, error) {
	if d.app == nil {
		return "", nil
	}
	path, err := d.app.Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		SetTitle(title).
		PromptForSingleSelection()
	if err != nil {
		return "", fmt.Errorf("打开目录选择对话框失败: %w", err)
	}
	return path, nil
}
