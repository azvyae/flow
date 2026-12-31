package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/audio/ring"
	"github.com/azvyae/flow/internal/core"
)

// Options configure a Player.
type Options struct {
	// Backend is the audio system to play through. Nil picks the one of the
	// operating system (PipeWire, WASAPI, Core Audio).
	Backend output.Backend
	// Device is the output device ID, "" for the system default. See
	// SetDevice.
	Device string
	// Exclusive asks for sole access to the device. See SetExclusive.
	Exclusive bool
	// Buffer is how much decoded audio is kept ahead of the device. Zero
	// means half a second, and half of that with an equalizer or crossfade.
	Buffer time.Duration
	// Equalizer is the equalizer to start with. See SetEqualizer.
	Equalizer core.Equalizer
	// Crossfade is how long tracks overlap, 0 for not at all. See
	// SetCrossfade.
	Crossfade time.Duration
	// Next, when set, is asked for the file to play after the one the
	// player just started to decode; "" means none. It runs on the player's
	// own goroutine: it must return quickly and must not call the Player.
	// SetNext overrides its answer, and like there tracks may crossfade.
	Next func() string
	// Logger receives debug messages. Nil discards them.
	Logger *slog.Logger
}

// ErrClosed is returned by every method of a closed Player.
var ErrClosed = errors.New("audio: player is closed")

// ErrNothingLoaded is returned by Seek and Resume when no track is loaded.
var ErrNothingLoaded = errors.New("audio: no track is loaded")

// Player plays audio files one after another.
//
// All methods are safe for use from any goroutine. Each one is carried out
// by the player's own goroutine and returns when it is done. Do not call a
// Player method from Options.Next.
type Player struct {
	opts    Options
	backend output.Backend
	log     *slog.Logger

	cmds   chan func()
	quit   chan struct{}
	dead   chan struct{}
	events *eventQueue

	// Everything below belongs to the player goroutine.
	state     core.PlaybackStatus
	device    string
	exclusive bool
	volume    float64
	muted     bool
	equalizer core.Equalizer
	crossfade time.Duration

	stream   output.Stream
	format   output.Format // of the open stream
	rb       *ring.Buffer
	cur      *source   // being decoded into the ring
	upcoming []*source // preloaded, in the order they will play
	asked    bool      // Options.Next was asked for the track after cur
	segs     []segment // tracks that are in the ring, oldest first; the last one belongs to cur
	scratch  []int32
	dsp      *processor  // set while the open stream carries processed floats
	mix      *mix        // the overlap being decoded right now
	fadeIn   bool        // the next stream rises from silence
	revert   *time.Timer // goes back to the untouched path

	ended      bool      // the last sample of the last track is in the ring
	drainedAt  time.Time // when the device took the last sample (zero = not yet)
	drainDelay time.Duration
	resumeAt   int64 // frame to start from when there is no stream
	underruns  uint64
	timer      *time.Timer
}

// source is one open file.
type source struct {
	path   string
	dec    Decoder
	af     core.AudioFormat
	format output.Format
	frames int64

	seamless bool // never crossfaded into
}

func (s *source) duration() time.Duration {
	if s.frames <= 0 {
		return 0
	}
	return framesToDuration(s.frames, s.format.SampleRate)
}

// segment is a stretch of one track in the ring.
type segment struct {
	src        *source
	ringStart  int64 // ring frame position of the first frame
	trackStart int64 // track frame at ringStart
	ringEnd    int64 // ring frame position after the last frame, -1 while decoding
	gapless    bool  // follows the previous segment without a break
	started    bool  // EventTrackStarted was sent
	fade       int64 // frames at the start that overlap the previous track
}

// framesToDuration rounds up to the next nanosecond, so that
// durationToFrames gives the same frame back: seeking to a position the
// player reported lands on the frame it was reported for.
func framesToDuration(frames int64, rate int) time.Duration {
	if rate <= 0 || frames <= 0 {
		return 0
	}
	r := int64(rate)
	return time.Duration(frames/r)*time.Second +
		time.Duration((frames%r*int64(time.Second)+r-1)/r)
}

func durationToFrames(d time.Duration, rate int) int64 {
	if d <= 0 {
		return 0
	}
	sec := int64(d / time.Second)
	return sec*int64(rate) + int64(d%time.Second)*int64(rate)/int64(time.Second)
}

