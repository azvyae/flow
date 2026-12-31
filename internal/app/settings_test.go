package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/azvyae/flow/internal/core"
)

func TestSettingsDefaultsAndRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "settings.json")
	initial, err := LoadSettings(path)
	if err != nil || initial != (core.Settings{Appearance: "auto", ResumeOnStart: true, CloseToTray: true}) {
		t.Fatalf("load defaults = %+v, %v", initial, err)
	}
	var events []core.Settings
	s := NewSettingsService(path, initial, nil, nil, func(name string, value any) {
		if name != core.EventSettings {
			t.Errorf("unexpected event %q", name)
		}
		events = append(events, value.(core.Settings))
	})
	cfg := core.SpotifyConfig{ClientID: "user-client-id", SoloistPath: "/user/soloist", DeviceName: "Living room"}
	if err := s.SaveSpotify(cfg); err != nil {
		t.Fatal(err)
	}
	next := core.Settings{Appearance: "dark", OutputDeviceID: "usb-dac", Exclusive: true, Normalization: true}
	bindings := NewSettingsBindings(s)
	if _, present := reflect.TypeOf(bindings).MethodByName("SaveSpotify"); present {
		t.Error("Wails settings exposes SaveSpotify")
	}
	if got, err := bindings.Update(next); err != nil || got != next {
		t.Fatalf("update = %+v, %v", got, err)
	}
	if got := bindings.Get(); got != next {
		t.Errorf("get = %+v, want %+v", got, next)
	}
	if got, err := LoadSettings(path); err != nil || got != next {
		t.Errorf("reopen settings = %+v, %v", got, err)
	}
	if got, err := LoadSpotifyConfig(path); err != nil || got != cfg {
		t.Errorf("reopen Spotify config = %+v, %v", got, err)
	}
	if !reflect.DeepEqual(events, []core.Settings{next}) {
		t.Errorf("settings events = %+v", events)
	}
}

func TestLoadSettingsPartialAndMalformed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"exclusive":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	want := core.Settings{Appearance: "auto", ResumeOnStart: true, CloseToTray: true, Exclusive: true}
	if got, err := LoadSettings(path); err != nil || got != want {
		t.Fatalf("load partial settings = %+v, %v", got, err)
	}

	if err := os.WriteFile(path, []byte(`{"exclusive":`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(path); err == nil {
		t.Fatal("expected a malformed settings error")
	}
}

func TestSettingsRejectedUpdateIsNotPublished(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	initial := core.Settings{Appearance: "auto"}
	s := NewSettingsService(path, initial, nil, nil, func(name string, _ any) {
		t.Errorf("failed update emitted %q", name)
	})
	for _, appearance := range []string{"blue", "dark"} {
		got, err := s.Update(core.Settings{Appearance: appearance})
		if err == nil || got != initial || s.Get() != initial {
			t.Errorf("update with %q = %+v, %v; current = %+v", appearance, got, err, s.Get())
		}
	}
}
