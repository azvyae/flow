package audio

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/audio/eq"
	"github.com/azvyae/flow/internal/audio/internal/audiotest"
	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/audio/ring"
	"github.com/azvyae/flow/internal/core"
)

// writeWAV makes a 16-bit stereo file. at gives the sample of a frame.
func writeWAV(t testing.TB, name string, rate, frames int, at func(i int) float64) string {
	t.Helper()
	b := make([]byte, 44+4*frames)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 2)
	binary.LittleEndian.PutUint32(b[24:], uint32(rate))
	binary.LittleEndian.PutUint32(b[28:], uint32(4*rate))
	binary.LittleEndian.PutUint16(b[32:], 4)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(4*frames))
	for i := range frames {
		v := uint16(int16(math.Round(at(i) * 32767)))
		binary.LittleEndian.PutUint16(b[44+4*i:], v)
		binary.LittleEndian.PutUint16(b[46+4*i:], v)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := writeFile(path, b); err != nil {
		t.Fatal(err)
	}
	return path
}

// level is a file that holds one constant value, so that every sample of
// the output tells how much of the file is in it.
func level(t testing.TB, name string, rate, frames int, v float64) string {
	return writeWAV(t, name, rate, frames, func(int) float64 { return v })
}

// left returns the left channel of a float session.
func left(t *testing.T, s *output.CaptureSession) []float64 {
	t.Helper()
	if !s.Config.Format.Float || !s.Config.Processed {
		t.Fatalf("the stream is %v, want processed floats", s.Config.Format)
	}
	w := words(t, s)
	out := make([]float64, len(w)/2)
	for i := range out {
		if w[2*i] != w[2*i+1] {
			t.Fatalf("frame %d: the channels differ", i)
		}
		out[i] = float64(math.Float32frombits(uint32(w[2*i])))
	}
	return out
}

func constant(n int, v float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

// faded is the overlap of two constant tracks.
func faded(n int, a, b float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		s, c := math.Sincos((float64(i) + 0.5) / float64(n) * math.Pi / 2)
		out[i] = a*c + b*s
	}
	return out
}