// NewPlayer starts a player. It does not open the device until something is
// played.
func NewPlayer(opts Options) (*Player, error) {
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	backend := opts.Backend
	if backend == nil {
		var err error
		if backend, err = output.System(); err != nil {
			// Playing reports the problem; browsing the library still works.
			log.Warn("no audio output", "error", err)
			backend = output.Unavailable(err)
		}
	}
	p := &Player{
		opts:      opts,
		backend:   backend,
		log:       log,
		cmds:      make(chan func()),
		quit:      make(chan struct{}),
		dead:      make(chan struct{}),
		events:    newEventQueue(),
		state:     core.StatusStopped,
		device:    opts.Device,
		exclusive: opts.Exclusive,
		volume:    1,
		equalizer: opts.Equalizer,
		crossfade: clampCrossfade(opts.Crossfade),
		timer:     time.NewTimer(time.Hour),
		revert:    time.NewTimer(time.Hour),
	}
	p.timer.Stop()
	p.revert.Stop()
	go p.run()
	return p, nil
}

// Events delivers what happens, in order. The channel is closed by Close.
// A slow reader delays nothing: events queue up until they are read.
func (p *Player) Events() <-chan Event { return p.events.out }

// do runs fn on the player goroutine and waits for it.
func (p *Player) do(fn func() error) error {
	res := make(chan error, 1)
	select {
	case p.cmds <- func() { res <- fn() }:
		return <-res
	case <-p.dead:
		return ErrClosed
	}
}

// Close stops playback, frees the device and ends the player goroutine.
func (p *Player) Close() error {
	select {
	case <-p.quit:
	default:
		close(p.quit)
	}
	<-p.dead
	return nil
}

// Play starts playing the file from its beginning. What was playing stops.
func (p *Player) Play(path string) error { return p.PlayFrom(path, 0) }

// PlayFrom starts playing the file at the given position.
func (p *Player) PlayFrom(path string, at time.Duration) error {
	return p.do(func() error { return p.load(path, at, true) })
}

// Load makes the file the current track, paused at the given position,
// without opening the device. Resume starts it.
func (p *Player) Load(path string, at time.Duration) error {
	return p.do(func() error { return p.load(path, at, false) })
}

// SetNext names the file to play after the current track. When its sample
// rate, bit depth and channel count equal the current track's, the change
// is gapless, or a crossfade when one is set. An empty path means nothing follows. SetNext may be called at
// any time, also while the last samples of the current track are already
// buffered: as long as the next track has not started to play, it is
// replaced.
func (p *Player) SetNext(path string) error {
	return p.do(func() error { return p.setNext(path, false) })
}

// SetNextSeamless is SetNext for a track that belongs directly behind the
// current one, such as the next one of the same album: it never crossfades.
func (p *Player) SetNextSeamless(path string) error {
	return p.do(func() error { return p.setNext(path, true) })
}

// Pause stops the sound and keeps the position.
func (p *Player) Pause() error { return p.do(p.pause) }

// Resume continues after Pause, Load or a lost device.
func (p *Player) Resume() error { return p.do(p.resume) }

// Stop ends playback and frees the device.
func (p *Player) Stop() error {
	return p.do(func() error {
		p.stop()
		return nil
	})
}

// Seek moves to a position in the track that is being heard, exact to the
// sample. A position past the end ends the track.
func (p *Player) Seek(to time.Duration) error {
	return p.do(func() error { return p.seek(to) })
}

// SetVolume sets the volume, 0 to 1. At exactly 1 samples pass untouched.
// Below 1 the gain is the volume cubed, which is how PipeWire and
// PulseAudio map a volume slider to loudness, and integer output gets TPDF
// dither.
func (p *Player) SetVolume(v float64) error {
	return p.do(func() error {
		p.volume = min(max(v, 0), 1)
		if v != v {
			p.volume = 0
		}
		p.applyGain()
		return nil
	})
}

// SetMuted silences the output without changing the volume. Playback goes
// on.
func (p *Player) SetMuted(muted bool) error {
	return p.do(func() error {
		p.muted = muted
		p.applyGain()
		return nil
	})
}

// SetDevice moves playback to another output device, "" for the system
// default. The ID is the PipeWire node.name, the WASAPI endpoint ID or the
// Core Audio device UID: the same value Soloist takes for --audio-device.
func (p *Player) SetDevice(id string) error {
	return p.do(func() error {
		if id == p.device {
			return nil
		}
		old := p.device
		p.device = id
		if err := p.reopen("device"); err != nil {
			p.device = old
			return err
		}
		return nil
	})
}

// SetExclusive turns exclusive access to the device on or off. When the
// system refuses exclusive access the stream stays shared and SignalPath
// says so.
func (p *Player) SetExclusive(on bool) error {
	return p.do(func() error {
		if on == p.exclusive {
			return nil
		}
		p.exclusive = on
		return p.reopen("exclusive")
	})
}

