package main

import (
	"embed"
	"log"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/juper-ur/Cove/internal/adapter"
	"github.com/juper-ur/Cove/internal/domain"
	"github.com/juper-ur/Cove/internal/localterm"
	"github.com/juper-ur/Cove/internal/security"
	"github.com/juper-ur/Cove/internal/service"
	"github.com/juper-ur/Cove/internal/session"
	"github.com/juper-ur/Cove/internal/sshclient"
	"github.com/juper-ur/Cove/internal/store"
	"github.com/juper-ur/Cove/internal/update"
	"github.com/juper-ur/Cove/internal/windterm"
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
		Title:            "Cove",
		Width:            1100,
		Height:           700,
		Frameless:        true,
		DisableResize:    true,
		BackgroundColour: application.NewRGB(15, 17, 24),
		URL:              "/",
	})
}

func (a *appActions) ShowMainWindow() {
	if a.mainWindow != nil {
		// 从最小化/托盘恢复并置前，供托盘菜单与第二实例唤起复用。
		if a.mainWindow.IsMinimised() {
			a.mainWindow.UnMinimise()
		}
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
	settingsRepo, err := store.NewJSONSettingsRepository()
	if err != nil {
		log.Fatal(err)
	}
	creds, closeCreds := openCredentialStore()
	publisher := &adapter.WailsPublisher{}
	connector := sshclient.NewCryptoConnector()
	manager := session.NewManager(connector, publisher)
	manager.SetLocalConnector(localterm.NewConnector())
	actions := &appActions{}

	fileDialogs := adapter.NewWailsFileDialogs(nil)
	profileService := service.NewProfileService(repo, creds)
	settingsService := service.NewSettingsService(settingsRepo)
	connectionService := service.NewConnectionService(manager, repo, connector, creds)
	localTerminalService := service.NewLocalTerminalService(manager)
	windowService := service.NewWindowService(actions)
	fileService := service.NewFileService(fileDialogs)
	windtermService := service.NewWindTermService(windterm.NewImporter(repo, creds), fileDialogs)
	sftpService := service.NewSFTPFileService(manager, fileDialogs)
	updater, err := update.NewUpdater(&update.Options{
		CurrentVersion:  update.Version,
		Source:          update.NewGitHubSource(update.DefaultRepository),
		Notifier:        publisher,
		LaunchInstaller: update.LaunchInstaller,
		Quit:            actions.Quit,
	})
	if err != nil {
		closeCreds()
		log.Fatal(err)
	}
	updateService := service.NewUpdateService(updater)

	app := application.New(application.Options{
		Name:        "cove",
		Description: "Cove — 轻量 SSH 与本地终端客户端",
		// 单实例运行：避免多个进程并发写 profiles.json 与 vault.db，
		// 重复启动时将已有主窗口唤起并退出新进程。
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "cove",
			OnSecondInstanceLaunch: func(_ application.SecondInstanceData) {
				actions.ShowMainWindow()
			},
			ExitCode: 0,
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Services: []application.Service{
			application.NewService(profileService),
			application.NewService(settingsService),
			application.NewService(connectionService),
			application.NewService(localTerminalService),
			application.NewService(windowService),
			application.NewService(fileService),
			application.NewService(updateService),
			application.NewService(windtermService),
			application.NewService(sftpService),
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
		Title:            "Cove",
		Width:            1280,
		Height:           800,
		MinWidth:         800,
		MinHeight:        500,
		Frameless:        true,
		DisableResize:    true,
		BackgroundColour: application.NewRGB(15, 17, 24),
		URL:              "/",
	})
	actions.mainWindow = mainWindow

	setupMenu(app, actions)
	setupTray(app, actions)

	if err := app.Run(); err != nil {
		closeCreds()
		log.Fatal(err)
	}
	closeCreds()
}

// openCredentialStore 优先打开基于系统钥匙串的凭据保险库；
// 钥匙串不可用时回退到旧版 DPAPI 存储，保证应用仍可启动。
// 返回的清理函数用于在退出时关闭保险库并清零内存密钥。
func openCredentialStore() (credStore domain.CredentialStore, cleanup func()) {
	dir, err := store.ConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	vault, err := security.OpenVault(filepath.Join(dir, "vault.db"), security.KeyringKeyProvider{})
	if err != nil {
		log.Printf("警告：初始化凭据保险库失败，回退到 DPAPI 存储: %v", err)
		dpapi, dpErr := store.NewDPCredentialStore()
		if dpErr != nil {
			log.Fatal(dpErr)
		}
		return dpapi, func() {}
	}
	migrated, migrateErr := store.MigrateLegacyCredentials(vault)
	if migrateErr != nil {
		log.Printf("警告：迁移旧版 DPAPI 凭据失败（旧文件已保留）: %v", migrateErr)
	} else if migrated > 0 {
		log.Printf("已将 %d 条旧版 DPAPI 凭据迁移到凭据保险库", migrated)
	}
	return vault, func() { _ = vault.Close() }
}

func setupMenu(app *application.App, actions *appActions) {
	menu := app.NewMenu()
	fileMenu := menu.AddSubmenu("文件")
	fileMenu.Add("新建终端窗口").SetAccelerator("CmdOrCtrl+N").OnClick(func(_ *application.Context) {
		actions.OpenWindow()
	})
	fileMenu.AddSeparator()
	fileMenu.Add("隐藏到托盘").OnClick(func(_ *application.Context) {
		actions.HideMainWindow()
	})
	fileMenu.AddSeparator()
	fileMenu.Add("退出").SetAccelerator("CmdOrCtrl+Q").OnClick(func(_ *application.Context) {
		actions.Quit()
	})
	app.Menu.Set(menu)
}

func setupTray(app *application.App, actions *appActions) {
	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon)
	tray.SetTooltip("Cove")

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