func join(parts ...[]float64) (out []float64) {
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func near(t *testing.T, what string, got, want []float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d frames, want %d", what, len(got), len(want))
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-4 {
			t.Fatalf("%s: frame %d is %.5f, want %.5f", what, i, got[i], want[i])
		}
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const (
	fadeRate  = 8000
	fadeTrack = 4 * fadeRate // frames
)

// crossRig plays track A, with a crossfade of one second.
func crossRig(t *testing.T) (r *rig, a, b, c string) {
	r = newRig(t, Options{Crossfade: time.Second})
	r.cap.Quantum = 256
	r.cap.SetBudget(0)
	a = level(t, "a.wav", fadeRate, fadeTrack, 0.5)
	b = level(t, "b.wav", fadeRate, fadeTrack, 0.25)
	c = level(t, "c.wav", fadeRate, fadeTrack, -0.25)
	must(t, r.p.Play(a))
	return r, a, b, c
}

// runTo lets the device take frames until it has had total of them.
func (r *rig) runTo(total int) {
	r.t.Helper()
	had := 0
	for _, s := range r.cap.Sessions() {
		had += s.Frames()
	}
	r.cap.SetBudget(int64(total - had))
	r.untilCaptured(total)
}

func (r *rig) finish() []float64 {
	r.t.Helper()
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	if n := len(r.cap.Sessions()); n != 1 {
		r.t.Fatalf("%d streams were opened, want 1", n)
	}
	return left(r.t, r.cap.Sessions()[0])
}

func (r *rig) position(path string, frame int) {
	r.t.Helper()
	pos := r.p.Position()
	if got := durationToFrames(pos.Position, fadeRate); pos.Path != path || got != int64(frame) {
		r.t.Fatalf("position is frame %d of %s, want %d of %s", got, base(pos.Path), frame, base(path))
	}
}

func TestCrossfade(t *testing.T) {
	const s = fadeRate
	r, a, b, _ := crossRig(t)
	must(t, r.p.SetNext(b))
	r.runTo(3 * s)
	r.position(b, 0)
	ev := r.until("start of b", func(ev Event) bool { return ev.Kind == EventTrackStarted && ev.Path == b })
	if ev.Position != 0 || ev.Duration != 4*time.Second {
		t.Fatalf("start of b: %+v", ev)
	}
	r.runTo(3*s + s/2)
	r.position(b, s/2)
	if sp := r.p.SignalPath(); sp.BitPerfect {
		t.Fatal("bit-perfect during an overlap")
	}
	r.runTo(4*s + 100)
	r.position(b, s+100)
	if sp := r.p.SignalPath(); !sp.BitPerfect {
		t.Fatalf("after the overlap: %+v", sp)
	}
	near(t, "A into B", r.finish(), join(constant(3*s, 0.5), faded(s, 0.5, 0.25), constant(3*s, 0.25)))
	want := fmt.Sprintf("state:buffering state:playing started:%[1]s:gapless=false position:start finished:%[1]s started:%[2]s:gapless=true position:start finished:%[2]s state:stopped ", base(a), base(b))
	if got := r.kinds(); got != want {
		t.Fatalf("events: %s", got)
	}
}

func TestCrossfadeIsNotAlwaysMade(t *testing.T) {
	const s = fadeRate
	short := level(t, "short.wav", fadeRate, s, 0.1)
	other := level(t, "other.wav", 11025, 11025, 0.1)

	r, _, b, _ := crossRig(t)
	must(t, r.p.SetNextSeamless(b))
	near(t, "seamless", r.finish(), join(constant(4*s, 0.5), constant(4*s, 0.25)))

	r, _, _, _ = crossRig(t)
	must(t, r.p.SetNext(short))
	near(t, "half of a short track", r.finish(),
		join(constant(4*s-s/2, 0.5), faded(s/2, 0.5, 0.1), constant(s/2, 0.1)))

	r, _, b, _ = crossRig(t)
	must(t, r.p.SetNext(b))
	r.p.do(func() error {
		r.p.upcoming[0].frames = 0 // a file that does not say how long it is
		return nil
	})
	near(t, "unknown length", r.finish(), join(constant(4*s, 0.5), constant(4*s, 0.25)))

	r, _, _, _ = crossRig(t)
	must(t, r.p.SetNext(other))
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	streams := r.cap.Sessions()
	if len(streams) != 2 {
		t.Fatalf("%d streams for two sample rates, want 2", len(streams))
	}
	near(t, "before another rate", left(t, streams[0]), constant(4*s, 0.5))
	near(t, "after another rate", left(t, streams[1]), constant(11025, 0.1))
}

func TestCrossfadeNextReplaced(t *testing.T) {
	const s = fadeRate
	overlap := 3 * s // where it begins
	for _, tc := range []struct {
		name string
		at   int
		next func(a, b, c string) string
		want []float64
	}{
		{"in the ring", overlap - 300, func(a, b, c string) string { return c },
			join(constant(3*s, 0.5), faded(s, 0.5, -0.25), constant(3*s, -0.25))},
		{"cleared", overlap - 300, func(a, b, c string) string { return "" }, constant(4*s, 0.5)},
		{"already heard", overlap + 300, func(a, b, c string) string { return c },
			join(constant(3*s, 0.5), faded(s, 0.5, 0.25), constant(2*s, 0.25), faded(s, 0.25, -0.25), constant(3*s, -0.25))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, a, b, c := crossRig(t)
			must(t, r.p.SetNext(b))
			r.runTo(tc.at)
			r.p.State()
			must(t, r.p.SetNext(tc.next(a, b, c)))
			near(t, tc.name, r.finish(), tc.want)
		})
	}
	t.Run("seamless after all", func(t *testing.T) {
		r, _, b, _ := crossRig(t)
		must(t, r.p.SetNext(b))
		r.runTo(overlap - 300)
		must(t, r.p.SetNextSeamless(b))
		near(t, "seamless", r.finish(), join(constant(4*s, 0.5), constant(4*s, 0.25)))
	})
	t.Run("named after the overlap should have begun", func(t *testing.T) {
		r, _, b, _ := crossRig(t)
		r.runTo(overlap + 300)
		r.p.State()
		must(t, r.p.SetNext(b))
		got := r.finish()
		// What is buffered stays; the rest of the track is overlapped.
		n := 8*s - len(got)
		if n < s/4 || n > s-300 {
			t.Fatalf("an overlap of %d frames", n)
		}
		near(t, "late", got, join(constant(4*s-n, 0.5), faded(n, 0.5, 0.25), constant(4*s-n, 0.25)))
	})
}

func TestCrossfadeControls(t *testing.T) {
	const s = fadeRate
	overlap := 3 * s
	t.Run("pause", func(t *testing.T) {
		r, _, b, _ := crossRig(t)
		must(t, r.p.SetNext(b))
		r.runTo(overlap + 1000)
		must(t, r.p.Pause())
		r.position(b, 1000)
		must(t, r.p.Resume())
		near(t, "paused in the overlap", r.finish(), join(constant(3*s, 0.5), faded(s, 0.5, 0.25), constant(3*s, 0.25)))
	})
	t.Run("seek in the overlap", func(t *testing.T) {
		r, _, b, _ := crossRig(t)
		must(t, r.p.SetNext(b))
		r.runTo(overlap + 1000)
		must(t, r.p.Seek(2*time.Second))
		r.position(b, 2*s)
		near(t, "seek", r.finish(), join(constant(3*s, 0.5), faded(s, 0.5, 0.25)[:1000], constant(2*s, 0.25)))
	})
	t.Run("seek back before a buffered overlap", func(t *testing.T) {
		r, a, b, _ := crossRig(t)
		must(t, r.p.SetNext(b))
		r.runTo(overlap - 300)
		must(t, r.p.Seek(time.Second))
		r.position(a, s)
		near(t, "seek back", r.finish(),
			join(constant(overlap-300, 0.5), constant(2*s, 0.5), faded(s, 0.5, 0.25), constant(3*s, 0.25)))
	})
	t.Run("seek into the end", func(t *testing.T) {
		r, _, b, _ := crossRig(t)
		must(t, r.p.SetNext(b))
		r.runTo(500)
		must(t, r.p.Seek(3500*time.Millisecond))
		near(t, "seek into the end", r.finish(),
			join(constant(500, 0.5), faded(s/2, 0.5, 0.25), constant(4*s-s/2, 0.25)))
	})
	t.Run("skip", func(t *testing.T) {
		r, _, b, c := crossRig(t)
		must(t, r.p.SetNext(b))
		r.runTo(overlap + 1000)
		must(t, r.p.Play(c))
		r.position(c, 0)
		near(t, "skip", r.finish(), join(constant(3*s, 0.5), faded(s, 0.5, 0.25)[:1000], constant(4*s, -0.25)))
	})
	t.Run("device change", func(t *testing.T) {
		r, _, b, _ := crossRig(t)
		must(t, r.p.SetNext(b))
		r.runTo(overlap + 1000)
		must(t, r.p.SetDevice("other"))
		r.position(b, 1000)
		r.cap.SetBudget(-1)
		r.untilState(core.StatusStopped)
		near(t, "device change", left(t, r.cap.Sessions()[1]), constant(4*s-1000, 0.25))
	})
	t.Run("switched off", func(t *testing.T) {
		r, _, b, _ := crossRig(t)
		must(t, r.p.SetNext(b))
		must(t, r.p.SetCrossfade(0))
		near(t, "off", r.finish(), join(constant(4*s, 0.5), constant(4*s, 0.25)))
	})
}

func TestCrossfadeOfLoudTracksStaysBelowFullScale(t *testing.T) {
	r := newRig(t, Options{Crossfade: time.Second})
	r.cap.SetBudget(0)
	a := level(t, "a.wav", fadeRate, fadeTrack, 1)
	must(t, r.p.Play(a))
	must(t, r.p.SetNext(a))
	r.p.do(func() error { r.p.upcoming[0].path = "again"; return nil })
	for i, v := range r.finish() {
		if v > 1 {
			t.Fatalf("frame %d is %v", i, v)
		}
	}
}

// TestProcessedFlatIsExact: with only a crossfade on, samples outside an
// overlap still arrive bit for bit, as floats.
func TestProcessedFlatIsExact(t *testing.T) {
	for _, name := range []string{"a_44_16_2.flac", "a_96_24_2.flac", "a_44_16_2.ogg"} {
		r := newRig(t, Options{Crossfade: time.Second, Equalizer: core.Equalizer{On: true}})
		r.cap.SetBudget(0)
		must(t, r.p.Play(audiotest.Path(name)))
		sp := r.p.SignalPath()
		r.cap.SetBudget(-1)
		r.untilState(core.StatusStopped)
		if want := sp.Quality != "lossy"; sp.BitPerfect != want {
			t.Fatalf("%s: %+v", name, sp)
		}
		fx := audiotest.Find(t, name)
		got, ref := words(t, r.cap.Sessions()[0]), decodeAll(t, name)
		if !fx.Float && fx.Codec != "vorbis" {
			for i, w := range got {
				got[i] = int32(float64(math.Float32frombits(uint32(w))) * math.Ldexp(1, fx.Bits-1))
			}
		}
		equal(t, name, got, ref)
	}
}

func boost(band int, db float64) core.Equalizer {
	e := core.Equalizer{On: true}
	e.Gains[band] = db
	return e
}

// TestEqualizerMatchesTheFilter: what arrives is the file through eq.Filter,
// also when bands are moved, which replaces samples that are in the ring.
func TestEqualizerMatchesTheFilter(t *testing.T) {
	const rate, frames = 44100, 60000
	path := writeWAV(t, "noise.wav", rate, frames, func(i int) float64 {
		return 0.3*math.Sin(float64(i)*0.01) + 0.2*math.Sin(float64(i)*float64(i%97)*0.3)
	})
	r := newRig(t, Options{Equalizer: boost(1, 6)})
	r.cap.SetBudget(0)
	must(t, r.p.Play(path))
	sp := r.p.SignalPath()
	if sp.BitPerfect || len(sp.Reasons) != 1 || sp.Reasons[0] != "equalizer" {
		t.Fatalf("signal path: %+v", sp)
	}
	d, err := OpenDecoder(path)
	must(t, err)
	defer d.Close()
	pcm, err := audiotest.ReadAll(d, 1024)
	must(t, err)
	want := make([]float32, len(pcm))
	toFloat(want, pcm, output.Format{BitDepth: 16})
	f := eq.NewFilter(rate, 2, boost(1, 6).Gains)
	at, margin := 0, 1024+256+rate/200
	for i, move := range []int{5000, 5000, 9111, 20480, 21000} {
		r.runTo(move)
		e := boost(i%6, float64(i*3-6))
		must(t, r.p.SetEqualizer(e))
		if i == 0 {
			continue // replaced by the next one before it was heard
		}
		f.Process(want[2*at : 2*(move+margin)])
		at = move + margin
		f.Set(e.Gains)
	}
	f.Process(want[2*at:])
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	got := words(t, r.cap.Sessions()[0])
	if len(got) != len(want) {
		t.Fatalf("%d samples, want %d", len(got), len(want))
	}
	for i := range got {
		// Where the coefficient updates fall differs a little after a move.
		if v := math.Float32frombits(uint32(got[i])); math.Abs(float64(v-want[i])) > 0.02 {
			t.Fatalf("sample %d is %v, want %v", i, v, want[i])
		}
	}
	for i := 0; i < 2*(5000+margin); i++ {
		if math.Float32frombits(uint32(got[i])) != want[i] {
			t.Fatalf("sample %d before the first move differs", i)
		}
	}
}

// graph is a backend like PipeWire's: all streams are mixed, cycle by
// cycle, on one clock that runs faster than real time.
type graph struct {
	output.Capture // for the methods that do not matter here
	mu             sync.Mutex
	streams        []*graphStream
	out            []float64 // left channel of the mix
	dry            int       // cycles in which no stream was running
	period         time.Duration
	exclusive      bool
	stop           chan struct{}
}

const graphQuantum = 1024

type graphStream struct {
	g      *graph
	cfg    output.Config
	rb     *ring.Buffer
	render *output.Renderer
	events chan output.Event
	need   chan struct{}
	on     bool
}

func newGraph(t *testing.T) *graph {
	g := &graph{stop: make(chan struct{}), period: 5 * time.Millisecond}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(g.period)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				g.cycle()
			case <-g.stop:
				return
			}
		}
	}()
	t.Cleanup(func() { close(g.stop); <-done })
	return g
}

