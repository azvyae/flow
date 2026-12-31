package main

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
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
	open := func(link string) error {
		opened = append(opened, link)
		return nil
	}
	if err := openWebLink("file:///etc/passwd", open); err == nil {
		t.Error("a file link was accepted")
	}
	if err := openWebLink("https://example.com/", open); err != nil {
		t.Errorf("a web link was refused: %v", err)
	}
	if want := []string{"https://example.com/"}; !slices.Equal(opened, want) {
		t.Errorf("opened %v, want %v", opened, want)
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
	path := filepath.Join(t.TempDir(), "flow", "window.json")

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

func TestMigrateConfig(t *testing.T) {
	for _, existing := range []bool{false, true} {
		config := t.TempDir()
		old, next := filepath.Join(config, "swara"), filepath.Join(config, "flow")
		if err := os.Mkdir(old, 0o700); err != nil {
			t.Fatal(err)
		}
		if existing {
			if err := os.Mkdir(next, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		files := []string{"settings.json", "library.db", "library.db-wal"}
		for _, file := range files {
			if err := os.WriteFile(filepath.Join(old, file), []byte(file), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if dir, err := migrateConfig(config); dir != next || err != nil {
			t.Fatalf("migrateConfig = %q, %v, want %q", dir, err, next)
		}
		source := next
		if existing {
			source = old
		}
		for _, file := range files {
			if data, err := os.ReadFile(filepath.Join(source, file)); string(data) != file || err != nil {
				t.Fatalf("read migrated %s: %q, %v", file, data, err)
			}
		}
	}
}
