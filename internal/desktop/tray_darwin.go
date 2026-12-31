//go:build cgo

package desktop

import (
	"context"
	_ "embed"
	"log/slog"

	"fyne.io/systray"
)

//go:embed tray.png
var trayIcon []byte

func runTray(ctx context.Context, _ *slog.Logger, tray *Tray, ready, _ func(), stopMenu func()) {
	start, end := systray.RunWithExternalLoop(func() {
		ready()
		tray.available.Store(ctx.Err() == nil)
	}, nil)
	onMain(start)
	<-ctx.Done()
	tray.available.Store(false)
	stopMenu()
	onMain(end)
}