func (g *graph) cycle() {
	g.mu.Lock()
	defer g.mu.Unlock()
	var sum [graphQuantum]float64
	running := false
	for _, s := range g.streams {
		if !s.on {
			continue
		}
		running = true
		buf := make([]byte, graphQuantum*s.render.Stride())
		s.render.Render(buf, graphQuantum, true)
		select {
		case s.need <- struct{}{}: // the clock is too fast for the player's timer
		default:
		}
		for i := range sum {
			sum[i] += float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[i*s.render.Stride():])))
		}
	}
	if running {
		g.out = append(g.out, sum[:]...)
	} else if len(g.out) > 0 {
		g.dry++
	}
}

func (g *graph) Open(_ context.Context, cfg output.Config) (output.Stream, error) {
	s := &graphStream{g: g, cfg: cfg, rb: ring.New(cfg.Format.SampleRate/2, cfg.Format.Channels), events: make(chan output.Event, 1), need: make(chan struct{}, 1)}
	s.render = output.NewRenderer(s.rb, cfg.Format, output.F32)
	if cfg.FadeIn {
		s.render.FadeIn()
	}
	g.mu.Lock()
	g.streams = append(g.streams, s)
	g.mu.Unlock()
	return s, nil
}

func (s *graphStream) set(on bool) error {
	s.g.mu.Lock()
	s.on = on
	s.g.mu.Unlock()
	return nil
}

