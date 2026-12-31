package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/spotify"
)

// scriptedSpotify is one of the two players, with its events in the test's hand.
type scriptedSpotify struct {
	spotifyPlayback
	mu     sync.Mutex
	state  core.PlaybackState
	queue  core.Queue
	detail spotify.PlayerDetail
	calls  []string
	events chan spotify.PlayerEvent
	err    error
	hold   chan struct{} // Prepare waits for it
	inUse  bool
}

func newScripted(detail spotify.PlayerDetail) *scriptedSpotify {
	return &scriptedSpotify{detail: detail, events: make(chan spotify.PlayerEvent),
		state: core.PlaybackState{Source: core.SourceSpotify, Status: core.StatusStopped, Repeat: core.RepeatOff}}
}

func (s *scriptedSpotify) call(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, name)
	return s.err
}
func (s *scriptedSpotify) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}
func (s *scriptedSpotify) plays(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detail.DeviceActive = true
	s.state.Status, s.state.DurationMs = core.StatusPlaying, 200000
	s.state.Track = &core.Track{ID: id, Source: core.SourceSpotify}
	s.state.SignalPath.Source = &core.AudioFormat{Codec: "spotify"}
	s.state.PositionMs, s.state.PositionAt = 60000, time.Now().UnixMilli()
}
func (s *scriptedSpotify) edit(fn func()) { s.mu.Lock(); fn(); s.mu.Unlock() }

func (s *scriptedSpotify) Events() <-chan spotify.PlayerEvent { return s.events }
func (s *scriptedSpotify) State() core.PlaybackState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}
func (s *scriptedSpotify) Queue() core.Queue { s.mu.Lock(); defer s.mu.Unlock(); return s.queue }
func (s *scriptedSpotify) Detail() spotify.PlayerDetail {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detail
}
func (s *scriptedSpotify) Play(_ context.Context, uri, start string) error {
	return s.call(strings.TrimSpace("play " + uri + " " + start))
}
func (s *scriptedSpotify) PlayTracks(_ context.Context, ids []string, _ int) error {
	return s.call("tracks " + strings.Join(ids, " "))
}
func (s *scriptedSpotify) Pause(context.Context) error {
	err := s.call("pause")
	s.edit(func() { s.state.Status = core.StatusPaused })
	return err
}
func (s *scriptedSpotify) Seek(_ context.Context, ms int64) error {
	if ms < 60000 || ms > 70000 {
		return s.call("seek to a wrong place")
	}
	return s.call("seek")
}
func (s *scriptedSpotify) Prepare(ctx context.Context) error {
	if err := s.call("prepare"); err != nil {
		return err
	}
	if s.hold != nil {
		<-s.hold
	}
	s.edit(func() { s.detail.Connected, s.detail.DeviceLoggedIn, s.detail.Run = true, true, 1 })
	return nil
}
func (s *scriptedSpotify) SetInUse(on bool) { s.edit(func() { s.inUse = on }) }
func (s *scriptedSpotify) Silence()         { _ = s.call("silence") }

func appDetail(running bool) spotify.PlayerDetail {
	d := spotify.PlayerDetail{StartsItself: true, Connected: running, DeviceLoggedIn: running}
	if running {
		d.Run = 1
	}
	return d
}

func notify(p *PlayerService) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.remoteEvent(spotify.PlayerEvent{State: true, Queue: true})
}

func TestPlayerStartsTheSpotifyApp(t *testing.T) {
	app := newScripted(appDetail(false))
	app.hold = make(chan struct{})
	events := make(chan playerTestEvent, 64)
	p, _, _ := newPlayerTest(t, app, func(name string, data any) { events <- playerTestEvent{name, data} })
	play := func(id string) chan error {
		done := make(chan error, 1)
		go func() { done <- p.Play(core.PlayRequest{ContextID: id}) }()
		return done
	}

	// While the app comes up Flow shows it, and still answers.
	done := play("spotify:album:abc")
	awaitPlayerState(t, events, func(s core.PlaybackState) bool {
		return s.Source == core.SourceSpotify && s.Status == core.StatusBuffering
	})
	// The user changes their mind: local music plays, the old wish is dropped.
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{playerA}}))
	close(app.hold)
	requirePlayerOK(t, <-done)
	if s := p.State(); s.Source != core.SourceLocal || s.Status != core.StatusPlaying || slices.Contains(app.seen(), "play spotify:album:abc") {
		t.Fatalf("state = %+v, calls %q", s, app.seen())
	}

	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}))
	app.plays("spotify:track:x")
	s := p.State()
	if s.Source != core.SourceSpotify || !app.inUse || !slices.Equal(s.SignalPath.Reasons, []string{"unknown"}) || s.SignalPath.Quality != "" || s.SignalPath.BitPerfect {
		t.Fatalf("state = %+v", s)
	}

	// The app is closed by the user: no error, nothing plays.
	app.edit(func() { app.detail = appDetail(false); app.state.Track, app.state.Status = nil, core.StatusStopped })
	notify(p)
	if s := p.State(); s.Source != core.SourceNone || s.Error != "" {
		t.Fatalf("after the app was closed = %+v", s)
	}
	app.edit(func() { app.err = spotify.ErrAppNotFound })
	if err := p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}); !errors.Is(err, spotify.ErrAppNotFound) || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("play without the app = %v", err)
	}
	app.edit(func() { app.err = nil })
}

