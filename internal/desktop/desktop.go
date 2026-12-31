// Package desktop provides platform integration for Flow's Gio shell.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
)

// ErrUnsupported indicates that the current platform provides no implementation.
var ErrUnsupported = errors.New("operation is not supported on this system")

// Parent identifies the native owner of a picker.
type Parent struct {
	Handle uintptr
	Portal string
}

func openWith(ctx context.Context, command, address string) error {
	cmd := exec.CommandContext(ctx, command, address)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", command, err)
	}
	go cmd.Wait()
	return nil
}

func pickerTitle(folder bool) string {
	if folder {
		return "Add Folder to Library"
	}
	return "Choose Soloist"
}
