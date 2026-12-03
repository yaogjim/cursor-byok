package bridge

import (
	"cursor/internal/appearance"
	"cursor/internal/buildinfo"
	"cursor/internal/client"
	"cursor/internal/loginitem"
	"cursor/internal/updater"
	"fmt"
	"os"
	"os/exec"
	goruntime "runtime"
	"sync"

	"github.com/leaanthony/u"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// WindowService 定义了当前模块中的 WindowService 类型。
type WindowService struct {
	app               *application.App
	updater           *updater.Manager
	appearanceTheme   string
	appearancePalette string
	mainWindow        *application.WebviewWindow
	modelConfigWindow *application.WebviewWindow
	mu                sync.RWMutex
}

// NewWindowService 用于处理与 NewWindowService 相关的逻辑。
func NewWindowService() *WindowService {
	return &WindowService{appearanceTheme: appearance.Light, appearancePalette: appearance.DefaultPalette}
}

func (s *WindowService) SetAppearanceTheme(theme, palette string) {
	s.mu.Lock()
	s.appearanceTheme = appearance.Resolve(theme)
	s.appearancePalette = appearance.NormalizePalette(palette)
	background := windowBackgroundColour(s.appearanceTheme, s.appearancePalette)
	windows := []*application.WebviewWindow{s.mainWindow, s.modelConfigWindow}
	s.mu.Unlock()

	for _, window := range windows {
		if window != nil {
			window.SetBackgroundColour(background)
		}
	}
}

// SetMainWindow 关联主窗口，使主题切换可以同步原生背景。
func (s *WindowService) SetMainWindow(window *application.WebviewWindow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mainWindow = window
}

// SetApp 用于处理与 SetApp 相关的逻辑。
func (s *WindowService) SetApp(app *application.App) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app = app
}

// SetUpdater 关联更新管理器，供前端手动触发检查更新。
func (s *WindowService) SetUpdater(manager *updater.Manager) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updater = manager
}

// GetAppVersion 返回当前应用版本号。
func (s *WindowService) GetAppVersion() string {
	return buildinfo.CurrentVersion()
}

// GetPlatform 返回当前操作系统标识，供前端按平台展示桌面设置项。
func (s *WindowService) GetPlatform() string {
	return goruntime.GOOS
}

// GetLoginItemStatus 返回登录项的系统实际状态。
func (s *WindowService) GetLoginItemStatus() string {
	return string(loginitem.CurrentStatus())
}

// SetLoginItemEnabled 注册或注销登录项，并返回操作后的系统状态。
func (s *WindowService) SetLoginItemEnabled(enabled bool) (string, error) {
	if err := loginitem.SetEnabled(enabled); err != nil {
		return string(loginitem.CurrentStatus()), err
	}
	return string(loginitem.CurrentStatus()), nil
}

// CheckForUpdates 触发一次手动检查更新。
func (s *WindowService) CheckForUpdates() {
	s.mu.RLock()
	manager := s.updater
	s.mu.RUnlock()
	if manager == nil {
		return
	}
	manager.CheckNow(true)
}

// DownloadAvailableUpdate 下载已由用户确认的新版本。
func (s *WindowService) DownloadAvailableUpdate() error {
	s.mu.RLock()
	manager := s.updater
	s.mu.RUnlock()
	if manager == nil {
		return fmt.Errorf("更新管理器未初始化")
	}
	return manager.DownloadAvailableUpdate()
}

// InstallReadyUpdate 安装当前已下载完成的更新。
func (s *WindowService) InstallReadyUpdate() error {
	s.mu.RLock()
	manager := s.updater
	s.mu.RUnlock()
	if manager == nil {
		return fmt.Errorf("更新管理器未初始化")
	}
	return manager.InstallReadyUpdate()
}