func TestPlayerGivesWayToTheSpotifyApp(t *testing.T) {
	app := newScripted(appDetail(true))
	p, local, _ := newPlayerTest(t, app, nil)
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{playerA, playerB}}))
	if app.inUse || !slices.Contains(app.seen(), "silence") {
		t.Fatalf("local music began, calls %q", app.seen())
	}
	// Play pressed in the Spotify app: the latest wish counts.
	app.plays("spotify:track:x")
	notify(p)
	if s := p.State(); s.Source != core.SourceSpotify || local.State() != core.StatusStopped || slices.Contains(app.seen(), "pause") {
		t.Fatalf("state = %+v, calls %q", s, app.seen())
	}
	// And the other way round.
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{playerA}}))
	if s := p.State(); s.Source != core.SourceLocal || !slices.Contains(app.seen(), "pause") || app.inUse {
		t.Fatalf("state = %+v, calls %q", s, app.seen())
	}
	// Late reports of the paused music do not take over again.
	p.mu.Lock()
	p.remoteQuieted = true
	p.mu.Unlock()
	app.edit(func() { app.state.Status = core.StatusPlaying })
	notify(p)
	if p.State().Source != core.SourceLocal || local.State() != core.StatusPlaying {
		t.Fatal("a late report stopped local music")
	}
}

func TestPlayerLeavesTheUsersSpotifyPlayingOnExit(t *testing.T) {
	for _, ours := range []bool{true, false} {
		app := newScripted(appDetail(true))
		p, _, _ := newPlayerTest(t, app, nil)
		if ours {
			requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}))
		}
		app.plays("spotify:track:x")
		notify(p)
		requirePlayerOK(t, p.Stop())
		if got := slices.Contains(app.seen(), "pause"); got != ours {
			t.Errorf("started by Flow %v: paused on exit %v", ours, got)
		}
	}
}

func soloistDetail() spotify.PlayerDetail {
	return spotify.PlayerDetail{Connected: true, DeviceLoggedIn: true, Run: 1}
}

func (s *scriptedSpotify) crash() {
	s.edit(func() {
		s.detail = spotify.PlayerDetail{Err: errors.New("exit code 1"), ComingBack: true}
		s.state = core.PlaybackState{Source: core.SourceSpotify, Status: core.StatusStopped, Repeat: core.RepeatOff}
		s.queue, s.calls = core.Queue{}, nil
	})
}

func (s *scriptedSpotify) comeBack() {
	s.edit(func() { s.detail = soloistDetail(); s.detail.Run = 2 })
}

func TestPlayerContinuesAfterSoloistCameBack(t *testing.T) {
	for _, tc := range []struct{ context, want string }{
		{"spotify:playlist:mix", "play spotify:playlist:mix spotify:track:x"},
		{"spotify:artist:who", "tracks spotify:track:x spotify:track:y"},
		{"", "tracks spotify:track:x spotify:track:y"},
	} {
		// The Spotify methods of the app are hidden, as with Soloist.
		soloist := newScripted(soloistDetail())
		p, _, _ := newPlayerTest(t, soloist, nil)
		requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:playlist:mix"}))
		soloist.plays("spotify:track:x")
		soloist.edit(func() {
			soloist.detail.Context.URI = tc.context
			soloist.queue = core.Queue{Upcoming: []core.QueueItem{{Track: core.Track{ID: "spotify:track:y"}}}}
		})
		notify(p)
		soloist.crash()
		notify(p)
		if s := p.State(); s.Status != core.StatusBuffering || s.Track == nil || s.Track.ID != "spotify:track:x" || s.Error != "" || len(p.Queue().Upcoming) != 1 {
			t.Fatalf("while Soloist is away = %+v", s)
		}
		soloist.comeBack()
		notify(p)
		soloist.plays("spotify:track:x")
		soloist.edit(func() { soloist.state.PositionMs = 0 })
		notify(p)
		notify(p)
		if got := soloist.seen(); !slices.Equal(got, []string{tc.want, "seek"}) {
			t.Fatalf("calls = %q, want %q and a seek", got, tc.want)
		}
		if s := p.State(); s.Error != "" || s.Status != core.StatusPlaying {
			t.Fatalf("after Soloist came back = %+v", s)
		}
		// It stops again right away: that track may be the reason.
		soloist.crash()
		notify(p)
		if s := p.State(); s.Source != core.SourceNone || s.Error != soloistEnded {
			t.Fatalf("a second stop = %+v", s)
		}
	}
}

