package mediakeys

import (
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azvyae/swara/internal/core"
)

// fakeBackend records what the session shows to "the system".
type fakeBackend struct {
	applied chan view
	closed  chan struct{}
	err     error
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{applied: make(chan view, 1024), closed: make(chan struct{})}
}

func (f *fakeBackend) apply(v *view) { f.applied <- *v }
func (f *fakeBackend) close() error  { close(f.closed); return f.err }

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

func newFakeSession(t *testing.T) (*session, *fakeBackend, func(Command)) {
	t.Helper()
	b := newFakeBackend()
	var emit func(Command)
	s, err := newSession(Options{Logger: quiet()}, false, func(e func(Command)) (backend, error) {
		emit = e
		return b, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s.(*session), b, emit
}

func next[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v, ok := <-ch:
		if !ok {
			t.Fatalf("channel closed while waiting for %s", what)
		}
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func track(id, title string) *core.Track {
	return &core.Track{
		ID:          id,
		Source:      core.SourceLocal,
		Title:       title,
		Artists:     []core.ArtistRef{{ID: "local:artist:1", Name: "Nina Simone"}, {ID: "local:artist:2", Name: ""}},
		Album:       core.AlbumRef{ID: "local:album:1", Title: "Pastel Blues"},
		AlbumArtist: "Nina Simone",
		DurationMs:  617000,
		TrackNumber: 9,
		DiscNumber:  1,
		Genre:       "Jazz",
		ArtworkURL:  "/artwork/abc?s=512",
	}
}

func playing(t *core.Track, positionMs, at int64) core.PlaybackState {
	return core.PlaybackState{
		Source: core.SourceLocal, Status: core.StatusPlaying, Track: t,
		PositionMs: positionMs, PositionAt: at, DurationMs: 617000,
		Volume: 0.8, Repeat: core.RepeatOff, CanNext: true, CanPrevious: true, CanSeek: true,
	}
}

func TestReduce(t *testing.T) {
	v := reduce(playing(track("local:track:7", "Sinnerman"), 1500, 1000))
	want := view{
		status: core.StatusPlaying, hasTrack: true, trackID: "local:track:7", title: "Sinnerman",
		artists: []string{"Nina Simone"}, album: "Pastel Blues", albumArtist: "Nina Simone", genre: "Jazz",
		artworkURL: "/artwork/abc?s=512", trackNumber: 9, discNumber: 1,
		positionMs: 1500, positionAt: 1000, durationMs: 617000, volume: 0.8, repeat: core.RepeatOff,
		canNext: true, canPrevious: true, canSeek: true,
	}
	if !v.equal(&want) {
		t.Errorf("view = %+v\nwant   %+v", v, want)
	}

	// The track's own duration is used when the state has none.
	s := playing(track("local:track:7", "Sinnerman"), 0, 0)
	s.DurationMs = 0
	if got := reduce(s).durationMs; got != 617000 {
		t.Errorf("duration = %d", got)
	}

	// Nothing playing: no position, nothing to seek in, sane defaults.
	empty := reduce(core.PlaybackState{PositionMs: 99, PositionAt: 5, DurationMs: 7, CanSeek: true, Volume: 3})
	if empty.hasTrack || empty.positionMs != 0 || empty.durationMs != 0 || empty.canSeek ||
		empty.status != core.StatusStopped || empty.repeat != core.RepeatOff || empty.volume != 1 {
		t.Errorf("empty view = %+v", empty)
	}
}

// Fields the system cannot show (the signal path, an error text, mute) must
// not wake the session.
func TestOnlyVisibleChangesCount(t *testing.T) {
	a := playing(track("local:track:7", "Sinnerman"), 1500, 1000)
	b := a
	b.Muted = true
	b.Error = "device lost"
	b.SignalPath.BitPerfect = true
	b.Source = core.SourceSpotify
	va, vb := reduce(a), reduce(b)
	if !va.equal(&vb) {
		t.Error("invisible changes made the views differ")
	}
	for name, change := range map[string]func(*core.PlaybackState){
		"status":   func(s *core.PlaybackState) { s.Status = core.StatusPaused },
		"position": func(s *core.PlaybackState) { s.PositionMs++ },
		"clock":    func(s *core.PlaybackState) { s.PositionAt++ },
		"volume":   func(s *core.PlaybackState) { s.Volume = 0.5 },
		"shuffle":  func(s *core.PlaybackState) { s.Shuffle = true },
		"repeat":   func(s *core.PlaybackState) { s.Repeat = core.RepeatAll },
		"next":     func(s *core.PlaybackState) { s.CanNext = false },
		"previous": func(s *core.PlaybackState) { s.CanPrevious = false },
		"seek":     func(s *core.PlaybackState) { s.CanSeek = false },
		"title":    func(s *core.PlaybackState) { s.Track = track("local:track:7", "Sinnerman (live)") },
		"track":    func(s *core.PlaybackState) { s.Track = track("local:track:8", "Sinnerman") },
		"no track": func(s *core.PlaybackState) { s.Track = nil },
		"artwork":  func(s *core.PlaybackState) { tr := *s.Track; tr.ArtworkURL = "/artwork/def"; s.Track = &tr },
	} {
		c := a
		change(&c)
		if vc := reduce(c); va.equal(&vc) {
			t.Errorf("%s: the change went unnoticed", name)
		}
	}
}

func TestUpdateSkipsWhatChangesNothing(t *testing.T) {
	s, b, _ := newFakeSession(t)
	a := playing(track("local:track:7", "Sinnerman"), 0, 1000)

	s.Update(a)
	if got := next(t, b.applied, "the first view"); got.title != "Sinnerman" {
		t.Errorf("applied %+v", got)
	}
	// The same state again, with only invisible differences, shows nothing;
	// the next view to arrive is the paused one.
	for i := 0; i < 100; i++ {
		same := a
		same.Muted = i%2 == 0
		s.Update(same)
	}
	paused := a
	paused.Status = core.StatusPaused
	paused.PositionMs, paused.PositionAt = 4000, 5000
	s.Update(paused)
	if got := next(t, b.applied, "the paused view"); got.status != core.StatusPaused || got.positionMs != 4000 {
		t.Errorf("applied %+v, want the paused view", got)
	}
	s.Close()
	if n := len(b.applied); n != 0 {
		t.Errorf("%d more views were shown", n)
	}
}

// Many goroutines may call Update; the system always ends on the last state.
func TestConcurrentUpdatesEndOnTheLast(t *testing.T) {
	s, b, _ := newFakeSession(t)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				s.Update(playing(track("local:track:7", "Sinnerman"), int64(g*1000+i), 1))
			}
		}()
	}
	wg.Wait()
	final := playing(track("local:track:9", "Final"), 42, 1)
	s.Update(final)
	for {
		if got := next(t, b.applied, "the final view"); got.title == "Final" {
			break
		}
	}
	if n := len(b.applied); n != 0 {
		t.Errorf("%d views after the final one", n)
	}
}

