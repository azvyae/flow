package desktop

import (
	"context"
	_ "embed"
	"log/slog"

	"fyne.io/systray"
	"github.com/godbus/dbus/v5"
)

//go:embed tray.png
var trayIcon []byte

const watcher = "org.kde.StatusNotifierWatcher"

func runTray(ctx context.Context, logger *slog.Logger, tray *Tray, ready, lost, stopMenu func()) {
	start, end := systray.RunWithExternalLoop(ready, nil)
	start()
	watchTray(ctx, logger, func(present bool) {
		if tray.available.Swap(present) && !present && ctx.Err() == nil {
			lost()
		}
	})
	stopMenu()
	end()
}

func watchTray(ctx context.Context, logger *slog.Logger, present func(bool)) {
	defer present(false)
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		logger.Debug("tray watcher unavailable", "error", err)
		return
	}
	defer conn.Close()

	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	if err := conn.AddMatchSignalContext(ctx,
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchObjectPath("/org/freedesktop/DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcher),
	); err != nil {
		logger.Debug("subscribe to tray watcher changes", "error", err)
		return
	}

	// Query ownership again after each signal so a transition queued before
	// the initial query cannot overwrite the current availability.
	for {
		var owns bool
		if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, watcher).Store(&owns); err != nil {
			logger.Debug("query tray watcher", "error", err)
			return
		}
		present(owns)
		select {
		case <-ctx.Done():
			return
		case _, ok := <-signals:
			if !ok {
				return
			}
		}
	}
}
