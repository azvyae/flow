package desktop

import (
	"context"
	_ "embed"
	"log/slog"
	"runtime"
	"unsafe"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
)

//go:embed tray.ico
var trayIcon []byte

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	getMessage      = user32.NewProc("GetMessageW")
	peekMessage     = user32.NewProc("PeekMessageW")
	translate       = user32.NewProc("TranslateMessage")
	dispatchMessage = user32.NewProc("DispatchMessageW")
	postThread      = user32.NewProc("PostThreadMessageW")
)

type trayMessage struct {
	hwnd    uintptr
	message uint32
	wparam  uintptr
	lparam  uintptr
	time    uint32
	x, y    int32
	private uint32
}

func runTray(ctx context.Context, logger *slog.Logger, tray *Tray, ready, _ func(), stopMenu func()) {
	// The notification window and its GetMessage loop must share a thread.
	// The library's external start function pumps messages on another thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	thread := windows.GetCurrentThreadId()
	systray.Register(func() {
		ready()
		tray.available.Store(ctx.Err() == nil)
	}, nil)
	var msg trayMessage
	// Ensure the thread has a message queue even if Register failed.
	peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 0)
	finished := make(chan struct{})
	defer func() { <-finished }()
	go func() {
		defer close(finished)
		<-ctx.Done()
		tray.available.Store(false)
		stopMenu()
		systray.Quit()
		// A Quit message also releases the pump if tray creation failed.
		const wmQuit = 0x12
		postThread.Call(uintptr(thread), wmQuit, 0, 0)
	}()
	for {
		status, _, err := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(status) <= 0 {
			if int32(status) < 0 {
				logger.Warn("read Windows tray messages", "error", err)
			}
			return
		}
		translate.Call(uintptr(unsafe.Pointer(&msg)))
		dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}
