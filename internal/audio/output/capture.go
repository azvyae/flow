package output

import (
	"context"
	"sync"

	"github.com/azvyae/flow/internal/audio/ring"
	"github.com/azvyae/flow/internal/core"
)

// Capture is a backend with no device: every stream records the bytes a
// device would have received, as fast as the player delivers them. Tests use
// it to prove that what comes out is what the file holds.
type Capture struct {
	// Encode picks the device encoding for a format. Nil picks the natural
	// one (see Natural), which is what a device opened in the file's own
	// format gets.
	Encode func(Format) Encoding
	// Quantum is the number of frames one simulated device callback takes.
	// Zero means 1024.
	Quantum int
	// OpenErr, when set, is returned by Open: a device that cannot be opened.
	OpenErr error

	mu       sync.Mutex
	sessions []*CaptureSession
	streams  []*captureStream
	limited  bool  // a budget is in force
	budget   int64 // frames the simulated devices may still take
}

// SetBudget limits how many more frames the simulated devices take, all
// streams together; a negative number lifts the limit. A device that has
// used up the budget simply stops asking, like a paused sound card, which
// lets a test freeze playback at an exact frame.
func (c *Capture) SetBudget(frames int64) {
	c.mu.Lock()
	c.limited, c.budget = frames >= 0, frames
	streams := append([]*captureStream(nil), c.streams...)
	c.mu.Unlock()
	for _, s := range streams {
		s.Wake()
	}
}

// Fail makes the newest stream report that its device is gone, as when a
// USB DAC is unplugged.
func (c *Capture) Fail(err error) {
	c.mu.Lock()
	var s *captureStream
	if n := len(c.streams); n > 0 {
		s = c.streams[n-1]
	}
	c.mu.Unlock()
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return
		}
		select {
		case s.events <- Event{Kind: Lost, Err: err}:
		default:
		}
	}
}

// CaptureSession is what one stream of a Capture backend received.
type CaptureSession struct {
	Config   Config
	Encoding Encoding

	mu       sync.Mutex
	data     []byte
	callback int // device callbacks that delivered frames
}

// Bytes returns a copy of everything the session received so far.
func (s *CaptureSession) Bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.data...)
}

// Frames returns how many frames the session received so far.
func (s *CaptureSession) Frames() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.data) / (s.Encoding.Bytes() * s.Config.Format.Channels)
}

// Sessions returns the streams opened so far, oldest first.
func (c *Capture) Sessions() []*CaptureSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]*CaptureSession(nil), c.sessions...)
}

// Name implements Backend.
func (c *Capture) Name() string { return "capture" }

// Close implements Backend.
func (c *Capture) Close() error { return nil }

var captureDevice = core.OutputDevice{ID: "capture", Name: "Capture", Kind: "virtual", IsDefault: true}

// Devices implements Backend.
func (c *Capture) Devices(context.Context) ([]core.OutputDevice, error) {
	return []core.OutputDevice{captureDevice}, nil
}

// Watch implements Backend: the device list of a Capture never changes.
func (c *Capture) Watch(ctx context.Context) (<-chan []core.OutputDevice, error) {
	return closeOnDone(ctx), nil
}

func closeOnDone(ctx context.Context) <-chan []core.OutputDevice {
	ch := make(chan []core.OutputDevice)
	go func() {
		<-ctx.Done()
		close(ch)
	}()
	return ch
}

