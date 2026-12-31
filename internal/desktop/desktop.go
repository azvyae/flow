// Package desktop provides platform integration for Flow's Gio shell.
package desktop

import (
	"context"
	"errors"
)

// ErrUnsupported indicates that the current platform provides no implementation.
var ErrUnsupported = errors.New("operation is not supported on this system")

// Parent identifies the native owner of a picker.
type Parent struct {
	Handle uintptr
	Portal string

	activation windowActivation
}

type windowActivation interface {
	token(context.Context) string
	dispatch()
	close(disconnected bool)
}

// DispatchActivation processes pending activation messages on the native window loop.
func (p Parent) DispatchActivation() {
	if p.activation != nil {
		p.activation.dispatch()
	}
}

// CloseActivation releases native state before closing or after a disconnect.
func (p Parent) CloseActivation(disconnected bool) {
	if p.activation != nil {
		p.activation.close(disconnected)
	}
}

func pickerTitle(folder bool) string {
	if folder {
		return "Add Folder to Library"
	}
	return "Choose Soloist"
}
