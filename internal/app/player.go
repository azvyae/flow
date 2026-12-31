package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/azvyae/flow/internal/audio"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/library"
	"github.com/azvyae/flow/internal/spotify"
)

type playerLibrary interface {
	TracksByID(context.Context, []string) ([]core.Track, error)
	ContextTracks(context.Context, string) ([]core.Track, error)
	Tracks(context.Context, core.ListQuery) (core.TrackPage, error)
	TrackPath(context.Context, string) (string, error)
}

type localPlayback interface {
	Events() <-chan audio.Event
	Play(string) error
	Load(string, time.Duration) error
	SetNext(string) error
	Pause() error
	Resume() error
	Stop() error
	Seek(time.Duration) error
	SetVolume(float64) error
	SetMuted(bool) error
	State() core.PlaybackStatus
	Position() audio.Position
	SignalPath() core.SignalPath
	Details() audio.Details
}

type spotifyPlayback interface {
	Events() <-chan spotify.PlayerEvent
	State() core.PlaybackState
	Queue() core.Queue
	Detail() spotify.PlayerDetail
	Play(context.Context, string, string) error
	PlayTracks(context.Context, []string, int) error
	Pause(context.Context) error
	Resume(context.Context) error
	Next(context.Context) error
	Previous(context.Context) error
	Seek(context.Context, int64) error
	SetVolume(context.Context, float64) error
	SetShuffle(context.Context, bool) error
	SetRepeat(context.Context, core.RepeatMode) error
	AddToQueue(context.Context, string) error
}

// PlayerService coordinates local and Spotify playback and publishes their state and queue.
type PlayerService struct {
	ctx    context.Context
	cancel context.CancelFunc
	lib    playerLibrary
	local  localPlayback
	remote spotifyPlayback
	emit   func(string, any)
	done   chan struct{}
	wake   chan struct{}

	mu           sync.Mutex
	source       core.Source
	stateChanged bool
	queueChanged bool
	stopOnce     sync.Once
	stopErr      error

	localQueue localPlayQueue
	localState core.PlaybackState

	remoteKind    string // the player remote passes calls to, see SpotifySwitch
	remoteMayPlay bool
	remoteOurs    bool // Flow started it, not the user in the Spotify app
	remoteRun     int  // the process remoteMayPlay is about
	remoteQuieted bool // paused by Flow, but Soloist still reports the old status
	remoteMuted   bool
	remoteVolume  float64
	remoteError   string
	remoteTrack   string // the track that plays, "" while nothing does

	plays    int  // counts Play calls, so a newer one replaces a waiting one
	starting bool // the Spotify app is being started

	// See player_recover.go.
	last          *remoteMoment
	lost          bool
	lostRun       int
	lostTimer     *time.Timer
	grace         time.Duration
	recoveredAt   time.Time
	seekTo        *remoteSeek
	soloistNotice bool // localState.Error says that Soloist stopped
}

// NewPlayerService starts listening for playback changes until ctx is canceled.
// The caller retains ownership of the library and the two playback engines.
// remote is a SpotifySwitch, one of its players, or nil.
func NewPlayerService(ctx context.Context, lib *library.Library, local *audio.Player, remote spotifyPlayback, emit func(string, any)) *PlayerService {
	var index playerLibrary
	var files localPlayback
	if lib != nil {
		index = lib
	}
	if local != nil {
		files = local
	}
	return newPlayerService(ctx, index, files, remote, emit)
}

func newPlayerService(ctx context.Context, lib playerLibrary, local localPlayback, remote spotifyPlayback, emit func(string, any)) *PlayerService {
	ctx, cancel := context.WithCancel(ctx)
	p := &PlayerService{
		ctx: ctx, cancel: cancel, lib: lib, local: local, remote: remote, emit: emit,
		done: make(chan struct{}), wake: make(chan struct{}, 1),
		localQueue: localPlayQueue{cursor: -1}, grace: soloistGrace,
		localState: core.PlaybackState{
			Status: core.StatusStopped, Repeat: core.RepeatOff, Volume: 1,
			SignalPath: core.SignalPath{Reasons: []string{}},
		},
	}
	if remote != nil {
		p.remoteKind = remote.Detail().Player
	}
	if local != nil {
		d := local.Details()
		p.localState.Volume, p.localState.Muted = d.Volume, d.Muted
	}
	go p.listen()
	return p
}