// OpenConfigWindow 打开本地设置目录。
func (s *WindowService) OpenConfigWindow() {
	_ = os.MkdirAll(client.ResolveSettingsRootPath(), 0o755)
	openDirectory(client.ResolveSettingsRootPath())
}

// OpenModelConfigWindow 打开模型配置独立窗口。如果窗口已存在则聚焦。
func (s *WindowService) OpenModelConfigWindow() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.app == nil {
		return
	}

	if s.modelConfigWindow != nil {
		s.modelConfigWindow.Show()
		s.modelConfigWindow.Focus()
		return
	}

	win := s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:               "模型配置",
		Width:               980,
		Height:              700,
		MinWidth:            980,
		MinHeight:           700,
		DisableResize:       false,
		Frameless:           goruntime.GOOS == "windows",
		URL:                 "/#/model-config",
		Hidden:              false,
		HideOnEscape:        false,
		MinimiseButtonState: application.ButtonEnabled,
		MaximiseButtonState: application.ButtonEnabled,
		CloseButtonState:    application.ButtonEnabled,
		BackgroundColour:    WindowBackgroundColour(s.appearanceTheme, s.appearancePalette),
		Mac: application.MacWindow{
			Backdrop:      application.MacBackdropLiquidGlass,
			DisableShadow: false,
			TitleBar: application.MacTitleBar{
				AppearsTransparent:   true,
				Hide:                 false,
				HideTitle:            true,
				FullSizeContent:      true,
				UseToolbar:           false,
				HideToolbarSeparator: true,
			},
			WebviewPreferences: application.MacWebviewPreferences{
				FullscreenEnabled:                   u.True,
				TextInteractionEnabled:              u.True,
				AllowsBackForwardNavigationGestures: u.False,
			},
		},
		Windows: application.WindowsWindow{
			HiddenOnTaskbar: false,
		},
	})

	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.modelConfigWindow = nil
	})

	s.modelConfigWindow = win
}

// OpenHistoryWindow 用于处理与 OpenHistoryWindow 相关的逻辑。
func (s *WindowService) OpenHistoryWindow() {
	_ = os.MkdirAll(client.ResolveLogsRootPath(), 0o755)
	openDirectory(client.ResolveLogsRootPath())
}

func WindowBackgroundColour(theme, palette string) application.RGBA {
	return windowBackgroundColour(appearance.Resolve(theme), appearance.NormalizePalette(palette))
}

func windowBackgroundColour(effectiveTheme, palette string) application.RGBA {
	if effectiveTheme == appearance.Dark {
		switch palette {
		case appearance.PaletteNuanbai:
			return application.RGBA{Red: 19, Green: 21, Blue: 17, Alpha: 255}
		case appearance.PaletteLengbai:
			return application.RGBA{Red: 15, Green: 20, Blue: 19, Alpha: 255}
		case appearance.PaletteZhongxing:
			return application.RGBA{Red: 16, Green: 19, Blue: 21, Alpha: 255}
		default:
			return application.RGBA{Red: 21, Green: 18, Blue: 14, Alpha: 255}
		}
	}
	switch palette {
	case appearance.PaletteNuanbai:
		return application.RGBA{Red: 246, Green: 245, Blue: 241, Alpha: 255}
	case appearance.PaletteLengbai:
		return application.RGBA{Red: 245, Green: 246, Blue: 243, Alpha: 255}
	case appearance.PaletteZhongxing:
		return application.RGBA{Red: 244, Green: 244, Blue: 241, Alpha: 255}
	default:
		return application.RGBA{Red: 247, Green: 243, Blue: 234, Alpha: 255}
	}
}

// openDirectory 用于处理与 openDirectory 相关的逻辑。
func openDirectory(path string) {
	if path == "" {
		return
	}
	switch goruntime.GOOS {
	case "darwin":
		_ = exec.Command("open", path).Start()
	case "windows":
		_ = exec.Command("explorer", path).Start()
	default:
		_ = exec.Command("xdg-open", path).Start()
	}
}