// State returns the playback status.
func (p *Player) State() core.PlaybackStatus {
	var s core.PlaybackStatus = core.StatusStopped
	p.do(func() error {
		s = p.state
		return nil
	})
	return s
}

// Position returns where playback is, counted in frames the device has
// taken and, as far as the system can tell, played.
func (p *Player) Position() Position {
	var pos Position
	p.do(func() error {
		pos = p.position()
		return nil
	})
	return pos
}

// SignalPath describes what happens to the audio between the file and the
// device. BitPerfect is only true when every step is known to leave the
// samples alone.
func (p *Player) SignalPath() core.SignalPath {
	sp := core.SignalPath{Reasons: []string{}}
	p.do(func() error {
		sp = p.signalPath()
		return nil
	})
	return sp
}

// Details returns the facts SignalPath is built from.
func (p *Player) Details() Details {
	var d Details
	p.do(func() error {
		d = p.details()
		return nil
	})
	return d
}

// ---- the player goroutine ----

func (p *Player) run() {
	defer close(p.dead)
	defer p.events.close()
	defer func() {
		p.closeStream()
		p.dropSources()
		p.timer.Stop()
		p.revert.Stop()
	}()
	for {
		var need <-chan struct{}
		var evs <-chan output.Event
		if p.stream != nil {
			need, evs = p.stream.Need(), p.stream.Events()
		}
		select {
		case fn := <-p.cmds:
			if p.stream != nil && (p.state == core.StatusPlaying || p.state == core.StatusBuffering) {
				// The next track may have begun since the last wake-up. The
				// command is about what is heard now.
				p.boundaries(p.played())
			}
			fn()
		case <-p.timer.C:
		case <-p.revert.C:
			p.unprocess()
		case <-need:
		case ev, ok := <-evs:
			if ok {
				p.onStreamEvent(ev)
			}
		case <-p.quit:
			return
		}
		p.pump()
	}
}

func (p *Player) emit(ev Event) {
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	p.events.push(ev)
}

func (p *Player) setState(s core.PlaybackStatus) {
	if p.state != s {
		p.state = s
		p.emit(Event{Kind: EventState, State: s, Path: p.playingPath()})
	}
}

func (p *Player) emitPosition(reason string) {
	pos := p.position()
	p.emit(Event{Kind: EventPosition, Path: pos.Path, Position: pos.Position, At: pos.At, Reason: reason, Underruns: p.underruns})
}

func (p *Player) playingPath() string {
	if s := p.playing(); s != nil {
		return s.path
	}
	return ""
}

// playing is the source that is being heard: the first one in the ring, or
// the loaded one when nothing is in the ring.
func (p *Player) playing() *source {
	if len(p.segs) > 0 {
		return p.segs[0].src
	}
	return p.cur
}

func (p *Player) gain() float64 {
	if p.muted {
		return 0
	}
	return p.volume * p.volume * p.volume
}

func (p *Player) applyGain() {
	if p.stream != nil {
		p.stream.SetGain(p.gain())
	}
}

func openSource(path string) (*source, error) {
	dec, err := OpenDecoder(path)
	if err != nil {
		return nil, err
	}
	af := dec.Format()
	s := &source{path: path, dec: dec, af: af, frames: dec.Frames()}
	s.format = output.Format{SampleRate: af.SampleRate, Channels: af.Channels, BitDepth: af.BitDepth, Float: dec.Float()}
	if s.format.Float {
		s.format.BitDepth = 32
	}
	if s.format.SampleRate < 1 || s.format.Channels < 1 {
		dec.Close()
		return nil, fmt.Errorf("%s: %w", path, ErrCorrupt)
	}
	return s, nil
}

// inUse reports whether a source is still wanted.
func (p *Player) inUse(s *source) bool {
	if s == p.cur || (p.mix != nil && s == p.mix.out) {
		return true
	}
	for _, u := range p.upcoming {
		if u == s {
			return true
		}
	}
	for i := range p.segs {
		if p.segs[i].src == s {
			return true
		}
	}
	return false
}

func (p *Player) release(s *source) {
	if s != nil && !p.inUse(s) {
		s.dec.Close()
	}
}

func (p *Player) dropSources() {
	old := append([]*source{p.cur}, p.upcoming...)
	for i := range p.segs {
		old = append(old, p.segs[i].src)
	}
	if p.mix != nil {
		old = append(old, p.mix.out)
	}
	p.cur, p.upcoming, p.segs, p.mix = nil, nil, nil, nil
	seen := map[*source]bool{}
	for _, s := range old {
		if s != nil && !seen[s] {
			seen[s] = true
			s.dec.Close()
		}
	}
}

func (p *Player) closeStream() {
	if p.stream != nil {
		p.stream.Close()
		p.stream, p.rb, p.dsp = nil, nil, nil
	}
}