func (p *PlayerService) listen() {
	defer close(p.done)
	var local <-chan audio.Event
	var remote <-chan spotify.PlayerEvent
	if p.local != nil {
		local = p.local.Events()
	}
	if p.remote != nil {
		remote = p.remote.Events()
	}
	for p.ctx.Err() == nil {
		select {
		case <-p.ctx.Done():
			return
		case e, ok := <-local:
			if !ok {
				local = nil
				continue
			}
			p.mu.Lock()
			if p.ctx.Err() == nil && p.source == core.SourceLocal {
				p.localEvent(e)
			}
			p.mu.Unlock()
		case e, ok := <-remote:
			if !ok {
				remote = nil
				continue
			}
			p.mu.Lock()
			if p.ctx.Err() == nil {
				p.remoteEvent(e)
			}
			p.mu.Unlock()
		case <-p.wake:
			p.publish()
		}
	}
}

// changed coalesces notifications while keeping callbacks outside the command lock.
func (p *PlayerService) changed(state, queue bool) {
	p.stateChanged = p.stateChanged || state
	p.queueChanged = p.queueChanged || queue
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *PlayerService) publish() {
	p.mu.Lock()
	stateChanged, queueChanged := p.stateChanged, p.queueChanged
	p.stateChanged, p.queueChanged = false, false
	if p.emit == nil || p.ctx.Err() != nil {
		p.mu.Unlock()
		return
	}
	if app, ok := p.remote.(spotifyApp); ok {
		app.SetInUse(p.source == core.SourceSpotify)
	}
	var state core.PlaybackState
	var queue core.Queue
	if stateChanged {
		state = p.stateLocked()
	}
	if queueChanged {
		queue = p.queueLocked()
	}
	p.mu.Unlock()
	if stateChanged && p.ctx.Err() == nil {
		p.emit(core.EventPlayerState, state)
	}
	if queueChanged && p.ctx.Err() == nil {
		p.emit(core.EventPlayerQueue, queue)
	}
}

// State returns the active source's playback state.
func (p *PlayerService) State() core.PlaybackState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stateLocked()
}

func (p *PlayerService) stateLocked() core.PlaybackState {
	if p.starting && !playingStatus(p.localState.Status) {
		return core.PlaybackState{
			Source: core.SourceSpotify, Status: core.StatusBuffering, Repeat: core.RepeatOff,
			Volume: p.localState.Volume, SignalPath: core.SignalPath{Reasons: []string{}},
		}
	}
	if p.source == core.SourceSpotify {
		s := p.remote.State()
		if p.lost {
			s = p.last.state
			track := clonePlayerTrack(*s.Track)
			s.Track, s.SignalPath = &track, clonePlayerSignal(s.SignalPath)
		}
		s.Error = p.remoteError
		if p.remoteMuted {
			s.Muted, s.Volume = true, p.remoteVolume
		}
		if s.Track != nil {
			if s.SignalPath.Source != nil && s.SignalPath.Source.Tier != "" && !s.SignalPath.Source.Lossless {
				s.SignalPath.Reasons = append(s.SignalPath.Reasons, "lossy_source")
			}
			s.SignalPath.Reasons = append(s.SignalPath.Reasons, "unknown")
		}
		return s
	}
	s := p.localState
	s.Source = p.source
	if item := p.localQueue.current(); item != nil {
		track := clonePlayerTrack(item.Track)
		s.Track = &track
		s.CanSeek, s.CanPrevious = true, true
		s.CanNext = p.localQueue.next(s.Repeat, false) >= 0
	}
	s.SignalPath = clonePlayerSignal(s.SignalPath)
	return s
}

// Queue returns the active source's queue in playback order.
func (p *PlayerService) Queue() core.Queue {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.queueLocked()
}

func (p *PlayerService) queueLocked() core.Queue {
	if p.source == core.SourceSpotify {
		if p.lost {
			return p.last.queue
		}
		return p.remote.Queue()
	}
	return p.localQueue.snapshot(p.source)
}

func (p *PlayerService) command(action string, fn func() error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ctx.Err(); err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	return plain(fn())
}

// Play starts an explicit track list or a library context.
func (p *PlayerService) Play(req core.PlayRequest) error {
	if wanted, err := p.prepareSpotify(req); err != nil || !wanted {
		return plain(err)
	}
	return p.command("play", func() error {
		if (req.ContextID == "") == (len(req.TrackIDs) == 0) {
			return errors.New("select a context or a track list")
		}
		ids := req.TrackIDs
		if req.ContextID != "" {
			ids = []string{req.ContextID}
		}
		source, err := playerSource(ids)
		if err != nil {
			return err
		}
		if req.TrackID != "" && (req.ContextID == "" || !strings.HasPrefix(req.TrackID, string(source)+":track:")) {
			return errors.New("the starting track must belong to the playback context")
		}
		if source == core.SourceSpotify {
			return p.playSpotify(req)
		}
		return p.playLocal(req)
	})
}

