// Swara is a desktop music player for local lossless files and Spotify.
//
// Package main is the application shell: the window, the macOS menu bar, the
// asset server and the small AppService the interface uses to talk to the
// window. Everything about music lives under internal/ and plugs in through
// wire (see wiring.go).
package main

import (
	"embed"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/azvyae/swara/internal/core"
)

// The built interface. `wails3 build` (or `bun run build` in frontend/) fills
// frontend/dist before the Go build embeds it.
//
//go:embed all:frontend/dist
var assets embed.FS

// Build-time values, set by the Taskfile with
//
//	-ldflags "-X main.version=<version> -X main.commit=<short hash>"
//
// The version comes from build/config.yml, the commit from git.
var (
	version = "0.0.0-dev"
	commit  = ""
)

const (
	appName        = "Swara"
	appID          = "dev.azvya.swara"
	appDescription = "Lossless music player for Spotify and local files"

	defaultWidth  = 1180
	defaultHeight = 760
	minWidth      = 880
	minHeight     = 560
)

// menuEvent is the Wails event every non-standard menu item emits. Its data is
// one of the strings in menuActions (menu.go); the interface listens for it.
const menuEvent = "menu"

func init() {
	// Registered events get a typed API in the generated bindings and are
	// checked when emitted.
	application.RegisterEvent[string](menuEvent)
	application.RegisterEvent[menuState](menuStateEvent)
}

func main() {
	logger := newLogger()
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("swara stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	started := time.Now()
	debug := os.Getenv("SWARA_DEBUG") != ""

	// Handlers registered on routes answer before the embedded interface, so
	// "/artwork/<key>" never falls through to index.html.
	routes := http.NewServeMux()

	var window *application.WebviewWindow

	app := application.New(application.Options{
		Name:        appName,
		Description: appDescription,
		Logger:      wailsLogger(),
		Assets: application.AssetOptions{
			Handler:    application.AssetFileServerFS(assets),
			Middleware: routesFirst(routes),
			// Every artwork request would otherwise be logged.
			DisableLogging: !debug,
		},
		Flags: map[string]any{
			// What is behind the page: "glass" (macOS material), "mica"
			// (Windows 11) or "solid". The interface may leave its sidebar
			// transparent for the first two.
			"backdrop": backdropKind(),
		},
		Mac: application.MacOptions{
			// One window: closing it ends the app, as the HIG asks of
			// single-window apps.
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		Linux: application.LinuxOptions{
			// Also becomes the Wayland app_id and the X11 class, which must
			// match dev.azvya.swara.desktop for the dock to show the icon.
			ApplicationID: appID,
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: appID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				logger.Info("started a second time, raising the window")
				raise(window)
			},
		},
	})

	state := loadWindowState(logger)
	window = app.Window.NewWithOptions(windowOptions(state))
	state.track(window)
	keepTitle(window, appName)

	// The page has loaded and its runtime has called back: the first moment
	// the interface can be used. Logged to keep the start-up budget honest.
	var ready sync.Once
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		ready.Do(func() {
			logger.Info("interface ready", "after", time.Since(started).Round(time.Millisecond).String())
		})
	})

	// The background shows until the page paints, and again while a resize
	// outruns the page, so it follows the system appearance.
	app.Event.OnApplicationEvent(events.Common.ThemeChanged, func(e *application.ApplicationEvent) {
		if backdropKind() == backdropSolid {
			window.SetBackgroundColour(windowBackground(e.Context().IsDarkMode()))
		}
	})

	app.RegisterService(application.NewService(&AppService{
		info: core.AppInfo{
			Name:    appName,
			Version: version,
			Commit:  commit,
			OS:      runtime.GOOS,
			Arch:    runtime.GOARCH,
		},
		openURL: app.Browser.OpenURL,
		window:  window,
	}))

	if runtime.GOOS == "darwin" {
		// Windows and Linux have no menu bar: the interface owns every
		// command there.
		bar := newMenuBar(func(action string) { app.Event.Emit(menuEvent, action) }, app.Browser.OpenURL)
		bar.follow(app, window)
		app.Menu.Set(bar.menu)
	}

	if err := wire(&shell{app: app, window: window, routes: routes, logger: logger}); err != nil {
		return err
	}

	logger.Info("starting",
		"version", version, "commit", commit, "os", runtime.GOOS, "arch", runtime.GOARCH,
		"width", state.Width, "height", state.Height, "backdrop", backdropKind())

	return app.Run()
}

// raise brings the window forward when a second copy of Swara is started.
func raise(window *application.WebviewWindow) {
	if window == nil {
		return
	}
	// Not Restore: that would also take a maximised window out of maximise.
	window.UnMinimise()
	window.Show()
	window.Focus()
}

// routesFirst lets handlers registered on routes answer before the embedded
// assets; every other request goes on to the asset server.
func routesFirst(routes *http.ServeMux) application.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, pattern := routes.Handler(r); pattern != "" {
				routes.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// newLogger writes to stderr: info and above normally, everything with
// SWARA_DEBUG set.
func newLogger() *slog.Logger {
	level := slog.LevelInfo
	if os.Getenv("SWARA_DEBUG") != "" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

// The runtime logs complete binding arguments at debug level, including
// Soloist setup keys. Keep it at warning even in application debug mode.
func wailsLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
}