func TestCommandsNeverBlockTheSystem(t *testing.T) {
	s, _, emit := newFakeSession(t)
	for i := 0; i < commandBuffer+20; i++ { // nobody is reading
		emit(Command{Kind: CmdSeekTo, PositionMs: int64(i)})
	}
	for i := 0; i < commandBuffer; i++ {
		if c := next(t, s.Commands(), "a queued command"); c.PositionMs != int64(i) {
			t.Fatalf("command %d = %+v", i, c)
		}
	}
	select {
	case c := <-s.Commands():
		t.Errorf("an extra command got through: %+v", c)
	default:
	}
}

func TestClose(t *testing.T) {
	s, b, emit := newFakeSession(t)
	b.err = errors.New("bus went away")
	s.Update(playing(track("local:track:7", "Sinnerman"), 0, 1))
	next(t, b.applied, "the view")

	if err := s.Close(); !errors.Is(err, b.err) {
		t.Errorf("Close = %v, want the backend's error", err)
	}
	select {
	case <-b.closed:
	default:
		t.Fatal("the backend was not closed")
	}
	select {
	case <-s.done:
	default:
		t.Fatal("the session goroutine is still running")
	}
	if _, ok := <-s.Commands(); ok {
		t.Error("Commands should be closed")
	}
	// Late calls are harmless.
	emit(Command{Kind: CmdPlay})
	s.Update(playing(track("local:track:8", "Late"), 0, 1))
	if err := s.Close(); !errors.Is(err, b.err) {
		t.Errorf("second Close = %v", err)
	}
	if n := len(b.applied); n != 0 {
		t.Errorf("%d views shown after Close", n)
	}
}

func TestOpenFailure(t *testing.T) {
	boom := errors.New("no session bus")
	s, err := newSession(Options{}, true, func(func(Command)) (backend, error) { return nil, boom })
	if !errors.Is(err, boom) || s != nil {
		t.Errorf("newSession = %v, %v", s, err)
	}
}

