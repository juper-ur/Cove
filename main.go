package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"

	"ssh-terminal/internal/adapter"
	"ssh-terminal/internal/service"
	"ssh-terminal/internal/session"
	"ssh-terminal/internal/sshclient"
	"ssh-terminal/internal/store"
	"ssh-terminal/internal/update"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var trayIcon []byte

// appActions 实现 service.WindowActions，把窗口操作委托给 Wails 应用实例。
// app 与 mainWindow 在 application.New 之后注入，避免循环依赖。
type appActions struct {
	app        *application.App
	mainWindow application.Window
}

func (a *appActions) OpenWindow() {
	if a.app == nil {
		return
	}
	a.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "SSH Terminal",
		Width:            1100,
		Height:           700,
		BackgroundColour: application.NewRGB(15, 17, 24),
		URL:              "/",
	})
}

func (a *appActions) ShowMainWindow() {
	if a.mainWindow != nil {
		a.mainWindow.Show()
		a.mainWindow.Focus()
	}
}

func (a *appActions) HideMainWindow() {
	if a.mainWindow != nil {
		a.mainWindow.Hide()
	}
}

func (a *appActions) Quit() {
	if a.app != nil {
		a.app.Quit()
	}
}

func main() {
	repo, err := store.NewJSONProfileRepository()
	if err != nil {
		log.Fatal(err)
	}
	creds, err := store.NewDPCredentialStore()
	if err != nil {
		log.Fatal(err)
	}
	publisher := &adapter.WailsPublisher{}
	connector := sshclient.NewCryptoConnector()
	manager := session.NewManager(connector, publisher)
	actions := &appActions{}

	profileService := service.NewProfileService(repo, creds)
	connectionService := service.NewConnectionService(manager, repo, connector, creds)
	windowService := service.NewWindowService(actions)
	updater, err := update.NewUpdater(&update.Options{
		CurrentVersion:  update.Version,
		Source:          update.NewGitHubSource(update.DefaultRepository),
		Notifier:        publisher,
		LaunchInstaller: update.LaunchInstaller,
		Quit:            actions.Quit,
	})
	if err != nil {
		log.Fatal(err)
	}
	updateService := service.NewUpdateService(updater)
	fileDialogs := adapter.NewWailsFileDialogs(nil)
	fileService := service.NewFileService(fileDialogs)

	app := application.New(application.Options{
		Name:        "ssh-terminal",
		Description: "Windows SSH Terminal Client",
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Services: []application.Service{
			application.NewService(profileService),
			application.NewService(connectionService),
			application.NewService(windowService),
			application.NewService(fileService),
			application.NewService(updateService),
		},
		OnShutdown: func() {
			// 应用退出前关闭所有 SSH 会话，避免远端残留 PTY 进程。
			manager.CloseAll()
		},
	})
	publisher.SetApp(app)
	fileDialogs.SetApp(app)
	actions.app = app

	mainWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "SSH Terminal",
		Width:            1280,
		Height:           800,
		MinWidth:         800,
		MinHeight:        500,
		BackgroundColour: application.NewRGB(15, 17, 24),
		URL:              "/",
	})
	actions.mainWindow = mainWindow

	setupMenu(app, actions)
	setupTray(app, actions)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func setupMenu(app *application.App, actions *appActions) {
	menu := app.NewMenu()
	fileMenu := menu.AddSubmenu("文件")
	fileMenu.Add("新建终端窗口").SetAccelerator("Ctrl+N").OnClick(func(_ *application.Context) {
		actions.OpenWindow()
	})
	fileMenu.AddSeparator()
	fileMenu.Add("隐藏到托盘").OnClick(func(_ *application.Context) {
		actions.HideMainWindow()
	})
	fileMenu.AddSeparator()
	fileMenu.Add("退出").SetAccelerator("Ctrl+Q").OnClick(func(_ *application.Context) {
		actions.Quit()
	})
	app.Menu.Set(menu)
}

func setupTray(app *application.App, actions *appActions) {
	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon)
	tray.SetTooltip("SSH Terminal")

	menu := app.NewMenu()
	menu.Add("显示主窗口").OnClick(func(_ *application.Context) {
		actions.ShowMainWindow()
	})
	menu.Add("新建终端窗口").OnClick(func(_ *application.Context) {
		actions.OpenWindow()
	})
	menu.AddSeparator()
	menu.Add("退出").OnClick(func(_ *application.Context) {
		actions.Quit()
	})
	tray.SetMenu(menu)
}
