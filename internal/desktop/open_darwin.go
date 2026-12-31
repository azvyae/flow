package desktop

import "context"

// OpenURL opens a validated web link with the default macOS browser.
func OpenURL(address string) error {
	return openWith(context.Background(), "open", address)
}
