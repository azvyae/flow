//go:build linux && cgo

package audio

import (
	"math"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/audio/internal/audiotest"
	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/core"
)

// TestPipeWireProcessing plays into a sink of a private PipeWire.
func TestPipeWireProcessing(t *testing.T) {
	// One daemon for both: the connection to it lasts as long as the process.
	pw := audiotest.StartPipeWire(t)
	pw.AddSink("flow-test-a")
	t.Run("sound", func(t *testing.T) { pipeWireSound(t, pw, "flow-test-a") })
	t.Run("exclusive", func(t *testing.T) { pipeWireExclusive(t, "flow-test-a") })
}

// pipeWireSound listens how soon a moved band is heard, and whether the
// equalizer comes and goes without a click or a gap.
func pipeWireSound(t *testing.T, pw *audiotest.PipeWire, sink string) {
	const rate, freq = 48000, 200
	path := writeWAV(t, "tone.wav", rate, 60*rate, func(i int) float64 {
		return 0.25 * math.Sin(2*math.Pi*freq*float64(i)/rate)
	})
	c := 2 * math.Cos(2*math.Pi*freq/rate)
	broken := func(x []float64, i int) float64 { return math.Abs(x[i] - c*x[i-1] + x[i-2]) }

	stop := pw.Record(sink)
	p, err := NewPlayer(Options{Device: sink, Equalizer: core.Equalizer{On: true}})
	must(t, err)
	defer p.Close()
	must(t, p.Play(path))
	var at []int64
	for i := range 8 {
		time.Sleep(300*time.Millisecond + time.Duration(i)*7*time.Millisecond)
		at = append(at, durationToFrames(p.Position().Position, rate))
		// The band around the tone, up and down.
		must(t, p.SetEqualizer(boost(1, float64(6-12*(i%2)))))
	}
	time.Sleep(300 * time.Millisecond)
	if d := p.Details(); d.Underruns != 0 {
		t.Errorf("%d underruns", d.Underruns)
	}
	quantum := 0
	p.do(func() error { quantum = p.stream.(output.Quantumer).Quantum(); return nil })
	x := stop()
	start := 0
	for x[start] == 0 {
		start++
	}
	x = x[start-1:]
	worst, first := 0.0, math.Inf(1)
	for _, from := range at {
		top := func(i int) (v float64) {
			for _, s := range x[i : i+rate/freq] {
				v = max(v, math.Abs(s))
			}
			return v
		}
		i, before := int(from), top(int(from)-rate/freq)
		for math.Abs(top(i)/before-1) < 0.05 {
			i += 24
		}
		ms := float64(i-int(from)) / rate * 1000
		worst, first = max(worst, ms), min(first, ms)
		if ms > 150 {
			t.Errorf("a moved band is heard after %.0f ms", ms)
		}
	}
	click := 0.0
	for i := 100; i < len(x); i++ {
		click = max(click, broken(x, i))
	}
	t.Logf("a moved band is heard after %.0f to %.0f ms, cycles of %d frames; largest break %.5f", first, worst, quantum, click)
	if click > 0.002 {
		t.Errorf("a click of %.4f", click)
	}

	// Off, back to the untouched stream, and on again.
	must(t, p.SetEqualizer(core.Equalizer{}))
	time.Sleep(100 * time.Millisecond)
	for _, turn := range []struct {
		what string
		do   func() error
	}{
		{"to the untouched path", func() error { return p.do(func() error { p.unprocess(); return nil }) }},
		{"to the equalizer", func() error { return p.SetEqualizer(boost(5, 3)) }},
	} {
		stop := pw.Record(sink)
		time.Sleep(300 * time.Millisecond)
		began := time.Now()
		must(t, turn.do())
		took := time.Since(began)
		time.Sleep(400 * time.Millisecond)
		x := stop()[4800:]
		worst, low := 0.0, math.Inf(1)
		for i := 2; i < len(x); i++ {
			worst = max(worst, broken(x, i))
		}
		for i := 0; i+240 < len(x); i += 240 {
			top := 0.0
			for _, v := range x[i : i+240] {
				top = max(top, math.Abs(v))
			}
			low = min(low, top)
		}
		t.Logf("%s: took %v, largest break %.5f, quietest period %.3f", turn.what, took.Round(time.Millisecond), worst, low)
		if worst > 0.002 || low < 0.1 {
			t.Errorf("%s: a click or a gap", turn.what)
		}
	}
}

// pipeWireExclusive switches the equalizer on while the player has the sink
// for itself, which it must keep.
func pipeWireExclusive(t *testing.T, sink string) {
	path := level(t, "a.wav", 48000, 20*48000, 0.25)
	p, err := NewPlayer(Options{Device: sink, Exclusive: true})
	must(t, err)
	defer p.Close()
	must(t, p.Play(path))
	time.Sleep(200 * time.Millisecond)
	for _, on := range []bool{false, true, false} {
		must(t, p.SetEqualizer(core.Equalizer{On: on, Gains: [6]float64{3}}))
		if !on {
			must(t, p.do(func() error { p.unprocess(); return nil }))
		}
		time.Sleep(200 * time.Millisecond)
		d := p.Details()
		if !d.Exclusive || d.ExclusiveDenied != "" || p.State() != core.StatusPlaying {
			t.Fatalf("equalizer %v: %+v", on, d)
		}
	}
	if pos := p.Position().Position; pos < 500*time.Millisecond || pos > 3*time.Second {
		t.Fatalf("position %v", pos)
	}
}
