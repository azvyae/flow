package desktop

import (
	"context"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var systemParametersInfo = user32.NewProc("SystemParametersInfoW")

const (
	personalizeKey = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	desktopKey     = `Control Panel\Desktop`
)

type keyNotification struct {
	key   registry.Key
	event windows.Handle
}

// WatchPreferences reads the initial settings and waits for Windows to report
// changes to the theme or desktop preferences.
func WatchPreferences(ctx context.Context, update func(dark, reducedMotion bool)) func() {
	theme, _ := registry.OpenKey(registry.CURRENT_USER, personalizeKey, registry.QUERY_VALUE)
	read := func() (dark, reduced bool) {
		if theme != 0 {
			light, _, err := theme.GetIntegerValue("AppsUseLightTheme")
			dark = err == nil && light == 0
		}
		const getClientAreaAnimation = 0x1042
		var animationsEnabled uint32
		ok, _, _ := systemParametersInfo.Call(getClientAreaAnimation, 0,
			uintptr(unsafe.Pointer(&animationsEnabled)), 0)
		return dark, ok != 0 && animationsEnabled == 0
	}

	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		update(read())
		if theme != 0 {
			theme.Close()
		}
		return func() {}
	}
	events := []windows.Handle{stop}
	var keys []keyNotification
	for _, path := range []string{personalizeKey, desktopKey} {
		note, ok := notifyRegistry(path)
		if ok {
			keys = append(keys, note)
			events = append(events, note.event)
		}
	}
	dark, reduced := read()
	update(dark, reduced)
	done := make(chan struct{})
	cancelled := make(chan struct{})
	unregister := context.AfterFunc(ctx, func() {
		windows.SetEvent(stop)
		close(cancelled)
	})
	go func() {
		defer close(done)
		if theme != 0 {
			defer theme.Close()
		}
		defer func() {
			for _, note := range keys {
				note.key.Close()
				windows.CloseHandle(note.event)
			}
		}()
		for len(keys) != 0 {
			index, err := windows.WaitForMultipleObjects(events, false, windows.INFINITE)
			if err != nil || index == windows.WAIT_OBJECT_0 {
				return
			}
			keyIndex := int(index - windows.WAIT_OBJECT_0 - 1)
			note := keys[keyIndex]
			if err := note.arm(); err != nil {
				note.key.Close()
				windows.CloseHandle(note.event)
				keys = append(keys[:keyIndex], keys[keyIndex+1:]...)
				events = append(events[:keyIndex+1], events[keyIndex+2:]...)
			}
			nextDark, nextReduced := read()
			if nextDark != dark || nextReduced != reduced {
				dark, reduced = nextDark, nextReduced
				update(dark, reduced)
			}
		}
	}()
	return func() {
		windows.SetEvent(stop)
		<-done
		if !unregister() {
			<-cancelled
		}
		windows.CloseHandle(stop)
	}
}

func notifyRegistry(path string) (keyNotification, bool) {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.NOTIFY)
	if err != nil {
		return keyNotification{}, false
	}
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		key.Close()
		return keyNotification{}, false
	}
	note := keyNotification{key, event}
	if err := note.arm(); err != nil {
		key.Close()
		windows.CloseHandle(event)
		return keyNotification{}, false
	}
	return note, true
}

func (note keyNotification) arm() error {
	return windows.RegNotifyChangeKeyValue(windows.Handle(note.key), false,
		windows.REG_NOTIFY_CHANGE_LAST_SET|windows.REG_NOTIFY_THREAD_AGNOSTIC, note.event, true)
}
