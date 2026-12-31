//go:build linux && cgo

package main

/*
#cgo pkg-config: gtk4
#include <gtk/gtk.h>
#include <stdlib.h>

static void swara_set_title(void *window, const char *title) {
	gtk_window_set_title(GTK_WINDOW(window), title);
}
*/
import "C"

import (
	"sync"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// keepTitle gives the window its title. Wails 3.2 does not set one on a
// frameless GTK window, so task bars and window lists would show the program
// name ("dev.azvya.swara") instead of "Swara".
func keepTitle(window *application.WebviewWindow, title string) {
	var once sync.Once
	// The first event that is certain to come after the GtkWindow exists.
	window.OnWindowEvent(events.Linux.WindowLoadStarted, func(*application.WindowEvent) {
		once.Do(func() {
			application.InvokeSync(func() {
				native := window.NativeWindow()
				if native == nil {
					return
				}
				text := C.CString(title)
				defer C.free(unsafe.Pointer(text))
				C.swara_set_title(native, text)
			})
		})
	})
}