func (s *graphStream) Ring() *ring.Buffer          { return s.rb }
func (s *graphStream) Start() error                { return s.set(true) }
func (s *graphStream) Stop() error                 { return s.set(false) }
func (s *graphStream) Close() error                { return s.set(false) }
func (s *graphStream) SetGain(v float64)           { s.render.SetGain(v) }
func (s *graphStream) Delay() int64                { return 0 }
func (s *graphStream) Events() <-chan output.Event { return s.events }
func (s *graphStream) Need() <-chan struct{}       { return s.need }
func (s *graphStream) Wake()                       {}
func (s *graphStream) Quantum() int                { return graphQuantum }
func (s *graphStream) Info() output.Info {
	return output.Info{Encoding: output.F32, Exclusive: s.g.exclusive, DeviceRate: s.cfg.Format.SampleRate}
}

func (g *graph) await(t *testing.T, frames int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		g.mu.Lock()
		n := len(g.out)
		g.mu.Unlock()
		if n >= frames {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("the graph stopped at %d frames, want %d", n, frames)
		}
	}
}

// TestSwitchingWhilePlaying turns the equalizer on, off and on again while a
// steady tone plays on a mixing device, waits for the return to the
// untouched path, and looks for gaps, jumps and level changes in the mix.
func TestSwitchingWhilePlaying(t *testing.T) {
	const rate = 48000
	path := writeWAV(t, "tone.wav", rate, 60*rate, func(i int) float64 {
		return 0.5 * math.Sin(2*math.Pi*200*float64(i)/rate)
	})
	g := newGraph(t)
	p, err := NewPlayer(Options{Backend: g})
	must(t, err)
	defer p.Close()
	must(t, p.Play(path))
	g.await(t, 20000)
	// The band moves nothing at 200 Hz to speak of, but the path changes.
	must(t, p.SetEqualizer(boost(5, -3)))
	if sp := p.SignalPath(); len(sp.Reasons) != 1 || sp.Reasons[0] != "equalizer" {
		t.Fatalf("on: %+v", sp)
	}
	g.await(t, 80000)
	must(t, p.SetEqualizer(core.Equalizer{}))
	must(t, p.SetEqualizer(boost(5, -3)))
	g.await(t, 140000)
	must(t, p.SetEqualizer(core.Equalizer{}))
	if n := len(g.streams); n != 2 {
		t.Fatalf("%d streams, want 2 while still comparing", n)
	}
	g.await(t, 200000)
	must(t, p.do(func() error { p.unprocess(); return nil }))
	sp := p.SignalPath()
	pos := p.Position()
	g.await(t, 260000)
	must(t, p.Stop())
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.streams) != 3 || g.streams[2].cfg.Format.Float || g.streams[2].cfg.Processed {
		t.Fatalf("%d streams, the last one is %+v", len(g.streams), g.streams[len(g.streams)-1].cfg)
	}
	if !sp.BitPerfect {
		t.Fatalf("off: %+v", sp)
	}
	if pos.Path != path || pos.Position < time.Second {
		t.Fatalf("position %+v", pos)
	}
	if g.dry > 0 {
		t.Fatalf("%d cycles without sound", g.dry)
	}
	// A pure tone fulfils y[n] = 2cos(w)y[n-1] - y[n-2]; a jump does not.
	c, worst := 2*math.Cos(2*math.Pi*200/rate), 0.0
	for i := 2; i < 260000; i++ {
		worst = max(worst, math.Abs(g.out[i]-c*g.out[i-1]+g.out[i-2]))
	}
	t.Logf("largest irregularity %.5f", worst)
	if worst > 0.002 {
		t.Fatalf("a jump of %.4f", worst)
	}
	// Every period keeps its level, also in the handovers.
	for i := 0; i+240 < 260000; i += 240 {
		top := 0.0
		for _, v := range g.out[i : i+240] {
			top = max(top, math.Abs(v))
		}
		if top < 0.47 || top > 0.51 {
			t.Fatalf("the level is %.3f at frame %d", top, i)
		}
	}
}

