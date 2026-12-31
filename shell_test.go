package main

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestExternalURL(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"https://open.spotify.com/track/abc", "https://open.spotify.com/track/abc", true},
		{"http://example.com/a?b=c", "http://example.com/a?b=c", true},
		{"HTTPS://Example.com", "https://Example.com", true},
		{"file:///etc/passwd", "", false},
		{"javascript:alert(1)", "", false},
		{"spotify:track:abc", "", false},
		{"//example.com/path", "", false},
		{"https://", "", false},
		{"example.com", "", false},
		{"", "", false},
		{"https://exa mple.com", "", false},
	}
	for _, test := range tests {
		got, err := externalURL(test.in)
		if (err == nil) != test.ok {
			t.Errorf("externalURL(%q) error = %v, want ok %v", test.in, err, test.ok)
			continue
		}
		if err != nil && !errors.Is(err, errNotWebLink) {
			t.Errorf("externalURL(%q) error %v is not errNotWebLink", test.in, err)
		}
		if got != test.want {
			t.Errorf("externalURL(%q) = %q, want %q", test.in, got, test.want)
		}
	}
}

func TestOpenURLOnlyOpensWebLinks(t *testing.T) {
	var opened []string
	service := &AppService{openURL: func(link string) error {
		opened = append(opened, link)
		return nil
	}}
	if err := service.OpenURL("file:///etc/passwd"); err == nil {
		t.Error("a file link was accepted")
	}
	if err := service.OpenURL("https://example.com/"); err != nil {
		t.Errorf("a web link was refused: %v", err)
	}
	if want := []string{"https://example.com/"}; !slices.Equal(opened, want) {
		t.Errorf("opened %v, want %v", opened, want)
	}
}

func TestRoutesFirst(t *testing.T) {
	routes := http.NewServeMux()
	routes.HandleFunc("/artwork/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "artwork")
	})
	assets := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "assets")
	})
	handler := routesFirst(routes)(assets)

	for path, want := range map[string]string{
		"/artwork/abc?s=200": "artwork",
		"/":                  "assets",
		"/assets/index.js":   "assets",
		"/artworks":          "assets",
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if got := recorder.Body.String(); got != want {
			t.Errorf("GET %s answered by %q, want %q", path, got, want)
		}
	}
}

func TestSanitiseGeometry(t *testing.T) {
	fallback := windowGeometry{Width: defaultWidth, Height: defaultHeight}
	tests := []struct {
		name       string
		in         windowGeometry
		restorable bool
		want       windowGeometry
	}{
		{"kept", windowGeometry{Width: 1400, Height: 900, X: 40, Y: 60, HasPosition: true, Maximised: true}, true,
			windowGeometry{Width: 1400, Height: 900, X: 40, Y: 60, HasPosition: true, Maximised: true}},
		{"too small", windowGeometry{Width: 300, Height: 900}, true, fallback},
		{"absurd", windowGeometry{Width: 99999, Height: 900, Maximised: true}, true, fallback},
		{"empty file", windowGeometry{}, true, fallback},
		{"position dropped on Wayland", windowGeometry{Width: 1400, Height: 900, X: 40, Y: 60, HasPosition: true}, false,
			windowGeometry{Width: 1400, Height: 900}},
		{"position without the flag is cleared", windowGeometry{Width: 1400, Height: 900, X: 40, Y: 60}, true,
			windowGeometry{Width: 1400, Height: 900}},
	}
	for _, test := range tests {
		if got := sanitiseGeometry(test.in, test.restorable); got != test.want {
			t.Errorf("%s: got %+v, want %+v", test.name, got, test.want)
		}
	}
}

func TestGeometryRoundTrip(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	path := filepath.Join(t.TempDir(), "swara", "window.json")

	if got := readGeometry(path, logger); got != defaultGeometry() {
		t.Errorf("without a file got %+v, want the default", got)
	}

	stored := windowGeometry{Width: 1300, Height: 800, Maximised: true}
	if err := writeGeometry(path, stored); err != nil {
		t.Fatal(err)
	}
	if got := readGeometry(path, logger); got != stored {
		t.Errorf("read back %+v, want %+v", got, stored)
	}
}

func TestVisibleEnough(t *testing.T) {
	screen := application.Rect{X: 0, Y: 0, Width: 1920, Height: 1080}
	tests := []struct {
		name   string
		window application.Rect
		want   bool
	}{
		{"inside", application.Rect{X: 100, Y: 100, Width: 1180, Height: 760}, true},
		{"mostly off to the right", application.Rect{X: 1800, Y: 100, Width: 1180, Height: 760}, true},
		{"only a sliver", application.Rect{X: 1900, Y: 100, Width: 1180, Height: 760}, false},
		{"on an unplugged screen", application.Rect{X: 2600, Y: 100, Width: 1180, Height: 760}, false},
		{"top edge above the screen", application.Rect{X: 100, Y: -300, Width: 1180, Height: 760}, false},
	}
	for _, test := range tests {
		if got := visibleEnough(test.window, screen); got != test.want {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}
}

func TestMenuBar(t *testing.T) {
	bar := newMenuBar(func(string) {}, func(string) error { return nil })

	// Every action the interface listens for has a menu item, and nothing else is sent.
	bound := slices.Clone(bar.bound)
	want := slices.Clone(menuActions)
	slices.Sort(bound)
	slices.Sort(want)
	if !slices.Equal(bound, want) {
		t.Errorf("menu items send %v, want %v", bound, want)
	}

	var titles []string
	shortcuts := map[string]string{}
	for i := 0; ; i++ {
		top := bar.menu.ItemAt(i)
		if top == nil {
			break
		}
		titles = append(titles, top.Label())
		for j := 0; ; j++ {
			item := top.GetSubmenu().ItemAt(j)
			if item == nil {
				break
			}
			shortcut := item.GetAccelerator()
			if shortcut == "" {
				continue
			}
			if other, taken := shortcuts[shortcut]; taken {
				t.Errorf("%q and %q share the shortcut %s", other, item.Label(), shortcut)
			}
			shortcuts[shortcut] = item.Label()
		}
	}
	// The order the Human Interface Guidelines give.
	if order := []string{appName, "File", "Edit", "View", "Controls", "Window", "Help"}; !slices.Equal(titles, order) {
		t.Errorf("menus are %v, want %v", titles, order)
	}
}