func playerSource(ids []string) (core.Source, error) {
	if len(ids) == 0 {
		return core.SourceNone, nil
	}
	var source core.Source
	for _, id := range ids {
		prefix, _, _ := strings.Cut(id, ":")
		next := core.Source(prefix)
		switch {
		case next != core.SourceLocal && next != core.SourceSpotify:
			return core.SourceNone, fmt.Errorf("unknown playback source for %q", id)
		case source != core.SourceNone && source != next:
			return core.SourceNone, errors.New("local and Spotify tracks cannot share a queue")
		}
		source = next
	}
	return source, nil
}

// Pause pauses the active source.
func (p *PlayerService) Pause() error { return p.command("pause", p.pause) }

func (p *PlayerService) pause() error {
	p.cancelStart()
	if p.lost {
		p.endSpotify(false)
		return nil
	}
	switch p.source {
	case core.SourceSpotify:
		return p.spotifyCommand(p.pauseSpotify)
	case core.SourceLocal:
		err := p.local.Pause()
		p.refreshLocal()
		return err
	default:
		return nil
	}
}

// Resume resumes the active source.
func (p *PlayerService) Resume() error { return p.command("resume", p.resume) }

func (p *PlayerService) resume() error {
	switch p.source {
	case core.SourceSpotify:
		return p.spotifyCommand(func(ctx context.Context) error {
			p.expectSpotify()
			p.remoteOurs = true
			return p.remote.Resume(ctx)
		})
	case core.SourceLocal:
		if err := p.quietSpotify(p.ctx); err != nil {
			return err
		}
		if p.local.State() == core.StatusStopped {
			return p.selectLocal(p.localQueue.cursor, true)
		}
		err := p.local.Resume()
		if err == nil {
			p.localState.Error = ""
		}
		p.refreshLocal()
		return err
	default:
		return nil
	}
}

// TogglePlay pauses playback or resumes it.
func (p *PlayerService) TogglePlay() error {
	return p.command("toggle playback", func() error {
		if playingStatus(p.stateLocked().Status) {
			return p.pause()
		}
		return p.resume()
	})
}

func playingStatus(status core.PlaybackStatus) bool {
	return status == core.StatusPlaying || status == core.StatusBuffering
}

// Next skips to the following track.
func (p *PlayerService) Next() error {
	return p.command("next track", func() error {
		if p.source == core.SourceSpotify {
			return p.spotifyCommand(p.remote.Next)
		}
		if i := p.localQueue.next(p.localState.Repeat, false); i >= 0 {
			return p.selectPlayable(i, 1, playingStatus(p.local.State()))
		}
		return nil
	})
}

// Previous restarts the track or goes back to the preceding track.
func (p *PlayerService) Previous() error {
	return p.command("previous track", func() error {
		if p.source == core.SourceSpotify {
			return p.spotifyCommand(p.remote.Previous)
		}
		if i := p.localQueue.cursor; i >= 0 {
			if i > 0 && p.local.Position().Position <= 3*time.Second {
				i--
			}
			return p.selectPlayable(i, -1, playingStatus(p.local.State()))
		}
		return nil
	})
}

// SeekTo sets the playback position in milliseconds.
func (p *PlayerService) SeekTo(ms int64) error {
	return p.command("seek", func() error {
		ms = max(0, ms)
		switch p.source {
		case core.SourceSpotify:
			return p.spotifyCommand(func(ctx context.Context) error { return p.remote.Seek(ctx, ms) })
		case core.SourceLocal:
			if p.localState.DurationMs > 0 {
				ms = min(ms, p.localState.DurationMs)
			}
			ms = min(ms, math.MaxInt64/int64(time.Millisecond))
			if p.local.State() == core.StatusStopped {
				if err := p.selectLocal(p.localQueue.cursor, false); err != nil {
					return err
				}
			}
			err := p.local.Seek(time.Duration(ms) * time.Millisecond)
			p.refreshLocal()
			return err
		default:
			return nil
		}
	})
}

// SetVolume sets the volume and lifts mute when the volume is raised.
func (p *PlayerService) SetVolume(volume float64) error {
	return p.command("set volume", func() error {
		if math.IsNaN(volume) {
			volume = 0
		}
		volume = min(max(volume, 0), 1)
		if p.source == core.SourceSpotify {
			return p.setSpotifyVolume(volume)
		}
		if p.local == nil {
			return errors.New("local playback is unavailable")
		}
		if err := p.local.SetVolume(volume); err != nil {
			return err
		}
		p.localState.Volume = volume
		p.refreshLocal()
		if volume > 0 && p.localState.Muted {
			return p.setLocalMuted(false)
		}
		return nil
	})
}

