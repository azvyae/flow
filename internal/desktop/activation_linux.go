//go:build cgo && !nowayland

package desktop

/*
#cgo LDFLAGS: -lwayland-client
#include <stdlib.h>
#include "activation_linux.h"
*/
import "C"

import (
	"context"
	"time"
	"unsafe"
)

type waylandActivation struct {
	native *C.struct_flow_activation
	wake   func()
	done   chan struct{}

	request chan activationRequest
	active  activationRequest
	pending string // token for this window, until the protocol is known
}

type activationRequest struct {
	ctx    context.Context
	result chan string
}

// WaylandParent observes input on Gio's own display until the native view closes.
func WaylandParent(display, surface unsafe.Pointer, wake func()) Parent {
	native := C.flow_activation_create((*C.struct_wl_display)(display), (*C.struct_wl_surface)(surface))
	if native == nil {
		return Parent{}
	}
	return Parent{activation: &waylandActivation{
		native: native, wake: wake, done: make(chan struct{}),
		request: make(chan activationRequest, 1),
	}}
}

func (a *waylandActivation) token(ctx context.Context) string {
	r := activationRequest{ctx: ctx, result: make(chan string, 1)}
	select {
	case a.request <- r:
	case <-ctx.Done():
		return ""
	case <-a.done:
		return ""
	}
	// Gio reads the socket. A wakeup lets the window loop dispatch a
	// token reply even when no other events require a frame.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		a.wake()
		select {
		case token := <-r.result:
			return token
		case <-ctx.Done():
			return ""
		case <-a.done:
			return ""
		case <-ticker.C:
		}
	}
}

// dispatch runs beside Gio's Wayland event loop so the display and surface
// cannot be destroyed during a native call.
func (a *waylandActivation) dispatch() {
	if a.native == nil {
		return
	}
	a.activate(a.pending)
	if a.active.result != nil {
		var token *C.char
		if C.flow_activation_response(a.native, &token) != 0 || a.active.ctx.Err() != nil {
			a.active.result <- C.GoString(token)
			C.flow_activation_cancel(a.native)
			a.active = activationRequest{}
		}
	}
	if a.active.result == nil {
		select {
		case r := <-a.request:
			if r.ctx.Err() == nil && C.flow_activation_request(a.native) != 0 {
				a.active = r
			} else {
				r.result <- ""
			}
		default:
		}
	}
}

// activate also runs beside Gio's event loop.
func (a *waylandActivation) activate(token string) {
	a.pending = ""
	if a.native == nil || token == "" {
		return
	}
	value := C.CString(token)
	defer C.free(unsafe.Pointer(value))
	if C.flow_activation_activate(a.native, value) == 0 {
		a.pending = token
	}
}

func (a *waylandActivation) close(disconnected bool) {
	if a.native == nil {
		return
	}
	close(a.done)
	if disconnected {
		C.flow_activation_abandon(a.native)
	} else {
		C.flow_activation_destroy(a.native)
	}
	a.native = nil
}