func TestPlayerContinuesAfterARestartItDidNotSee(t *testing.T) {
	soloist := newScripted(soloistDetail())
	p, _, _ := newPlayerTest(t, soloist, nil)
	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}))
	soloist.plays("spotify:track:x")
	soloist.edit(func() { soloist.detail.Context.URI = "spotify:album:abc" })
	notify(p)
	soloist.crash()
	soloist.comeBack()
	soloist.edit(func() { soloist.detail.ComingBack = true })
	notify(p)
	soloist.plays("spotify:track:x")
	notify(p)
	notify(p)
	if got := soloist.seen(); !slices.Equal(got, []string{"play spotify:album:abc spotify:track:x", "seek"}) {
		t.Fatalf("calls = %q", got)
	}
}

func TestPlayerSoloistErrorClears(t *testing.T) {
	soloist := newScripted(soloistDetail())
	events := make(chan playerTestEvent, 64)
	p, _, _ := newPlayerTest(t, soloist, func(name string, data any) { events <- playerTestEvent{name, data} })
	p.grace = time.Millisecond
	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}))
	soloist.plays("spotify:track:x")
	notify(p)
	soloist.crash()
	notify(p)
	awaitPlayerState(t, events, func(s core.PlaybackState) bool { return s.Source == core.SourceNone && s.Error == soloistEnded })
	soloist.comeBack()
	notify(p)
	if s := p.State(); s.Error != "" {
		t.Fatalf("the error stayed: %+v", s)
	}
	if len(soloist.seen()) != 0 {
		t.Fatalf("Soloist came back too late, but got %q", soloist.seen())
	}

	// A failed command's error goes when music plays again.
	soloist.edit(func() { soloist.err = errors.New("refused") })
	_ = p.Play(core.PlayRequest{ContextID: "spotify:album:abc"})
	if p.State().Error == "" {
		t.Fatal("the failed command is not shown")
	}
	soloist.plays("spotify:track:x")
	notify(p)
	if s := p.State(); s.Error != "" {
		t.Fatalf("the error stayed while playing: %+v", s)
	}
	soloist.edit(func() { soloist.err = nil })

	// Pause while waiting for Soloist means: do not start again.
	p.mu.Lock()
	p.grace, p.recoveredAt = time.Minute, time.Time{}
	p.mu.Unlock()
	soloist.crash()
	notify(p)
	requirePlayerOK(t, p.TogglePlay())
	soloist.comeBack()
	notify(p)
	if s := p.State(); s.Source != core.SourceNone || len(soloist.seen()) != 0 {
		t.Fatalf("state = %+v, calls %q", s, soloist.seen())
	}
}

func TestSpotifySwitch(t *testing.T) {
	soloist, app := newScripted(soloistDetail()), newScripted(appDetail(true))
	var mu sync.Mutex
	mode := spotify.PlayerSoloist
	moved := make(chan struct{}, 1)
	events := make(chan playerTestEvent, 64)
	s := newSpotifySwitch(t.Context(), soloist, app, func() string { mu.Lock(); defer mu.Unlock(); return mode }, moved)
	p, _, _ := newPlayerTest(t, s, func(name string, data any) { events <- playerTestEvent{name, data} })
	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}))
	soloist.plays("spotify:track:x")
	soloist.events <- spotify.PlayerEvent{State: true}
	awaitPlayerState(t, events, func(s core.PlaybackState) bool { return s.Track != nil && s.Track.ID == "spotify:track:x" })

	mu.Lock()
	mode = spotify.PlayerApp
	mu.Unlock()
	moved <- struct{}{}
	awaitPlayerState(t, events, func(s core.PlaybackState) bool { return s.Source == core.SourceNone && s.Error == "" })
	soloist.events <- spotify.PlayerEvent{State: true} // no longer listened to
	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}))
	if got := app.seen(); !slices.Equal(got, []string{"prepare", "play spotify:album:abc"}) || len(soloist.seen()) != 1 {
		t.Fatalf("app calls %q, Soloist calls %q", got, soloist.seen())
	}
	if d := s.Detail(); d.Player != spotify.PlayerApp {
		t.Fatalf("detail = %+v", d)
	}
}

func TestPickSoloistUnpacksTheDownload(t *testing.T) {
	config := t.TempDir()
	for _, name := range []string{"XDG_CONFIG_HOME", "HOME", "AppData"} {
		t.Setenv(name, config)
	}
	archive := filepath.Join(t.TempDir(), "soloist_release_x86_64.tar.gz")
	soloistArchive(t, archive, "./"+soloistName())
	pick := func(path string) (string, error) {
		return NewSpotifyService(t.Context(), newAdapterSpotify(t), func() (string, error) { return path, nil }, nil, nil, nil).PickSoloist()
	}
	got, err := pick(archive)
	if err != nil || filepath.Base(got) != soloistName() || !strings.HasPrefix(got, config) {
		t.Fatalf("picked %q, %v", got, err)
	}
	other := filepath.Join(t.TempDir(), "photos.tar.gz")
	soloistArchive(t, other, "a.txt")
	if _, err := pick(other); err == nil || !strings.Contains(err.Error(), "does not contain Soloist") {
		t.Fatalf("another archive = %v", err)
	}
	if executableIn(got) == "" {
		t.Fatal("the working copy is gone")
	}
}
