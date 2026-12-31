package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/azvyae/flow/internal/core"
)

func TestSettingsTraySwitch(t *testing.T) {
	s := newStage(t, 1)
	s.u.Action("settings")
	s.settle()
	if s.u.dialog == nil || s.u.dialog.id != "settings" {
		t.Fatal("the settings action did not open Settings")
	}
	s.click(858, 298)
	if s.u.b.Settings.Get().CloseToTray {
		t.Fatal("tray switch did not persist")
	}
	s.key(key.NameEscape, 0)
	if s.u.dialog != nil {
		t.Fatal("Escape did not dismiss Settings")
	}
}

func TestSpotifySetupMarkAndClearKey(t *testing.T) {
	s := newStage(t, 0)
	links := make(chan string, 1)
	s.u.b.OpenURL = func(url string) error { links <- url; return nil }
	s.u.goTo("spotify/setup", "")
	s.settle()
	s.click(232+474, 74+52)
	select {
	case url := <-links:
		if url != spotifyHome {
			t.Errorf("Spotify mark opened %q", url)
		}
	default:
		t.Fatal("Spotify mark did not open a link")
	}
	editor := &s.u.spotifySetup.apiKey
	s.frame()
	if editor.Mask != '•' {
		t.Fatal("Spotify key editor is unmasked")
	}
	editor.SetText("pretend-test-key")
	s.u.goTo("albums", "")
	s.frame()
	if editor.Len() != 0 {
		t.Fatal("API key remains after leaving setup")
	}
}

