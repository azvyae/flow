package desktop

import (
	"context"
	"log/slog"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	loginName      = "org.freedesktop.login1"
	loginPath      = dbus.ObjectPath("/org/freedesktop/login1")
	loginInterface = "org.freedesktop.login1.Manager"
)

// WatchSleep calls before each time the computer is about to sleep, and holds
// the sleep back until it returns. systemd-logind waits five seconds at most.
// The returned function ends the watch. Without logind nothing happens.
func WatchSleep(ctx context.Context, logger *slog.Logger, before func()) func() {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		logger.Debug("sleep is not watched", "error", err)
		return func() {}
	}
	return watchSleep(ctx, conn, logger, before)
}

func watchSleep(ctx context.Context, conn *dbus.Conn, logger *slog.Logger, before func()) func() {
	ctx, cancel := context.WithCancel(ctx)
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer conn.Close()
		if err := conn.AddMatchSignalContext(ctx,
			dbus.WithMatchSender(loginName),
			dbus.WithMatchObjectPath(loginPath),
			dbus.WithMatchInterface(loginInterface),
			dbus.WithMatchMember("PrepareForSleep"),
		); err != nil {
			logger.Debug("sleep is not watched", "error", err)
			return
		}
		hold := holdSleep(ctx, conn, logger)
		defer func() { hold() }()
		for {
			select {
			case <-ctx.Done():
				return
			case sig, ok := <-signals:
				if !ok {
					return
				}
				var asleep bool
				if sig.Name != loginInterface+".PrepareForSleep" || dbus.Store(sig.Body, &asleep) != nil {
					continue
				}
				if asleep {
					before()
					hold()
					hold = func() {}
				} else {
					hold()
					hold = holdSleep(ctx, conn, logger)
				}
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// holdSleep asks logind to wait for Flow before it sleeps. The returned
// function lets it go on.
func holdSleep(ctx context.Context, conn *dbus.Conn, logger *slog.Logger) func() {
	// The answer carries a file to close, so it is waited for even when the
	// watch ends meanwhile.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	var fd dbus.UnixFD
	err := conn.Object(loginName, loginPath).CallWithContext(ctx, loginInterface+".Inhibit", 0,
		"sleep", "Flow", "Pausing Spotify", "delay").Store(&fd)
	if err != nil {
		logger.Debug("sleep is not held back", "error", err)
		return func() {}
	}
	return func() { _ = syscall.Close(int(fd)) }
}
