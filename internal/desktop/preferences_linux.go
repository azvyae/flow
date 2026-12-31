package desktop

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	settingsInterface = "org.freedesktop.portal.Settings"
	appearanceGroup   = "org.freedesktop.appearance"
	motionGroup       = "org.gnome.desktop.interface"
)

// WatchPreferences reads the portal preferences before the first frame and
// then follows changes for as long as the returned stop function is active.
func WatchPreferences(ctx context.Context, update func(dark, reducedMotion bool)) func() {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		update(false, false)
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	initial, endInitial := context.WithTimeout(ctx, 500*time.Millisecond)
	defer endInitial()
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	matchErr := conn.AddMatchSignalContext(initial,
		dbus.WithMatchSender(portalName),
		dbus.WithMatchObjectPath(portalPath),
		dbus.WithMatchInterface(settingsInterface),
		dbus.WithMatchMember("SettingChanged"),
	)
	var values map[string]map[string]dbus.Variant
	_ = conn.Object(portalName, portalPath).CallWithContext(initial, settingsInterface+".ReadAll", 0,
		[]string{appearanceGroup, motionGroup}).Store(&values)
	dark, reduced := portalDark(values[appearanceGroup]["color-scheme"]), portalReducedMotion(values[motionGroup]["enable-animations"])
	update(dark, reduced)
	if matchErr != nil {
		cancel()
		conn.Close()
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer conn.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case sig, ok := <-signals:
				if !ok {
					return
				}
				var group, setting string
				var value dbus.Variant
				if err := dbus.Store(sig.Body, &group, &setting, &value); err != nil {
					continue
				}
				nextDark, nextReduced := dark, reduced
				switch {
				case group == appearanceGroup && setting == "color-scheme":
					nextDark = portalDark(value)
				case group == motionGroup && setting == "enable-animations":
					nextReduced = portalReducedMotion(value)
				}
				if nextDark != dark || nextReduced != reduced {
					dark, reduced = nextDark, nextReduced
					update(dark, reduced)
				}
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func portalDark(value dbus.Variant) bool {
	scheme, _ := value.Value().(uint32)
	return scheme == 1
}

func portalReducedMotion(value dbus.Variant) bool {
	enabled, ok := value.Value().(bool)
	return ok && !enabled
}
