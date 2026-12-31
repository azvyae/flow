package desktop

import (
	"context"
	"fmt"

	"golang.org/x/sys/windows"
)

// OpenURL activates the default handler for a validated web link.
func OpenURL(ctx context.Context, parent Parent, address string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	link, err := windows.UTF16PtrFromString(address)
	if err != nil {
		return err
	}
	verb := [...]uint16{'o', 'p', 'e', 'n', 0}
	if err := windows.ShellExecute(windows.Handle(parent.Handle), &verb[0], link, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("ShellExecute: %w", err)
	}
	return nil
}