func TestSettingsOutputAndSpotifyPictures(t *testing.T) {
	s := newStage(t, 2)
	s.u.devices = []core.OutputDevice{
		{ID: "built-in", Name: "Built-in Audio", Kind: "builtin", IsDefault: true, SampleRates: []int{48000}, MaxBitDepth: 24},
		{ID: "headphones", Name: "Studio Headphones", Kind: "usb", SampleRates: []int{44100, 96000}, MaxBitDepth: 24},
	}
	testPath := core.SignalPath{
		Source: &core.AudioFormat{Codec: "flac", BitDepth: 24, SampleRate: 96000, Channels: 2, Lossless: true},
		Output: core.OutputFormat{SampleRate: 48000, BitDepth: 24, Channels: 2},
		Device: s.u.devices[0], Quality: "hires", Reasons: []string{"resampled", "shared"},
	}
	s.u.settings.Equalizer = core.Equalizer{On: true, Gains: [6]float64{5.5, 4, 0, -2.5, 1, 3}}
	s.u.settings.CrossfadeSeconds = 5
	s.u.b.Info.OS = "linux"
	s.u.spotify = core.SpotifyStatus{Configured: true, ClientID: "7fe5c4df0ed14609a8848fcbeae405bbc", SoloistPath: "/opt/soloist/spotify-soloist", SoloistFound: true, DeviceName: "Flow", SoloistExpiresAt: time.Now().AddDate(0, 1, 0).UnixMilli()}
	for _, setting := range []struct {
		suffix string
		size   image.Point
		dark   bool
	}{
		{"light", image.Pt(1180, 760), false},
		{"dark-compact", image.Pt(880, 560), true},
	} {
		if s.win != nil {
			s.win.Release()
			s.win = nil
		}
		s.size = setting.size
		s.u.reduced = true
		s.u.systemDark = setting.dark
		s.u.settings.Appearance = "auto"
		s.u.applyTheme()
		s.u.spotify.LoggedIn = false
		s.u.goTo("albums", "")
		s.u.state.SignalPath = testPath
		for _, tab := range []string{"general", "library", "playback", "sound", "spotify", "about"} {
			s.u.openSettings(tab)
			s.frame()
			s.picture("settings-" + tab + "-" + setting.suffix)
		}
		s.u.dialog = nil
		s.u.openOutput(rect(s.size.X-172, 10, 28, 28))
		s.frame()
		s.picture("output-" + setting.suffix)
		s.u.openSignal(rect(s.size.X-300, 10, 28, 28))
		s.frame()
		s.picture("signal-" + setting.suffix)
		s.u.goTo("spotify/setup", "")
		s.frame()
		s.picture("spotify-setup-" + setting.suffix)
		scroll := s.u.scrolls["spotify/setup"]
		scroll.off = float64(s.u.spotifySetup.height)
		s.frame()
		s.picture("spotify-pairing-" + setting.suffix)
		scroll.off = 0
		s.u.spotify.LoggedIn = true
		s.u.spotify.User = &core.SpotifyUser{DisplayName: "Stage User", Product: "premium"}
		var rows []spotifyCollectionRow
		for i := range spotifyPageSize {
			title := fmt.Sprintf("Imagined playlist %02d", i+1)
			rows = append(rows, spotifyCollectionRow{id: fmt.Sprintf("spotify:playlist:%d", i), title: title, detail: "Stage User · 18 tracks", url: spotifyHome + "collection/playlists"})
		}
		s.u.spotifyPages[2].page = resource[spotifyCollectionPage]{
			key: "0/0/0", val: spotifyCollectionPage{rows: rows, total: 34}, ready: true,
		}
		s.u.goTo("spotify/playlists", "")
		s.u.state.Track = &core.Track{
			Title: "One More Hour of Winter", Source: core.SourceSpotify, ExternalURL: spotifyHome,
			Artists: []core.ArtistRef{{Name: "The Glass Orchard"}},
			Album:   core.AlbumRef{ID: "spotify:album:example", Title: "Imagined Album"},
		}
		s.picture("spotify-playlists-" + setting.suffix)
		album := core.Album{
			ID: "spotify:album:example", Title: "Imagined Album With a Longer Title",
			Artists: []core.ArtistRef{{Name: "The Glass Orchard"}}, Source: core.SourceSpotify,
		}
		s.u.spotifyPages[0].page = resource[spotifyCollectionPage]{
			key: "0/0/0", ready: true,
			val: spotifyCollectionPage{rows: []spotifyCollectionRow{{
				id: album.ID, title: album.Title, detail: artists(album.Artists), url: spotifyHome, album: &album,
			}}, total: 1},
		}
		s.u.goTo("spotify/albums", "")
		s.picture("spotify-albums-" + setting.suffix)
		track := *s.u.state.Track
		track.ID, track.Explicit, track.Playable, track.DurationMs = "spotify:track:example", true, true, 210000
		s.u.spotifyPages[1].page = resource[spotifyCollectionPage]{
			key: "0/0/0", ready: true,
			val: spotifyCollectionPage{rows: []spotifyCollectionRow{{
				id: track.ID, title: track.Title, detail: artists(track.Artists), url: spotifyHome, track: &track,
			}}, total: 1},
		}
		s.u.goTo("spotify/songs", "")
		s.picture("spotify-songs-" + setting.suffix)
		s.u.state.Track = nil
	}
}

func TestSignalExplanation(t *testing.T) {
	p := core.SignalPath{
		Source: &core.AudioFormat{Codec: "flac", SampleRate: 96000, BitDepth: 24, Channels: 2},
		Output: core.OutputFormat{SampleRate: 48000, BitDepth: 16, Channels: 2},
	}
	if got := describeFormat(p.Source); got != "FLAC · 24-bit/96 kHz · Stereo" {
		t.Errorf("describeFormat = %q", got)
	}
	if got := describeOutput(p); got != "16-bit/48 kHz · Stereo · Shared" {
		t.Errorf("describeOutput = %q", got)
	}
	if got := reasonText("resampled", p); !strings.Contains(got, "96 kHz to 48 kHz") {
		t.Errorf("resampling explanation = %q", got)
	}
}

func TestSpotifyStatusMessage(t *testing.T) {
	status := core.SpotifyStatus{Error: "Your Spotify sign-in has expired. Sign in again."}
	if got := spotifyStatusMessage(status); got != status.Error {
		t.Errorf("Spotify sign-in error = %q", got)
	}
	status.Error = "Soloist stopped (exit code 1). It said: rejected API key abc123"
	got := spotifyStatusMessage(status)
	if !strings.Contains(got, "Save a valid key") || strings.Contains(got, "abc123") {
		t.Errorf("Soloist key error = %q", got)
	}
}
