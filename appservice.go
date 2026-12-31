package main

import (
	"errors"
	"fmt"
	"net/url"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/azvyae/swara/internal/core"
)

// AppService is what the interface asks of the shell itself: what is running,
// opening a link in the system browser, and the three window buttons the
// interface draws on Windows and Linux.
type AppService struct {
	info    core.AppInfo
	openURL func(string) error
	window  *application.WebviewWindow
}

// Info reports the name, version, commit and platform of this build.
func (s *AppService) Info() core.AppInfo {
	return s.info
}

// OpenURL opens an http or https link in the system browser. Anything else
// (file:, javascript:, custom schemes) is refused: the address may come from
// track metadata.
func (s *AppService) OpenURL(rawURL string) error {
	link, err := externalURL(rawURL)
	if err != nil {
		return err
	}
	if err := s.openURL(link); err != nil {
		return fmt.Errorf("open %s in the browser: %w", link, err)
	}
	return nil
}

// WindowMinimise minimises the main window.
func (s *AppService) WindowMinimise() {
	s.window.Minimise()
}

// WindowToggleMaximise maximises the main window, or restores it if it is
// maximised already.
func (s *AppService) WindowToggleMaximise() {
	s.window.ToggleMaximise()
}

// WindowClose closes the main window, which ends Swara.
func (s *AppService) WindowClose() {
	s.window.Close()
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