func TestNoop(t *testing.T) {
	s := Noop()
	s.Update(playing(track("local:track:7", "Sinnerman"), 0, 1))
	select {
	case c := <-s.Commands():
		t.Errorf("a no-op session sent %+v", c)
	default:
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := <-s.Commands(); ok {
		t.Error("Commands should be closed")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPosition(t *testing.T) {
	at := time.UnixMilli(1_000_000)
	for _, tc := range []struct {
		name string
		v    view
		now  time.Time
		want int64
	}{
		{"playing moves on", view{status: core.StatusPlaying, positionMs: 5000, positionAt: at.UnixMilli(), durationMs: 60000}, at.Add(2500 * time.Millisecond), 7500},
		{"paused stays", view{status: core.StatusPaused, positionMs: 5000, positionAt: at.UnixMilli(), durationMs: 60000}, at.Add(time.Hour), 5000},
		{"buffering stays", view{status: core.StatusBuffering, positionMs: 5000, positionAt: at.UnixMilli(), durationMs: 60000}, at.Add(time.Second), 5000},
		{"never past the end", view{status: core.StatusPlaying, positionMs: 59000, positionAt: at.UnixMilli(), durationMs: 60000}, at.Add(time.Minute), 60000},
		{"unknown length", view{status: core.StatusPlaying, positionMs: 59000, positionAt: at.UnixMilli()}, at.Add(time.Minute), 119000},
		{"no clock", view{status: core.StatusPlaying, positionMs: 5000, durationMs: 60000}, at, 5000},
		{"clock ahead of now", view{status: core.StatusPlaying, positionMs: 5000, positionAt: at.UnixMilli(), durationMs: 60000}, at.Add(-time.Second), 5000},
		{"never negative", view{status: core.StatusPaused, positionMs: -20}, at, 0},
	} {
		if got := tc.v.position(tc.now); got != tc.want {
			t.Errorf("%s: position = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestJumped(t *testing.T) {
	base := view{hasTrack: true, trackID: "a", status: core.StatusPlaying, positionMs: 10_000, positionAt: 100_000}
	with := func(change func(*view)) view { v := base; change(&v); return v }
	for _, tc := range []struct {
		name       string
		prev, next view
		want       bool
	}{
		{"nothing new", base, base, false},
		{"played on", base, with(func(v *view) { v.positionMs, v.positionAt = 13_000, 103_000 }), false},
		{"small drift", base, with(func(v *view) { v.positionMs, v.positionAt = 13_300, 103_000 }), false},
		{"paused where it was", base, with(func(v *view) { v.status, v.positionMs, v.positionAt = core.StatusPaused, 13_000, 103_000 }), false},
		{"seek forward", base, with(func(v *view) { v.positionMs, v.positionAt = 60_000, 100_100 }), true},
		{"seek back", base, with(func(v *view) { v.positionMs, v.positionAt = 0, 100_100 }), true},
		{"seek while paused", with(func(v *view) { v.status = core.StatusPaused }), with(func(v *view) { v.status, v.positionMs, v.positionAt = core.StatusPaused, 30_000, 200_000 }), true},
		{"paused for a while", with(func(v *view) { v.status = core.StatusPaused }), with(func(v *view) { v.positionAt = 900_000 }), false},
		{"repeat one starts over", base, with(func(v *view) { v.positionMs, v.positionAt = 0, 300_000 }), true},
		{"another track", base, with(func(v *view) { v.trackID, v.positionMs = "b", 0 }), false},
		{"first track", view{}, base, false},
	} {
		if got := jumped(&tc.prev, &tc.next); got != tc.want {
			t.Errorf("%s: jumped = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestArtwork(t *testing.T) {
	opts := Options{ArtworkPath: func(u string) string {
		if u == "/artwork/abc?s=512" {
			return "/var/cache/swara/abc-512.jpg"
		}
		return ""
	}}
	for _, tc := range []struct {
		opts         Options
		url          string
		file, remote string
	}{
		{opts, "/artwork/abc?s=512", "/var/cache/swara/abc-512.jpg", ""},
		{opts, "/artwork/unknown", "", ""},
		{opts, "https://i.scdn.co/image/ab67616d", "", "https://i.scdn.co/image/ab67616d"},
		{Options{}, "/artwork/abc?s=512", "", ""},
		{Options{}, "http://example.org/a.png", "", "http://example.org/a.png"},
		{Options{}, "javascript:alert(1)", "", ""},
		{opts, "", "", ""},
	} {
		if file, remote := artwork(tc.opts, tc.url); filepath.ToSlash(strings.TrimPrefix(file, filepath.VolumeName(file))) != tc.file || remote != tc.remote {
			t.Errorf("artwork(%q) = %q, %q; want %q, %q", tc.url, file, remote, tc.file, tc.remote)
		}
	}
}

func TestFileURL(t *testing.T) {
	for path, want := range map[string]string{
		"/home/user/.cache/swara/art/a b#1.jpg": "file:///home/user/.cache/swara/art/a%20b%231.jpg",
		"C:/Users/user/AppData/art.png":         "file:///C:/Users/user/AppData/art.png",
	} {
		if got := fileURL(path); got != want {
			t.Errorf("fileURL(%q) = %q, want %q", path, got, want)
		}
	}
}
