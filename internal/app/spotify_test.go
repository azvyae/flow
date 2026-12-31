package app

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/spotify"
)

func newAdapterSpotify(t *testing.T) *spotify.Service {
	t.Helper()
	backend, err := spotify.New(spotify.Config{Store: &spotify.MemoryStore{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := backend.Close(); err != nil {
			t.Error(err)
		}
	})
	return backend
}

func TestSpotifyServiceConfigureAndStatusEvents(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	backend := newAdapterSpotify(t)
	events := make(chan core.SpotifyStatus, 8)
	saveErr := errors.New("write failed")
	var saved core.SpotifyConfig
	s := NewSpotifyService(ctx, backend, nil, nil, func(cfg core.SpotifyConfig) error {
		if cfg.ClientID == "rejected" {
			return saveErr
		}
		saved = cfg
		return nil
	}, func(name string, payload any) {
		if name == core.EventSpotifyStatus {
			events <- payload.(core.SpotifyStatus)
		}
	})
	cfg := core.SpotifyConfig{
		ClientID:    "accepted",
		SoloistPath: filepath.Join(t.TempDir(), "missing-soloist"),
		DeviceName:  "Test device",
	}
	got, err := s.Configure(cfg)
	if err != nil || saved != cfg || got.ClientID != cfg.ClientID || got.DeviceName != cfg.DeviceName {
		t.Fatalf("status = %+v, saved = %+v, error = %v", got, saved, err)
	}

	rejected := cfg
	rejected.ClientID = "rejected"
	if _, err := s.Configure(rejected); !errors.Is(err, saveErr) {
		t.Fatalf("configure with failing save returned %v", err)
	}
	if current := s.Status(); current.ClientID != cfg.ClientID {
		t.Fatalf("config applied despite a failed save: %+v", current)
	}
	for {
		select {
		case event := <-events:
			if event == got {
				return
			}
		case <-ctx.Done():
			t.Fatal("did not receive updated Spotify status")
		}
	}
}

func TestSpotifyServiceLoginBrowserFailure(t *testing.T) {
	backend := newAdapterSpotify(t)
	openErr := errors.New("could not open browser")
	var opened string
	s := NewSpotifyService(t.Context(), backend, nil, func(link string) error {
		opened = link
		return openErr
	}, nil, nil)
	cfg := core.SpotifyConfig{ClientID: "my-client", SoloistPath: filepath.Join(t.TempDir(), "missing-soloist")}
	if _, err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.Login(); !errors.Is(err, openErr) {
		t.Fatalf("login error = %v", err)
	}
	link, err := url.Parse(opened)
	if err != nil || link.Host != "accounts.spotify.com" || link.Query().Get("client_id") != cfg.ClientID {
		t.Fatalf("unexpected authorization URL %q, error = %v", opened, err)
	}
}

func TestSpotifyServiceSoloistControls(t *testing.T) {
	backend := newAdapterSpotify(t)
	pickErr := errors.New("dialog failed")
	path := filepath.Join(t.TempDir(), "soloist")
	for _, tc := range []struct {
		name string
		path string
		err  error
	}{
		{name: "picked", path: path},
		{name: "cancelled"},
		{name: "failed", err: pickErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSpotifyService(t.Context(), backend, func() (string, error) { return tc.path, tc.err }, nil, nil, nil)
			if got, err := s.PickSoloist(); got != tc.path || !errors.Is(err, tc.err) {
				t.Fatalf("path = %q, error = %v", got, err)
			}
		})
	}
	s := NewSpotifyService(t.Context(), backend, nil, nil, nil, nil)
	if err := s.SetupSoloistAPIKey(""); err == nil {
		t.Fatal("empty Soloist API key was accepted")
	}
}