// Open implements Backend.
func (c *Capture) Open(_ context.Context, cfg Config) (Stream, error) {
	if c.OpenErr != nil {
		return nil, c.OpenErr
	}
	if err := cfg.check(); err != nil {
		return nil, err
	}
	enc := Natural(cfg.Format)
	if c.Encode != nil {
		enc = c.Encode(cfg.Format)
	}
	quantum := c.Quantum
	if quantum <= 0 {
		quantum = 1024
	}
	rb := ring.New(cfg.bufferFrames(), cfg.Format.Channels)
	s := &captureStream{
		owner:   c,
		session: &CaptureSession{Config: cfg, Encoding: enc},
		ring:    rb,
		render:  NewRenderer(rb, cfg.Format, enc),
		quantum: quantum,
		events:  make(chan Event, 4),
		need:    make(chan struct{}, 1),
		wake:    make(chan struct{}, 1),
		quit:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	if cfg.FadeIn {
		s.render.FadeIn()
	}
	c.mu.Lock()
	c.sessions = append(c.sessions, s.session)
	c.streams = append(c.streams, s)
	c.mu.Unlock()
	go s.run()
	return s, nil
}

type captureStream struct {
	owner   *Capture
	session *CaptureSession
	ring    *ring.Buffer
	render  *Renderer
	quantum int
	events  chan Event
	need    chan struct{}
	wake    chan struct{}
	quit    chan struct{}
	done    chan struct{}

	mu      sync.Mutex
	running bool
	closed  bool
}

func (s *captureStream) Ring() *ring.Buffer    { return s.ring }
func (s *captureStream) Events() <-chan Event  { return s.events }
func (s *captureStream) Need() <-chan struct{} { return s.need }
func (s *captureStream) Delay() int64          { return 0 }
func (s *captureStream) Quantum() int          { return s.quantum }
func (s *captureStream) SetGain(g float64)     { s.render.SetGain(g) }

func (s *captureStream) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *captureStream) Start() error {
	s.mu.Lock()
	s.running = !s.closed
	s.mu.Unlock()
	s.Wake()
	return nil
}

// Stop returns once the simulated device is between two callbacks, so that
// a stopped stream takes nothing more.
func (s *captureStream) Stop() error {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
	return nil
}

func (s *captureStream) Info() Info {
	return Info{
		Device:         captureDevice,
		Encoding:       s.session.Encoding,
		Exclusive:      s.session.Config.Exclusive,
		GraphRate:      s.session.Config.Format.SampleRate,
		DeviceRate:     s.session.Config.Format.SampleRate,
		DeviceBits:     s.session.Encoding.Bits(),
		DeviceChannels: s.session.Config.Format.Channels,
	}
}

func (s *captureStream) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed, s.running = true, false
	s.mu.Unlock()
	close(s.quit)
	<-s.done
	close(s.events)
	return nil
}

// run is the simulated device: while the stream is started it takes one
// quantum after another, and when the ring is empty it asks for more and
// sleeps until the player wakes it.
func (s *captureStream) run() {
	defer close(s.done)
	buf := make([]byte, s.quantum*s.render.Stride())
	progress := false
	for {
		// The callback runs under the lock so that Stop takes effect at a
		// callback boundary and never in the middle of one.
		s.mu.Lock()
		got, allowed := 0, 0
		if s.running {
			got, allowed = s.take(buf)
			if got > 0 {
				s.session.mu.Lock()
				s.session.data = append(s.session.data, buf[:got*s.render.Stride()]...)
				s.session.callback++
				s.session.mu.Unlock()
			}
		}
		running := s.running
		s.mu.Unlock()
		if got > 0 {
			progress = true
			continue
		}
		if progress || (running && allowed > 0) {
			// The player also needs to see the final read position when the
			// budget stops us, so it can report any track boundaries crossed.
			select {
			case s.need <- struct{}{}:
			default:
			}
		}
		progress = false
		select {
		case <-s.wake:
		case <-s.quit:
			return
		}
	}
}

func (s *captureStream) take(buf []byte) (got, allowed int) {
	c := s.owner
	// Keep the read and its budget charge together across SetBudget calls.
	c.mu.Lock()
	defer c.mu.Unlock()
	allowed = s.quantum
	if c.limited {
		allowed = int(min(int64(allowed), c.budget))
	}
	if allowed > 0 {
		got = s.render.Render(buf, allowed, false)
	}
	if c.limited {
		c.budget -= int64(got)
	}
	return got, allowed
}
