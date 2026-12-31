package output

import (
	"context"
	"sync"
	"time"

	"github.com/azvyae/flow/internal/audio/ring"
	"github.com/azvyae/flow/internal/core"
)

// Null is a backend that plays to nothing, in real time: a stream takes
// frames at the sample rate and drops them. It stands in for a sound card on
// machines that have none.
type Null struct{}

var nullDevice = core.OutputDevice{ID: "null", Name: "No output", Kind: "virtual", IsDefault: true}

// Name implements Backend.
func (Null) Name() string { return "null" }

// Close implements Backend.
func (Null) Close() error { return nil }

// Devices implements Backend.
func (Null) Devices(context.Context) ([]core.OutputDevice, error) {
	return []core.OutputDevice{nullDevice}, nil
}

// Watch implements Backend.
func (Null) Watch(ctx context.Context) (<-chan []core.OutputDevice, error) {
	return closeOnDone(ctx), nil
}

// Open implements Backend.
func (Null) Open(_ context.Context, cfg Config) (Stream, error) {
	if err := cfg.check(); err != nil {
		return nil, err
	}
	rb := ring.New(cfg.bufferFrames(), cfg.Format.Channels)
	enc := Natural(cfg.Format)
	render := NewRenderer(rb, cfg.Format, enc)
	if cfg.FadeIn {
		render.FadeIn()
	}
	return &nullStream{
		cfg:    cfg,
		ring:   rb,
		render: render,
		events: make(chan Event, 1),
	}, nil
}

// nullPeriod is how often a null stream takes frames, like a device with a
// 20 ms period.
const nullPeriod = 20 * time.Millisecond

type nullStream struct {
	cfg    Config
	ring   *ring.Buffer
	render *Renderer
	events chan Event

	mu     sync.Mutex
	stop   chan struct{} // non-nil while started
	done   chan struct{}
	closed bool
}

func (s *nullStream) Ring() *ring.Buffer    { return s.ring }
func (s *nullStream) Events() <-chan Event  { return s.events }
func (s *nullStream) Need() <-chan struct{} { return nil }
func (s *nullStream) Wake()                 {}
func (s *nullStream) Delay() int64          { return 0 }
func (s *nullStream) SetGain(g float64)     { s.render.SetGain(g) }

func (s *nullStream) Info() Info {
	return Info{
		Device:         nullDevice,
		Encoding:       s.render.enc,
		GraphRate:      s.cfg.Format.SampleRate,
		DeviceRate:     s.cfg.Format.SampleRate,
		DeviceBits:     s.render.enc.Bits(),
		DeviceChannels: s.cfg.Format.Channels,
		Reasons:        []string{"unknown"},
		Notes:          []string{"no device: the samples are dropped"},
	}
}

func (s *nullStream) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil || s.closed {
		return nil
	}
	s.stop, s.done = make(chan struct{}), make(chan struct{})
	go s.run(s.stop, s.done)
	return nil
}

func (s *nullStream) Stop() error {
	s.mu.Lock()
	stop, done := s.stop, s.done
	s.stop, s.done = nil, nil
	s.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
	return nil
}

func (s *nullStream) Close() error {
	s.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.events)
	}
	return nil
}

func (s *nullStream) run(stop, done chan struct{}) {
	defer close(done)
	tick := time.NewTicker(nullPeriod)
	defer tick.Stop()
	rate := s.cfg.Format.SampleRate
	buf := make([]byte, (rate/10+1)*s.render.Stride())
	last := time.Now()
	var owed float64 // frames due but not taken yet
	for {
		select {
		case <-stop:
			return
		case now := <-tick.C:
			owed += now.Sub(last).Seconds() * float64(rate)
			last = now
			frames := min(int(owed), rate/10)
			if frames > 0 {
				s.render.Render(buf, frames, true)
				owed -= float64(frames)
			}
		}
	}
}
