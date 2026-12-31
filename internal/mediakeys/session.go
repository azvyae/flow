package mediakeys

import (
	"log/slog"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/azvyae/swara/internal/core"
)

// commandBuffer is how many commands may wait for the player.
const commandBuffer = 32

// view is the part of the playback state the system can show. Update reduces
// every state to a view, and nothing happens unless the view changes.
type view struct {
	status      core.PlaybackStatus
	hasTrack    bool
	trackID     string
	title       string
	artists     []string
	album       string
	albumArtist string
	genre       string
	link        string // where the track lives on the web (Spotify), "" for local files
	artworkURL  string
	trackNumber int
	discNumber  int
	positionMs  int64
	positionAt  int64 // Unix ms at which positionMs was true, 0 = unknown
	durationMs  int64
	volume      float64
	shuffle     bool
	repeat      core.RepeatMode
	canNext     bool
	canPrevious bool
	canSeek     bool
}

func reduce(s core.PlaybackState) view {
	v := view{
		status:      s.Status,
		positionMs:  s.PositionMs,
		positionAt:  s.PositionAt,
		durationMs:  s.DurationMs,
		volume:      min(max(s.Volume, 0), 1),
		shuffle:     s.Shuffle,
		repeat:      s.Repeat,
		canNext:     s.CanNext,
		canPrevious: s.CanPrevious,
	}
	if v.status == "" {
		v.status = core.StatusStopped
	}
	if v.repeat == "" {
		v.repeat = core.RepeatOff
	}
	if t := s.Track; t != nil {
		v.hasTrack = true
		v.trackID = t.ID
		v.title = t.Title
		v.album = t.Album.Title
		v.albumArtist = t.AlbumArtist
		v.genre = t.Genre
		v.link = t.ExternalURL
		v.artworkURL = t.ArtworkURL
		v.trackNumber = t.TrackNumber
		v.discNumber = t.DiscNumber
		for _, a := range t.Artists {
			if a.Name != "" {
				v.artists = append(v.artists, a.Name)
			}
		}
		if v.durationMs <= 0 {
			v.durationMs = t.DurationMs
		}
		v.canSeek = s.CanSeek
	} else {
		// Without a track there is nothing to seek in and no position.
		v.positionMs, v.positionAt, v.durationMs = 0, 0, 0
	}
	return v
}

func (v *view) equal(o *view) bool {
	return v.sameTrack(o) &&
		v.status == o.status &&
		v.positionMs == o.positionMs && v.positionAt == o.positionAt &&
		v.volume == o.volume && v.shuffle == o.shuffle && v.repeat == o.repeat &&
		v.canNext == o.canNext && v.canPrevious == o.canPrevious && v.canSeek == o.canSeek
}

// sameTrack reports whether everything the system shows about the track
// itself is the same.
func (v *view) sameTrack(o *view) bool {
	return v.hasTrack == o.hasTrack && v.trackID == o.trackID &&
		v.title == o.title && slices.Equal(v.artists, o.artists) &&
		v.album == o.album && v.albumArtist == o.albumArtist && v.genre == o.genre &&
		v.link == o.link && v.artworkURL == o.artworkURL &&
		v.trackNumber == o.trackNumber && v.discNumber == o.discNumber &&
		v.durationMs == o.durationMs
}

// position is where playback is at the given moment: the reported position,
// moved forward by the time that has passed if the track is playing.
func (v *view) position(now time.Time) int64 {
	pos := v.positionMs
	if v.status == core.StatusPlaying && v.positionAt > 0 {
		if elapsed := now.UnixMilli() - v.positionAt; elapsed > 0 {
			pos += elapsed
		}
	}
	if v.durationMs > 0 && pos > v.durationMs {
		pos = v.durationMs
	}
	return max(pos, 0)
}

// seekTolerance is how far the position may be from where steady playback
// would have put it before it counts as a jump.
const seekTolerance = 500