func TestSwitchingAnExclusiveStream(t *testing.T) {
	path := level(t, "a.wav", 48000, 20*48000, 0.5)
	g := newGraph(t)
	g.exclusive = true
	p, err := NewPlayer(Options{Backend: g, Exclusive: true})
	must(t, err)
	defer p.Close()
	must(t, p.Play(path))
	g.await(t, 20000)
	must(t, p.SetEqualizer(boost(3, 6)))
	g.await(t, 60000)
	must(t, p.Stop())
	g.mu.Lock()
	defer g.mu.Unlock()
	last := 0.0
	for i, v := range g.out {
		if math.Abs(v-last) > 0.5/graphQuantum+1e-3 && i > 0 {
			t.Fatalf("a step from %.3f to %.3f at frame %d", last, v, i)
		}
		last = v
	}
}

// TestSwitchingWhilePaused must keep the position and not start the sound.
func TestSwitchingWhilePaused(t *testing.T) {
	r := newRig(t, Options{})
	r.cap.SetBudget(0)
	a := level(t, "a.wav", fadeRate, fadeTrack, 0.5)
	must(t, r.p.Play(a))
	r.runTo(1000)
	must(t, r.p.Pause())
	must(t, r.p.SetEqualizer(boost(2, -6)))
	r.position(a, 1000)
	if st := r.p.State(); st != core.StatusPaused {
		t.Fatal(st)
	}
	must(t, r.p.Resume())
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	s := r.cap.Sessions()
	if len(s) != 2 || len(left(t, s[1])) != fadeTrack-1000 {
		t.Fatalf("%d streams, the second one took %d frames", len(s), s[len(s)-1].Frames())
	}
}