// flush drops what is in the ring: other audio follows.
func (p *Player) flush() {
	p.rb.Flush()
	p.rb.SetFinal(false)
	if p.dsp != nil {
		p.dsp.reset()
	}
}

// openStream opens the device for a track and leaves the stream stopped.
func (p *Player) openStream(src *source) error {
	f, bits := src.format, src.carriedBits()
	processed := p.processing()
	if processed {
		f.Float, f.BitDepth = true, 32
	}
	frames := 0
	if p.opts.Buffer > 0 {
		frames = int(durationToFrames(p.opts.Buffer, f.SampleRate))
	} else if processed {
		// Moving a band processes what is buffered again: keep less.
		frames = f.SampleRate / 4
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := p.backend.Open(ctx, output.Config{
		DeviceID: p.device, Exclusive: p.exclusive, Format: f, BufferFrames: frames, MediaName: src.path,
		Processed: processed, SourceBits: bits, FadeIn: p.fadeIn,
	})
	p.fadeIn = false
	if err != nil {
		return err
	}
	p.stream, p.format, p.rb = st, f, st.Ring()
	p.underruns = 0
	if need := 4096 * f.Channels; len(p.scratch) < need {
		p.scratch = make([]int32, need)
	}
	st.SetGain(p.gain())
	if processed {
		p.dsp = newProcessor(p.rb, f.SampleRate, f.Channels, bits, p.gains())
	}
	return nil
}

// load makes path the current track at the given position.
func (p *Player) load(path string, at time.Duration, start bool) error {
	src, err := openSource(path)
	if err != nil {
		return err
	}
	frame := durationToFrames(at, src.format.SampleRate)
	if src.frames > 0 && frame > src.frames {
		frame = src.frames
	}
	if frame > 0 {
		if err := src.dec.SeekFrame(frame); err != nil {
			src.dec.Close()
			return err
		}
	}
	// The stream is kept when it already has the right format: the new
	// track then starts without the device being reopened.
	keep := p.stream != nil && start && p.fits(src) && (p.dsp != nil) == p.processing() &&
		(p.dsp == nil || p.dsp.bits == src.carriedBits())
	if p.stream != nil {
		p.stream.Stop()
		if keep {
			p.flush()
		} else {
			p.closeStream()
		}
	}
	p.dropSources()
	p.ended, p.drainedAt, p.asked = false, time.Time{}, false
	p.cur, p.resumeAt = src, frame
	if !start {
		p.setState(core.StatusPaused)
		p.emitPosition("start")
		return nil
	}
	p.setState(core.StatusBuffering)
	if err := p.startStream(frame, false); err != nil {
		p.dropSources()
		p.closeStream()
		p.setState(core.StatusStopped)
		return err
	}
	return nil
}

// startStream opens the device if needed, fills the ring from p.cur, which
// must be positioned at frame, and starts the device.
func (p *Player) startStream(frame int64, gapless bool) error {
	if p.stream == nil {
		if err := p.openStream(p.cur); err != nil {
			return err
		}
	}
	p.segs = append(p.segs[:0], segment{src: p.cur, ringStart: p.rb.WritePos(), trackStart: frame, ringEnd: -1, gapless: gapless})
	p.fill()
	if err := p.stream.Start(); err != nil {
		return err
	}
	p.stream.Wake()
	p.setState(core.StatusPlaying)
	return nil
}

func (p *Player) stop() {
	if p.stream != nil {
		p.stream.Stop()
	}
	p.closeStream()
	p.dropSources()
	p.ended, p.drainedAt, p.asked = false, time.Time{}, false
	p.setState(core.StatusStopped)
}

func (p *Player) pause() error {
	if p.state != core.StatusPlaying && p.state != core.StatusBuffering {
		return nil
	}
	if p.stream != nil {
		if err := p.stream.Stop(); err != nil {
			return err
		}
	}
	p.setState(core.StatusPaused)
	p.emitPosition("pause")
	return nil
}

func (p *Player) resume() error {
	if p.state != core.StatusPaused {
		if p.state == core.StatusStopped {
			return ErrNothingLoaded
		}
		return nil
	}
	if p.stream == nil {
		// Loaded but never started, or the device was lost: open it and go
		// on from the remembered frame.
		if p.cur == nil {
			return ErrNothingLoaded
		}
		if err := p.rewind(p.resumeAt); err != nil {
			return err
		}
		if err := p.startStream(p.resumeAt, false); err != nil {
			p.closeStream()
			return err
		}
		p.emitPosition("resume")
		return nil
	}
	if err := p.stream.Start(); err != nil {
		return err
	}
	p.stream.Wake()
	p.setState(core.StatusPlaying)
	p.emitPosition("resume")
	return nil
}

// rewind makes the track that is being heard the one being decoded again,
// positioned at frame, and forgets what is in the ring. Tracks that were
// already in the ring behind it go back to the front of the upcoming ones.
func (p *Player) rewind(frame int64) error {
	heard := p.playing()
	if heard == nil {
		return ErrNothingLoaded
	}
	if len(p.segs) > 1 {
		var later []*source
		for i := 1; i < len(p.segs); i++ {
			src := p.segs[i].src
			if err := src.dec.SeekFrame(0); err != nil {
				p.emit(Event{Kind: EventError, Path: src.path, Err: err})
				continue
			}
			later = append(later, src)
		}
		p.upcoming = append(later, p.upcoming...)
	}
	dropped := p.segs
	if p.mix != nil {
		dropped = append(dropped, segment{src: p.mix.out})
	}
	p.segs, p.cur, p.mix = nil, heard, nil
	for i := range dropped {
		p.release(dropped[i].src)
	}
	if heard.frames > 0 && frame > heard.frames {
		frame = heard.frames
	}
	if err := heard.dec.SeekFrame(frame); err != nil {
		return err
	}
	p.ended, p.drainedAt = false, time.Time{}
	if p.rb != nil {
		p.flush()
	}
	p.resumeAt = frame
	return nil
}

func (p *Player) seek(to time.Duration) error {
	heard := p.playing()
	if heard == nil || p.state == core.StatusStopped {
		return ErrNothingLoaded
	}
	frame := durationToFrames(to, heard.format.SampleRate)
	if heard.frames > 0 && frame > heard.frames {
		frame = heard.frames
	}
	if err := p.rewind(frame); err != nil {
		p.emit(Event{Kind: EventError, Path: heard.path, Err: err})
		return err
	}
	if p.stream != nil {
		p.segs = append(p.segs[:0], segment{src: p.cur, ringStart: p.rb.WritePos(), trackStart: frame, ringEnd: -1, started: true})
		p.fill()
		p.stream.Wake()
	}
	p.emitPosition("seek")
	return nil
}

func (p *Player) setNext(path string, seamless bool) error {
	var src *source
	if path != "" {
		var err error
		if src, err = openSource(path); err != nil {
			return err
		}
		src.seamless = seamless
	}
	old := p.upcoming
	p.upcoming = nil
	if src != nil {
		p.upcoming = []*source{src}
	}
	for _, o := range old {
		p.release(o)
	}
	p.asked = true
	// Tracks whose first samples are already in the ring behind the one
	// being heard are taken back out, from the earliest boundary the device
	// has not reached yet.
	cut, whole := false, true
	for i := 1; i < len(p.segs) && !cut; i++ {
		if p.rb.Truncate(p.segs[i].ringStart) {
			gone := p.segs[i:]
			p.segs, p.cur = p.segs[:i:i], p.segs[i-1].src
			if p.dsp != nil {
				p.dsp.restore(gone[0].ringStart)
			}
			if gone[0].fade > 0 {
				// It overlapped the end of the track before, which is decoded
				// once more, now without it.
				whole = !p.continueDecoding()
			}
			for j := range gone {
				p.release(gone[j].src)
			}
			cut = true
		}
	}
	if cut || p.ended {
		// The track being decoded is complete in the ring: decide again what
		// follows it.
		p.ended, p.drainedAt = false, time.Time{}
		if whole {
			p.advance()
		}
		p.fill()
		if p.stream != nil {
			p.stream.Wake()
		}
	}
	return nil
}

// preload asks Options.Next, once per track, what comes after p.cur.
func (p *Player) preload() {
	if p.asked || p.opts.Next == nil || len(p.upcoming) > 0 {
		return
	}
	p.asked = true
	path := p.opts.Next()
	if path == "" {
		return
	}
	src, err := openSource(path)
	if err != nil {
		p.emit(Event{Kind: EventError, Path: path, Err: err})
		return
	}
	p.upcoming = append(p.upcoming, src)
}

// advance moves on after p.cur has delivered its last frame: to the next
// track without a gap when the formats match, otherwise it marks the ring
// as complete so that the device can drain it.
func (p *Player) advance() {
	if n := len(p.segs); n > 0 && p.segs[n-1].ringEnd < 0 {
		p.segs[n-1].ringEnd = p.rb.WritePos()
	}
	p.preload()
	if len(p.upcoming) > 0 && p.fits(p.upcoming[0]) {
		p.cur, p.upcoming, p.asked = p.upcoming[0], p.upcoming[1:], false
		p.segs = append(p.segs, segment{src: p.cur, ringStart: p.rb.WritePos(), ringEnd: -1, gapless: true})
		p.rb.SetFinal(false)
		return
	}
	p.ended = true
	p.rb.SetFinal(true)
}

// fill decodes into the ring until it is full or the audio ends.
func (p *Player) fill() {
	if p.stream == nil || p.cur == nil {
		return
	}
	if p.dsp != nil {
		p.fillProcessed()
		return
	}
	ch := p.format.Channels
	idle := 0
	for !p.ended {
		p.preload()
		free := p.rb.Free()
		if free < 256 && free < p.rb.Capacity() {
			return
		}
		want := min(free, len(p.scratch)/ch)
		n, err := p.cur.dec.Read(p.scratch[:want*ch])
		if n > 0 {
			p.rb.Write(p.scratch[:n*ch])
			idle = 0
		}
		if err == nil && (n > 0 || idle < 3) {
			if n == 0 {
				idle++
			}
			continue
		}
		if err != nil && err != io.EOF {
			p.emit(Event{Kind: EventError, Path: p.cur.path, Err: err})
		}
		idle = 0
		p.advance()
	}
}

// played is the ring position of the frame that is being heard.
func (p *Player) played() int64 {
	if p.stream == nil {
		return 0
	}
	return p.rb.ReadPos() - p.stream.Delay()
}

// pump runs after every wake-up: it reports tracks that started or ended,
// tops up the ring, handles the end of the audio and decides when to wake
// up next.
func (p *Player) pump() {
	if p.stream == nil || (p.state != core.StatusPlaying && p.state != core.StatusBuffering) {
		p.timer.Stop()
		return
	}
	if u := p.rb.Underruns(); u != p.underruns {
		p.underruns = u
		p.emitPosition("underrun")
	}
	p.boundaries(p.played())
	p.fill()
	p.stream.Wake()
	if p.ended && p.rb.Buffered() == 0 {
		// The device took the last sample. It is heard once the device's own
		// buffer has played out.
		if p.drainedAt.IsZero() {
			p.drainedAt = time.Now()
			p.drainDelay = framesToDuration(max(p.stream.Delay(), 0), p.format.SampleRate)
		}
		if time.Since(p.drainedAt) >= p.drainDelay {
			p.finish()
			return
		}
	}
	p.schedule()
}

// boundaries sends the track-started and track-finished events for the
// tracks that lie before the ring position heard.
func (p *Player) boundaries(heard int64) {
	for len(p.segs) > 0 {
		s := &p.segs[0]
		if !s.started {
			if heard < s.ringStart {
				return
			}
			p.started(s, heard)
		}
		if s.ringEnd < 0 || len(p.segs) < 2 || heard < s.ringEnd {
			return
		}
		// The first frame of the next segment is being heard: this one is over.
		done := s.src
		p.segs = p.segs[1:]
		p.emit(Event{Kind: EventTrackFinished, Path: done.path})
		p.release(done)
	}
}

// started reports that the first frame of a segment is being heard.
func (p *Player) started(s *segment, heard int64) {
	s.started = true
	rate := s.src.format.SampleRate
	at := time.Now()
	pos := framesToDuration(s.trackStart+max(heard-s.ringStart, 0), rate)
	p.emit(Event{Kind: EventTrackStarted, Path: s.src.path, Gapless: s.gapless, Duration: s.src.duration(), Position: pos, At: at})
	p.emit(Event{Kind: EventPosition, Path: s.src.path, Reason: "start", Position: pos, At: at, Underruns: p.underruns})
}

// finish is called when the last sample in the ring has been played.
func (p *Player) finish() {
	for i := range p.segs {
		s := &p.segs[i]
		if !s.started {
			p.started(s, s.ringStart)
		}
		p.emit(Event{Kind: EventTrackFinished, Path: s.src.path})
	}
	// What is still upcoming has another format (or a matching one arrived
	// too late for a gapless change): the device is reopened for it.
	var next *source
	if len(p.upcoming) > 0 {
		next, p.upcoming = p.upcoming[0], p.upcoming[1:]
	}
	rest := p.upcoming
	p.upcoming = nil
	p.stream.Stop()
	p.closeStream()
	p.dropSources()
	p.ended, p.drainedAt, p.asked = false, time.Time{}, false
	if next == nil {
		p.setState(core.StatusStopped)
		return
	}
	p.cur, p.upcoming = next, rest
	if err := p.startStream(0, false); err != nil {
		p.emit(Event{Kind: EventError, Path: next.path, Err: err})
		p.closeStream()
		p.dropSources()
		p.setState(core.StatusStopped)
		return
	}
	p.boundaries(p.played())
	p.schedule()
}

// schedule arms the timer for the next thing that needs attention. A
// backend with a Need channel wakes the player itself.
func (p *Player) schedule() {
	p.timer.Stop()
	if p.stream.Need() != nil {
		return
	}
	rate := p.format.SampleRate
	wait := time.Hour
	if !p.ended {
		// Top the ring up when it is half empty.
		half := int64(p.rb.Capacity() / 2)
		wait = framesToDuration(max(int64(p.rb.Buffered())-half, 0), rate)
	} else if p.drainedAt.IsZero() {
		wait = framesToDuration(int64(p.rb.Buffered()), rate)
	} else {
		wait = p.drainDelay - time.Since(p.drainedAt)
	}
	// A track boundary that comes sooner.
	heard := p.played()
	for i := range p.segs {
		s := &p.segs[i]
		if !s.started && s.ringStart > heard {
			wait = min(wait, framesToDuration(s.ringStart-heard, rate))
		}
		if i == 0 && len(p.segs) > 1 && s.ringEnd > heard {
			wait = min(wait, framesToDuration(s.ringEnd-heard, rate))
		}
	}
	// A little late is better than a little early: an early wake-up finds
	// nothing to do and has to be repeated.
	p.timer.Reset(max(wait+time.Millisecond, 2*time.Millisecond))
}

// reopen closes the stream and opens it again with the current settings,
// at the position that was being heard.
func (p *Player) reopen(why string) error {
	if p.stream == nil {
		return nil // the settings are used when the device is next opened
	}
	wasPlaying := p.state == core.StatusPlaying || p.state == core.StatusBuffering
	heard := p.playing()
	p.stream.Stop()
	frame := p.heardFrame()
	p.closeStream()
	if heard == nil {
		return nil
	}
	if err := p.rewind(frame); err != nil {
		return p.lose(err)
	}
	if !wasPlaying {
		// Paused: the new device is opened by Resume.
		p.emit(Event{Kind: EventDeviceChanged, Path: heard.path})
		return nil
	}
	if err := p.startStream(frame, false); err != nil {
		p.closeStream()
		return p.lose(err)
	}
	p.segs[0].started = true
	p.log.Debug("stream reopened", "why", why, "device", p.device, "frame", frame)
	p.emit(Event{Kind: EventDeviceChanged, Path: heard.path})
	p.emitPosition("resume")
	return nil
}

// lose handles a device that cannot be used: the player pauses where it is.
func (p *Player) lose(err error) error {
	p.setState(core.StatusPaused)
	p.emit(Event{Kind: EventDeviceLost, Path: p.playingPath(), Err: err})
	p.emitPosition("pause")
	return err
}

func (p *Player) onStreamEvent(ev output.Event) {
	switch ev.Kind {
	case output.InfoChanged:
		p.emit(Event{Kind: EventDeviceChanged, Path: p.playingPath()})
	case output.Reopen:
		p.reopen("default device changed")
	case output.Lost:
		heard := p.playing()
		p.stream.Stop()
		frame := p.heardFrame()
		p.closeStream()
		if heard == nil {
			p.setState(core.StatusStopped)
			return
		}
		if err := p.rewind(frame); err != nil {
			p.log.Debug("rewind after device loss", "err", err)
		}
		err := ev.Err
		if err == nil {
			err = errors.New("audio device lost")
		}
		p.lose(err)
	}
}

// heardFrame is the frame of the track being heard that is at the device
// right now.
func (p *Player) heardFrame() int64 {
	if p.stream == nil || len(p.segs) == 0 {
		return p.resumeAt
	}
	s := &p.segs[0]
	frame := s.trackStart + max(p.played()-s.ringStart, 0)
	if s.ringEnd >= 0 {
		frame = min(frame, s.trackStart+s.ringEnd-s.ringStart)
	}
	if !p.drainedAt.IsZero() {
		// The ring is empty and the device plays out its own buffer.
		frame = s.trackStart + p.rb.ReadPos() - s.ringStart -
			durationToFrames(max(p.drainDelay-time.Since(p.drainedAt), 0), s.src.format.SampleRate)
	}
	return max(frame, 0)
}

func (p *Player) position() Position {
	now := time.Now()
	heard := p.playing()
	if heard == nil || p.state == core.StatusStopped {
		return Position{At: now}
	}
	return Position{
		Path:     heard.path,
		Position: framesToDuration(p.heardFrame(), heard.format.SampleRate),
		Duration: heard.duration(),
		At:       now,
		Playing:  p.state == core.StatusPlaying,
	}
}

func (p *Player) details() Details {
	d := Details{
		Backend: p.backend.Name(), ExclusiveAsked: p.exclusive,
		Volume: p.volume, Muted: p.muted, Gain: p.gain(),
	}
	if heard := p.playing(); heard != nil {
		d.Source = heard.format
	}
	if p.stream == nil {
		return d
	}
	info := p.stream.Info()
	d.Encoding = info.Encoding
	d.GraphRate, d.DeviceRate, d.DeviceBits, d.DeviceChannels = info.GraphRate, info.DeviceRate, info.DeviceBits, info.DeviceChannels
	d.Exclusive, d.ExclusiveDenied, d.Resampled = info.Exclusive, info.ExclusiveDenied, info.Resampled
	d.Dither = info.Encoding != output.F32 &&
		((d.Gain < 1 && d.Gain > 0) || !p.exact(d.Source, info.Encoding))
	d.Underruns = p.rb.Underruns()
	d.Notes = append([]string(nil), info.Notes...)
	return d
}

// signalPath fills core.SignalPath from facts only. The reasons keep the
// order the contract gives them.
func (p *Player) signalPath() core.SignalPath {
	sp := core.SignalPath{Reasons: []string{}}
	heard := p.playing()
	if heard == nil || p.state == core.StatusStopped {
		return sp
	}
	af := heard.af
	sp.Source = &af
	switch {
	case !af.Lossless:
		sp.Quality = "lossy"
	case af.SampleRate > 48000 || af.BitDepth > 16:
		sp.Quality = "hires"
	default:
		sp.Quality = "lossless"
	}
	var info output.Info
	if p.stream != nil {
		info = p.stream.Info()
	}
	sp.Device = info.Device
	sp.Output = core.OutputFormat{
		SampleRate: info.DeviceRate, BitDepth: info.DeviceBits, Channels: info.DeviceChannels, Exclusive: info.Exclusive,
	}
	if sp.Output.SampleRate == 0 {
		sp.Output.SampleRate = heard.format.SampleRate
	}
	if sp.Output.BitDepth == 0 && p.stream != nil {
		sp.Output.BitDepth = info.Encoding.Bits()
	}
	if sp.Output.Channels == 0 {
		sp.Output.Channels = heard.format.Channels
	}
	has := func(reason string) bool {
		for _, r := range info.Reasons {
			if r == reason {
				return true
			}
		}
		return false
	}
	add := func(reason string, when bool) {
		if when {
			sp.Reasons = append(sp.Reasons, reason)
		}
	}
	add("resampled", info.Resampled || has("resampled"))
	add("volume", p.gain() != 1 || has("volume"))
	add("equalizer", p.dsp != nil && p.gains() != [6]float64{})
	add("shared", has("shared"))
	add("bluetooth", has("bluetooth"))
	add("lossy_source", !af.Lossless)
	// "unknown" covers what the contract has no word for: a device that
	// cannot be inspected, no open stream, or an encoding that cannot hold
	// the source bits. While two tracks overlap it stands for that.
	add("unknown", has("unknown") || p.stream == nil || p.overlapping() ||
		(af.Lossless && p.stream != nil && !p.exact(heard.format, info.Encoding)))
	sp.BitPerfect = len(sp.Reasons) == 0
	return sp
}

// eventQueue hands events to the reader without ever making the player
// wait for it.
type eventQueue struct {
	out    chan Event
	signal chan struct{}
	done   chan struct{}
	mu     sync.Mutex
	queue  []Event
}

func newEventQueue() *eventQueue {
	q := &eventQueue{out: make(chan Event, 16), signal: make(chan struct{}, 1), done: make(chan struct{})}
	go q.forward()
	return q
}

func (q *eventQueue) push(ev Event) {
	q.mu.Lock()
	q.queue = append(q.queue, ev)
	q.mu.Unlock()
	select {
	case q.signal <- struct{}{}:
	default:
	}
}

func (q *eventQueue) close() { close(q.done) }

// forward moves events to the channel in order. After close it hands what
// is left to a reader that is still there and then closes the channel.
func (q *eventQueue) forward() {
	defer close(q.out)
	for {
		q.mu.Lock()
		if len(q.queue) == 0 {
			q.queue = nil
			q.mu.Unlock()
			select {
			case <-q.signal:
				continue
			case <-q.done:
				q.mu.Lock()
				empty := len(q.queue) == 0
				q.mu.Unlock()
				if empty {
					return
				}
				continue
			}
		}
		ev := q.queue[0]
		q.queue = q.queue[1:]
		q.mu.Unlock()
		select {
		case q.out <- ev:
		case <-q.done:
			select {
			case q.out <- ev:
			default:
				return // nobody is reading any more
			}
		}
	}
}
