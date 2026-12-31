package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/azvyae/flow/internal/desktop"
)

func (sh *shell) openURL(ctx context.Context, rawURL string) error {
	sh.mu.Lock()
	parent := sh.parent
	sh.mu.Unlock()
	return openWebLink(rawURL, func(address string) error {
		return desktop.OpenURL(ctx, parent, address)
	})
}

func openWebLink(rawURL string, open func(string) error) error {
	link, err := externalURL(rawURL)
	if err != nil {
		return err
	}
	if err := open(link); err != nil {
		return fmt.Errorf("open %s in the browser: %w", link, err)
	}
	return nil
}

var errNotWebLink = errors.New("only http and https links can be opened")

// externalURL checks that rawURL is an absolute http or https address and
// returns it in normal form.
func externalURL(rawURL string) (string, error) {
	link, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errNotWebLink, err)
	}
	if (link.Scheme != "http" && link.Scheme != "https") || link.Host == "" {
		return "", fmt.Errorf("%w: %q", errNotWebLink, rawURL)
	}
	return link.String(), nil
}