// jumped reports whether the position moved in a way that playing on does
// not explain: the user (or the player) seeked.
func jumped(prev, next *view) bool {
	if !prev.hasTrack || !next.hasTrack || prev.trackID != next.trackID {
		return false
	}
	if prev.positionMs == next.positionMs && prev.positionAt == next.positionAt {
		return false
	}
	expected := prev.positionMs
	if prev.status == core.StatusPlaying && prev.positionAt > 0 && next.positionAt > prev.positionAt {
		expected += next.positionAt - prev.positionAt
	}
	diff := next.positionMs - expected
	return diff > seekTolerance || diff < -seekTolerance
}

// artwork finds the picture for a track's artwork URL: a file on disk
// (through Options.ArtworkPath) or, failing that, a web address the system
// can load itself. Both are "" when there is no usable picture.
func artwork(opts Options, raw string) (file, remote string) {
	if raw == "" {
		return "", ""
	}
	if opts.ArtworkPath != nil {
		if p := opts.ArtworkPath(raw); p != "" {
			if abs, err := filepath.Abs(p); err == nil {
				return abs, ""
			}
		}
	}
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		return "", raw
	}
	return "", ""
}

// fileURL writes a path as a file:// address.
func fileURL(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // "C:/Users/..." on Windows
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// backend shows views to one operating system.
type backend interface {
	// apply shows a new view. It is only ever called from the session's
	// goroutine, one call at a time, and only when the view has changed.
	apply(v *view)
	// close removes the player from the system. Called once, from the same
	// goroutine, after the last apply.
	close() error
}

// session is the part every system shares: it turns states into views, drops
// the ones that change nothing, and hands the rest to the backend from one
// goroutine, so Update never waits for the operating system.
type session struct {
	log      *slog.Logger
	commands chan Command

	mu      sync.Mutex
	latest  view
	hasView bool
	closed  bool

	wake chan struct{} // a new view is waiting
	quit chan struct{}
	done chan struct{}
	err  error // result of backend.close
}

// newSession starts the session goroutine and opens the backend on it. Some
// systems tie their media controls to the thread that created them, so with
// lockThread the goroutine keeps its operating system thread to itself.
func newSession(opts Options, lockThread bool, open func(emit func(Command)) (backend, error)) (Session, error) {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	s := &session{
		log:      log,
		commands: make(chan Command, commandBuffer),
		wake:     make(chan struct{}, 1),
		quit:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	opened := make(chan error, 1)
	go s.run(lockThread, open, opened)
	if err := <-opened; err != nil {
		<-s.done
		return nil, err
	}
	return s, nil
}

func (s *session) run(lockThread bool, open func(emit func(Command)) (backend, error), opened chan<- error) {
	defer close(s.done)
	if lockThread {
		// Never unlocked: the thread ends with the goroutine, which is what
		// a thread with per-thread system state should do.
		runtime.LockOSThread()
	}
	b, err := open(s.emit)
	opened <- err
	if err != nil {
		return
	}
	var shown *view
	for {
		select {
		case <-s.wake:
			s.mu.Lock()
			v := s.latest
			s.mu.Unlock()
			// Two quick updates can leave a second wake-up behind for a
			// view that has already been shown.
			if shown != nil && v.equal(shown) {
				continue
			}
			b.apply(&v)
			shown = &v
		case <-s.quit:
			s.err = b.close()
			return
		}
	}
}

func (s *session) Update(state core.PlaybackState) {
	v := reduce(state)
	s.mu.Lock()
	if s.closed || (s.hasView && v.equal(&s.latest)) {
		s.mu.Unlock()
		return
	}
	s.latest, s.hasView = v, true
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default: // a wake-up is already waiting; the goroutine will see this view
	}
}

func (s *session) Commands() <-chan Command { return s.commands }

// emit queues a command from the system. It never blocks: the system's own
// threads call it.
func (s *session) emit(c Command) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.commands <- c:
	default:
		s.log.Warn("mediakeys: the player is not reading commands, dropping one", "command", string(c.Kind))
	}
}

func (s *session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		<-s.done
		return s.err
	}
	s.closed = true
	close(s.commands)
	s.mu.Unlock()
	close(s.quit)
	<-s.done
	return s.err
}
