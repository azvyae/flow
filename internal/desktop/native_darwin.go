//go:build cgo

package desktop

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include <stdint.h>

void flowMain(uintptr_t action);
void flowConfigureWindow(uintptr_t view);
void flowRestoreWindow(uintptr_t view);
void flowOpenPicker(uintptr_t request, int folder);
void flowCancelPicker(uintptr_t request);
void flowInstallMenu(void);
void flowUpdateMenu(int playing, int muted, int shuffle, int repeat);
void flowMenuFullscreen(int full);
void flowWatchPreferences(uintptr_t watcher);
void flowStopPreferences(void);
*/
import "C"

import (
	"context"
	"runtime/cgo"
	"sync"

	"github.com/azvyae/flow/internal/core"
)

func onMain(action func()) {
	done := make(chan struct{})
	enqueueMain(func() {
		defer close(done)
		action()
	})
	<-done
}

func enqueueMain(action func()) {
	C.flowMain(C.uintptr_t(cgo.NewHandle(action)))
}

//export flowGoMain
func flowGoMain(value C.uintptr_t) {
	handle := cgo.Handle(value)
	defer handle.Delete()
	handle.Value().(func())()
}

// ConfigureWindow makes the native traffic lights overlay the Gio content.
func ConfigureWindow(view uintptr) {
	C.flowConfigureWindow(C.uintptr_t(view))
}

// RestoreWindow deminiaturizes the window without changing its zoom state.
func RestoreWindow(view uintptr) {
	C.flowRestoreWindow(C.uintptr_t(view))
}

// PickPath shows an AppKit picker while leaving Gio's event loop free.
func PickPath(ctx context.Context, _ Parent, folder bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	result := make(chan string, 1)
	request := C.uintptr_t(cgo.NewHandle(result))
	C.flowOpenPicker(request, nativeBool(folder))
	select {
	case path := <-result:
		return path, nil
	case <-ctx.Done():
		C.flowCancelPicker(request)
		return "", ctx.Err()
	}
}

//export flowGoPicker
func flowGoPicker(request C.uintptr_t, path *C.char) {
	handle := cgo.Handle(request)
	defer handle.Delete()
	handle.Value().(chan string) <- C.GoString(path)
}

var nativeMenu struct {
	sync.Mutex
	action func(string)
	state  core.PlaybackState
}

// InstallMenu installs the Flow menu after Gio starts AppKit.
func InstallMenu(action func(string)) {
	nativeMenu.Lock()
	nativeMenu.action = action
	nativeMenu.Unlock()
	enqueueMain(func() {
		C.flowInstallMenu()
		nativeMenu.Lock()
		state := nativeMenu.state
		nativeMenu.Unlock()
		updateNativeMenu(state)
	})
}

// UpdateMenu synchronises the native playback controls with the player.
func UpdateMenu(state core.PlaybackState) {
	nativeMenu.Lock()
	defer nativeMenu.Unlock()
	before := nativeMenu.state
	nativeMenu.state = state
	if nativeMenu.action != nil && (before.Status != state.Status || before.Muted != state.Muted || before.Shuffle != state.Shuffle || before.Repeat != state.Repeat) {
		enqueueMain(func() { updateNativeMenu(state) })
	}
}

func updateNativeMenu(state core.PlaybackState) {
	playing := state.Status == core.StatusPlaying || state.Status == core.StatusBuffering
	var repeat C.int
	switch state.Repeat {
	case core.RepeatAll:
		repeat = 1
	case core.RepeatOne:
		repeat = 2
	}
	C.flowUpdateMenu(nativeBool(playing), nativeBool(state.Muted), nativeBool(state.Shuffle), repeat)
}

// MenuFullscreen updates the full-screen command in the View menu.
func MenuFullscreen(full bool) {
	enqueueMain(func() { C.flowMenuFullscreen(nativeBool(full)) })
}

//export flowGoMenuAction
func flowGoMenuAction(value *C.char) {
	name := C.GoString(value)
	nativeMenu.Lock()
	action := nativeMenu.action
	nativeMenu.Unlock()
	if action != nil {
		action(name)
	}
}

// WatchPreferences follows the AppKit appearance and accessibility options.
func WatchPreferences(ctx context.Context, update func(dark, reducedMotion bool)) func() {
	watcher := cgo.NewHandle(func(dark, reduced bool) {
		if ctx.Err() == nil {
			update(dark, reduced)
		}
	})
	onMain(func() { C.flowWatchPreferences(C.uintptr_t(watcher)) })
	return func() {
		onMain(func() { C.flowStopPreferences() })
		watcher.Delete()
	}
}

//export flowGoPreferences
func flowGoPreferences(watcher C.uintptr_t, dark, reduced C.int) {
	cgo.Handle(watcher).Value().(func(bool, bool))(dark != 0, reduced != 0)
}

func nativeBool(value bool) C.int {
	if value {
		return 1
	}
	return 0
}