// TestBusyControls uses everything at once from several goroutines; the
// race detector and the player's own bookkeeping have to survive it.
func TestBusyControls(t *testing.T) {
	g := newGraph(t)
	files := []string{
		level(t, "a.wav", fadeRate, fadeTrack, 0.5), level(t, "b.wav", fadeRate, fadeTrack, 0.2),
		audiotest.Path("a_44_16_2.flac"), audiotest.Path("b_44_16_2.flac"),
	}
	p, err := NewPlayer(Options{Backend: g, Crossfade: 300 * time.Millisecond})
	must(t, err)
	must(t, p.Play(files[0]))
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for i := range 60 {
				switch (i*7 + w*3) % 11 {
				case 0, 1, 2:
					p.SetEqualizer(boost(i%6, float64(i%24-12)))
				case 3:
					p.SetNext(files[(i+w)%4])
				case 4:
					p.Seek(time.Duration(i%8) * 500 * time.Millisecond)
				case 5:
					p.SetCrossfade(time.Duration(i%3) * 200 * time.Millisecond)
				case 6:
					p.Play(files[(i+w)%4])
				case 7:
					p.Pause()
					p.Resume()
				case 8:
					p.SetEqualizer(core.Equalizer{})
				case 9:
					p.do(func() error { p.unprocess(); return nil })
				default:
					p.SetNextSeamless(files[(i+w)%4])
				}
			}
		})
	}
	wg.Wait()
	must(t, p.Close())
	for range p.Events() {
	}
}

