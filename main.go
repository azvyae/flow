// Flow is a desktop music player for local lossless files and Spotify.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	gio "gioui.org/app"

	"github.com/azvyae/flow/internal/desktop"
)

var (
	version = "0.0.0-dev"
	commit  = ""
)

const (
	appName = "Flow"
	appID   = "dev.azvya.flow"

	defaultWidth  = 1180
	defaultHeight = 760
	minWidth      = 880
	minHeight     = 560
)

func main() {
	logger := newLogger()
	// Flow allocates little, so collecting more often costs next to nothing and
	// keeps the heap close to what is in use.
	debug.SetGCPercent(30)
	slog.SetDefault(logger)
	// Packaged builds set gioui.org/app.ID at link time.
	gio.ID = appID
	launch := desktop.NewLaunch(os.Args[1:])
	files := newFileOpener()
	go func() {
		if err := run(logger, launch, files); err != nil {
			logger.Error("flow stopped", "error", err)
			os.Exit(1)
		}
		// Gio keeps the platform loop on the main thread for the lifetime
		// of the process, even after the last window is destroyed.
		os.Exit(0)
	}()
	// On macOS, opened files arrive as events instead of arguments.
	for event := range gio.Events {
		if e, ok := event.(gio.URLEvent); ok {
			if path, ok := desktop.FilePath(e.URL); ok {
				files.add([]string{path})
			}
		}
	}
	// AppKit can return while the worker is releasing process resources.
	select {}
}

func run(logger *slog.Logger, launch desktop.Launch, files *fileOpener) error {
	started := time.Now()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	sh := newShell(logger, files)
	primary, release, err := desktop.SingleInstance(ctx, appID, launch, sh.open)
	if err != nil {
		return fmt.Errorf("check for another Flow instance: %w", err)
	}
	if !primary {
		return nil
	}
	defer release()
	files.add(launch.Files)
	sh.token = launch.Token
	if err := wire(context.Background(), sh); err != nil {
		return err
	}
	defer func() {
		sh.shutdown()
		if sh.tray != nil {
			sh.tray.Close()
		}
	}()
	sh.geometry = loadWindowState(logger)

	stopPreferences := desktop.WatchPreferences(ctx, func(dark, reducedMotion bool) {
		sh.ui.SetSystemDark(dark)
		sh.ui.SetReduceMotion(reducedMotion)
	})
	defer stopPreferences()

	stopSleep := desktop.WatchSleep(ctx, logger, func() {
		if err := sh.player.Sleep(); err != nil {
			logger.Warn("prepare for sleep", "error", err)
		}
	})
	defer stopSleep()

	tray := desktop.NewTray(context.Background(), logger, sh.trayAction, sh.show, sh.Quit, sh.trayLost)
	sh.attachTray(tray)
	desktop.InstallMenu(sh.action)
	go files.run(ctx, openSettle(), func(files []string) {
		if runtime.GOOS == "darwin" {
			sh.show() // no second start did
		}
		sh.playFiles(files)
	})
	stop := context.AfterFunc(ctx, sh.Quit)
	defer stop()

	logger.Info("starting",
		"version", version, "commit", commit, "os", runtime.GOOS, "arch", runtime.GOARCH,
		"width", sh.geometry.Width, "height", sh.geometry.Height)
	return sh.runWindows(started)
}

func newLogger() *slog.Logger {
	level := slog.LevelInfo
	if os.Getenv("FLOW_DEBUG") != "" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}
