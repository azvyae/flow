package desktop

import (
	"context"
	_ "embed"
	"log/slog"
	"runtime"

	"fyne.io/systray"
)

//go:embed tray.ico
var trayIcon []byte

func runTray(ctx context.Context, _ *slog.Logger, tray *Tray, ready, _ func(), stopMenu func()) {
	// The notification window and its GetMessage loop must share a thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	go func() {
		<-ctx.Done()
		tray.available.Store(false)
		stopMenu()
		systray.Quit()
	}()
	systray.Run(func() {
		ready()
		tray.available.Store(ctx.Err() == nil)
	}, nil)
}