// BenchmarkPlayback decodes a WAV file and fills the ring; one iteration is
// one second of audio.
func BenchmarkPlayback(b *testing.B) {
	for _, rate := range []int{44100, 192000} {
		path := writeWAV(b, "a.wav", rate, 2*rate, func(i int) float64 { return 0.4 * math.Sin(float64(i)*0.05) })
		for _, mode := range []string{"untouched", "equalizer", "crossfade", "moving"} {
			b.Run(fmt.Sprintf("%d/%s", rate, mode), func(b *testing.B) {
				src, err := openSource(path)
				must(b, err)
				defer src.dec.Close()
				tail, err := openSource(path)
				must(b, err)
				defer tail.dec.Close()
				rb := ring.New(rate/4, 2)
				p := &Player{cur: src, rb: rb, format: src.format, scratch: make([]int32, 2*processFrames)}
				var gains [6]float64
				if mode != "untouched" {
					if mode != "crossfade" {
						gains = [6]float64{6, 4, -1, -1, 2, 5}
					}
					p.dsp = newProcessor(rb, rate, 2, 16, gains)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					must(b, src.dec.SeekFrame(0))
					must(b, tail.dec.SeekFrame(0))
					p.mix = &mix{out: tail, total: int64(rate)}
					for done := 0; done < rate; {
						n, err := src.dec.Read(p.scratch[:2*min(processFrames, rate-done)])
						must(b, err)
						if p.dsp == nil {
							rb.Write(p.scratch[:2*n])
						} else {
							toFloat(p.dsp.block[:2*n], p.scratch, src.format)
							if mode == "crossfade" {
								p.blend(n)
							}
							p.dsp.put(n)
							// Sixty moves a second, each remaking the ring's content.
							for i := 0; mode == "moving" && i < 60*n/rate+1; i++ {
								gains[2] = float64((done + i) % 9)
								p.dsp.move(gains, 0)
							}
						}
						done += n
						if rb.Free() < processFrames {
							rb.Skip(rb.ReadPos() + processFrames)
						}
					}
				}
				b.ReportMetric(b.Elapsed().Seconds()/float64(b.N)*100, "%core")
			})
		}
	}
}
