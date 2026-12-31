package app

import (
	"context"

	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/spotify"
)

// spotifyApp is what only the Spotify app needs from the coordinator.
type spotifyApp interface {
	// Prepare starts the app when it is not running and waits for it.
	Prepare(context.Context) error
	// SetInUse says whether Flow shows this player.
	SetInUse(bool)
	// Silence pauses the app if it plays unnoticed, when local music begins.
	Silence()
}

// SpotifySwitch passes Spotify playback to Soloist or to the user's Spotify
// app, whichever is in effect, and changes over while Flow runs. The service
// pauses the old player before the change.
type SpotifySwitch struct {
	soloist, app spotifyPlayback
	mode         func() string
	events       chan spotify.PlayerEvent
}

// NewSpotifySwitch follows the player in effect until ctx ends or s closes.
func NewSpotifySwitch(ctx context.Context, s *spotify.Service) *SpotifySwitch {
	return newSpotifySwitch(ctx, s.Player(), s.AppPlayer(), s.PlayerMode, s.PlayerMoved())
}

func newSpotifySwitch(ctx context.Context, soloist, app spotifyPlayback, mode func() string, moved <-chan struct{}) *SpotifySwitch {
	s := &SpotifySwitch{soloist: soloist, app: app, mode: mode, events: make(chan spotify.PlayerEvent)}
	go s.forward(ctx, moved)
	return s
}

func (s *SpotifySwitch) forward(ctx context.Context, moved <-chan struct{}) {
	soloist, app := s.soloist.Events(), s.app.Events()
	for soloist != nil || app != nil {
		var e spotify.PlayerEvent
		var ok bool
		var from string
		select {
		case <-ctx.Done():
			return
		case <-moved:
			e, from = spotify.PlayerEvent{State: true, Queue: true}, s.mode()
		case e, ok = <-soloist:
			if from = spotify.PlayerSoloist; !ok {
				soloist = nil
				continue
			}
		case e, ok = <-app:
			if from = spotify.PlayerApp; !ok {
				app = nil
				continue
			}
		}
		if from != s.mode() {
			continue
		}
		select {
		case s.events <- e:
		case <-ctx.Done():
			return
		}
	}
}

func (s *SpotifySwitch) now() spotifyPlayback {
	if s.mode() == spotify.PlayerApp {
		return s.app
	}
	return s.soloist
}

func (s *SpotifySwitch) spotifyApp() spotifyApp {
	app, _ := s.now().(spotifyApp)
	return app
}

// Prepare gets the player in effect ready to play.
func (s *SpotifySwitch) Prepare(ctx context.Context) error {
	if app := s.spotifyApp(); app != nil {
		return app.Prepare(ctx)
	}
	return nil
}

// SetInUse says whether Flow shows Spotify playback.
func (s *SpotifySwitch) SetInUse(on bool) {
	if app := s.spotifyApp(); app != nil {
		app.SetInUse(on)
	}
}

// Silence is called when local music begins.
func (s *SpotifySwitch) Silence() {
	if app := s.spotifyApp(); app != nil {
		app.Silence()
	}
}

// Events returns the change notifications of the player in effect.
func (s *SpotifySwitch) Events() <-chan spotify.PlayerEvent { return s.events }

// State returns the playback state of the player in effect.
func (s *SpotifySwitch) State() core.PlaybackState { return s.now().State() }

// Queue returns the queue of the player in effect.
func (s *SpotifySwitch) Queue() core.Queue { return s.now().Queue() }

// Detail returns the rest of its picture, and which player it is.
func (s *SpotifySwitch) Detail() spotify.PlayerDetail {
	mode, p := spotify.PlayerSoloist, s.now()
	if p == s.app {
		mode = spotify.PlayerApp
	}
	d := p.Detail()
	d.Player = mode
	return d
}

// Play starts something, optionally at a chosen track.
func (s *SpotifySwitch) Play(ctx context.Context, uri, start string) error {
	return s.now().Play(ctx, uri, start)
}

// PlayTracks plays a list of tracks.
func (s *SpotifySwitch) PlayTracks(ctx context.Context, uris []string, start int) error {
	return s.now().PlayTracks(ctx, uris, start)
}

// Pause pauses playback.
func (s *SpotifySwitch) Pause(ctx context.Context) error { return s.now().Pause(ctx) }

// Resume continues playback.
func (s *SpotifySwitch) Resume(ctx context.Context) error { return s.now().Resume(ctx) }

// Next skips to the next track.
func (s *SpotifySwitch) Next(ctx context.Context) error { return s.now().Next(ctx) }

// Previous goes back.
func (s *SpotifySwitch) Previous(ctx context.Context) error { return s.now().Previous(ctx) }

// Seek moves within the track.
func (s *SpotifySwitch) Seek(ctx context.Context, ms int64) error { return s.now().Seek(ctx, ms) }

// SetVolume sets the volume, 0 to 1.
func (s *SpotifySwitch) SetVolume(ctx context.Context, volume float64) error {
	return s.now().SetVolume(ctx, volume)
}

// SetShuffle turns shuffle on or off.
func (s *SpotifySwitch) SetShuffle(ctx context.Context, on bool) error {
	return s.now().SetShuffle(ctx, on)
}

// SetRepeat sets the repeat mode.
func (s *SpotifySwitch) SetRepeat(ctx context.Context, mode core.RepeatMode) error {
	return s.now().SetRepeat(ctx, mode)
}

// AddToQueue adds a track to Spotify's queue.
func (s *SpotifySwitch) AddToQueue(ctx context.Context, uri string) error {
	return s.now().AddToQueue(ctx, uri)
}
