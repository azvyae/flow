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

// scriptedSpotify is a Spotify player with its events in the test's hand.
type scriptedSpotify struct {
	spotifyPlayback
	mu     sync.Mutex
	state  core.PlaybackState
	queue  core.Queue
	detail spotify.PlayerDetail
	calls  []string
	events chan spotify.PlayerEvent
	err    error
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
func notify(p *PlayerService) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.remoteEvent(spotify.PlayerEvent{State: true, Queue: true})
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