// SetMuted silences or restores the active source.
func (p *PlayerService) SetMuted(muted bool) error {
	return p.command("set mute", func() error {
		if p.source == core.SourceSpotify {
			return p.setSpotifyMuted(muted)
		}
		return p.setLocalMuted(muted)
	})
}

func (p *PlayerService) setLocalMuted(muted bool) error {
	if p.local == nil {
		return errors.New("local playback is unavailable")
	}
	if err := p.local.SetMuted(muted); err != nil {
		return err
	}
	p.localState.Muted = muted
	p.refreshLocal()
	return nil
}

// SetShuffle changes the active source's playback order.
func (p *PlayerService) SetShuffle(on bool) error {
	return p.command("set shuffle", func() error {
		if p.source == core.SourceSpotify {
			return p.spotifyCommand(func(ctx context.Context) error { return p.remote.SetShuffle(ctx, on) })
		}
		if on == p.localState.Shuffle {
			return nil
		}
		p.localState.Shuffle = on
		p.localQueue.shuffleUpcoming(on)
		p.localQueueChanged()
		return nil
	})
}

// SetRepeat sets how the active source repeats tracks.
func (p *PlayerService) SetRepeat(mode core.RepeatMode) error {
	return p.command("set repeat", func() error {
		switch mode {
		case core.RepeatOff, core.RepeatAll, core.RepeatOne:
		default:
			return fmt.Errorf("unknown repeat mode %q", mode)
		}
		if p.source == core.SourceSpotify {
			return p.spotifyCommand(func(ctx context.Context) error { return p.remote.SetRepeat(ctx, mode) })
		}
		p.localState.Repeat = mode
		p.primeLocal()
		p.changed(true, false)
		return nil
	})
}

// StopPlayback stops local playback or pauses Spotify, keeping the queue available.
func (p *PlayerService) StopPlayback() error {
	return p.command("stop playback", func() error {
		switch p.source {
		case core.SourceSpotify:
			return p.pause()
		case core.SourceLocal:
			if err := p.local.Stop(); err != nil {
				return err
			}
			p.localQueue.loadedAt = time.Now()
			p.localQueue.finished, p.localQueue.staged = false, nil
			p.refreshLocal()
		}
		return nil
	})
}

// Stop ends playback and cancels the service's event listener for shutdown.
func (p *PlayerService) Stop() error {
	p.stopOnce.Do(func() {
		p.cancel()
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.local != nil && p.source == core.SourceLocal {
			if err := p.local.Stop(); err != nil {
				p.stopErr = fmt.Errorf("stop local playback: %w", err)
			}
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(p.ctx), 5*time.Second)
		defer cancel()
		defer func() {
			p.resetLocal()
			p.source = core.SourceNone
		}()
		p.forgetSpotify()
		// The Spotify app outlives Flow. What Flow started ends with Flow; what
		// the user started there goes on.
		follows := p.remote != nil && p.remote.Detail().StartsItself && !(p.source == core.SourceSpotify && p.remoteOurs)
		if follows {
			return
		}
		if err := p.quietSpotify(ctx); err != nil {
			p.stopErr = errors.Join(p.stopErr, fmt.Errorf("stop Spotify playback: %w", err))
		}
	})
	<-p.done
	return p.stopErr
}

func clonePlayerTrack(t core.Track) core.Track {
	if t.Artists != nil {
		t.Artists = append([]core.ArtistRef{}, t.Artists...)
	}
	if t.Format != nil {
		f := *t.Format
		t.Format = &f
	}
	return t
}

func clonePlayerSignal(s core.SignalPath) core.SignalPath {
	s.Reasons = append([]string{}, s.Reasons...)
	if s.Source != nil {
		f := *s.Source
		s.Source = &f
	}
	if s.Device.SampleRates != nil {
		s.Device.SampleRates = append([]int{}, s.Device.SampleRates...)
	}
	if s.Device.Bluetooth != nil {
		b := *s.Device.Bluetooth
		if b.Available != nil {
			b.Available = append([]core.BluetoothCodec{}, b.Available...)
		}
		s.Device.Bluetooth = &b
	}
	return s
}

func reportPlaybackError(err error) {
	slog.Warn("playback error", "error", err)
}
