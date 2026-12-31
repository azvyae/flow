package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/audio/internal/audiotest"
	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/core"
)

// rig is a player on a capture backend plus everything it has reported.
type rig struct {
	t      *testing.T
	cap    *output.Capture
	p      *Player
	events []Event
}

func newRig(t *testing.T, opts Options) *rig {
	t.Helper()
	r := &rig{t: t, cap: &output.Capture{}}
	opts.Backend = r.cap
	p, err := NewPlayer(opts)
	if err != nil {
		t.Fatal(err)
	}
	r.p = p
	t.Cleanup(func() { p.Close() })
	return r
}

// until reads events until one matches. A player that never gets there
// fails the test after a generous timeout instead of hanging it.
func (r *rig) until(what string, match func(Event) bool) Event {
	r.t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case ev, ok := <-r.p.Events():
			if !ok {
				r.t.Fatalf("events closed while waiting for %s", what)
			}
			r.events = append(r.events, ev)
			if match(ev) {
				return ev
			}
		case <-deadline:
			r.t.Fatalf("timed out waiting for %s; events so far: %s", what, r.kinds())
		}
	}
}

func (r *rig) untilState(s core.PlaybackStatus) {
	r.t.Helper()
	r.until("state "+string(s), func(ev Event) bool { return ev.Kind == EventState && ev.State == s })
}

// untilCaptured waits until the simulated devices took the given number of
// frames in total.
func (r *rig) untilCaptured(frames int) {
	r.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		total := 0
		for _, s := range r.cap.Sessions() {
			total += s.Frames()
		}
		if total >= frames {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("the device took %d frames, want %d", total, frames)
		}
		// Let the capture goroutine run; a round trip through the player
		// goroutine yields without sleeping.
		r.p.State()
	}
}

func (r *rig) kinds() string {
	var b bytes.Buffer
	for _, ev := range r.events {
		switch ev.Kind {
		case EventState:
			fmt.Fprintf(&b, "state:%s ", ev.State)
		case EventTrackStarted:
			fmt.Fprintf(&b, "started:%s:gapless=%v ", base(ev.Path), ev.Gapless)
		case EventTrackFinished:
			fmt.Fprintf(&b, "finished:%s ", base(ev.Path))
		case EventPosition:
			fmt.Fprintf(&b, "position:%s ", ev.Reason)
		case EventError:
			fmt.Fprintf(&b, "error:%s ", base(ev.Path))
		default:
			fmt.Fprintf(&b, "%s ", ev.Kind)
		}
	}
	return b.String()
}

func base(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' || path[i] == '\\' {
			return path[i+1:]
		}
	}
	return path
}

// words turns what a capture session received back into sample values at
// the source bit depth. It fails when padding bits are not zero.
func words(t *testing.T, s *output.CaptureSession) []int32 {
	t.Helper()
	raw := s.Bytes()
	f := s.Config.Format
	width := s.Encoding.Bytes()
	out := make([]int32, 0, len(raw)/width)
	for i := 0; i+width <= len(raw); i += width {
		var v int32
		switch s.Encoding {
		case output.S16:
			v = int32(int16(binary.LittleEndian.Uint16(raw[i:])))
		case output.S24:
			v = int32(int8(raw[i+2]))<<16 | int32(raw[i+1])<<8 | int32(raw[i])
		default:
			v = int32(binary.LittleEndian.Uint32(raw[i:]))
		}
		if !f.Float && s.Encoding != output.F32 {
			pad := uint(s.Encoding.Bits() - f.BitDepth)
			if v&(1<<pad-1) != 0 {
				t.Fatalf("sample %d has non-zero padding bits", i/width)
			}
			v >>= pad
		}
		out = append(out, v)
	}
	return out
}

// decodeAll is the reference: the file decoded straight from the decoder.
func decodeAll(t *testing.T, name string) []int32 {
	t.Helper()
	d, err := OpenDecoder(audiotest.Path(name))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pcm, err := audiotest.ReadAll(d, 1024)
	if err != nil {
		t.Fatal(err)
	}
	return pcm
}

func equal(t *testing.T, what string, got, want []int32) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d samples, want %d", what, len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: sample %d is %d, want %d", what, i, got[i], want[i])
		}
	}
}

// TestBitExactEveryLosslessFixture is the central promise: for every
// lossless file, what the device receives is the PCM the file was made
// from, checked against the hash ffmpeg computed when the fixture was made.
func TestBitExactEveryLosslessFixture(t *testing.T) {
	for _, fx := range audiotest.Select(t, func(f audiotest.Fixture) bool { return f.Lossless }) {
		t.Run(fx.File, func(t *testing.T) {
			r := newRig(t, Options{})
			r.cap.SetBudget(0)
			if err := r.p.Play(audiotest.Path(fx.File)); err != nil {
				t.Fatal(err)
			}
			sp := r.p.SignalPath()
			r.cap.SetBudget(-1)
			r.untilState(core.StatusStopped)
			sessions := r.cap.Sessions()
			if len(sessions) != 1 {
				t.Fatalf("%d streams were opened, want 1", len(sessions))
			}
			s := sessions[0]
			if s.Config.Format.SampleRate != fx.Rate || s.Config.Format.Channels != fx.Channels {
				t.Fatalf("device opened as %v, the file is %d Hz %d ch", s.Config.Format, fx.Rate, fx.Channels)
			}
			got := words(t, s)
			if int64(len(got)/fx.Channels) != fx.Frames {
				t.Fatalf("device received %d frames, want %d", len(got)/fx.Channels, fx.Frames)
			}
			if sum := audiotest.Hash(got, fx.Bits, fx.Float); sum != fx.SHA256 {
				t.Fatalf("device received other samples than the file holds (sha256 %s, want %s)", sum, fx.SHA256)
			}
			if !sp.BitPerfect || len(sp.Reasons) != 0 || sp.Source == nil || sp.Source.Codec != fx.Codec {
				t.Fatalf("signal path %+v, want bit-perfect", sp)
			}
			wantQuality := "lossless"
			if fx.Rate > 48000 || fx.Bits > 16 || fx.Float {
				wantQuality = "hires"
			}
			if sp.Quality != wantQuality {
				t.Fatalf("quality %q, want %q", sp.Quality, wantQuality)
			}
			if got := r.kinds(); got != fmt.Sprintf("state:buffering state:playing started:%[1]s:gapless=false position:start finished:%[1]s state:stopped ", fx.File) {
				t.Fatalf("events: %s", got)
			}
		})
	}
}

// TestGaplessAcrossCodecs plays three files of one format in a row, each in
// another codec, and expects one unbroken stream of samples on one device
// stream.
func TestGaplessAcrossCodecs(t *testing.T) {
	for _, set := range [][]string{
		{"a_44_16_2.flac", "b_44_16_2.m4a", "a_44_16_2.wav", "b_44_16_2.flac", "a_44_16_2.aif"},
		{"a_96_24_2.flac", "b_96_24_2.flac", "a_96_24_2.m4a"},
		{"a_48_16_1.m4a", "a_48_16_1_sowt.aifc", "a_48_16_1_list.wav", "a_48_16_1_id3.flac"},
	} {
		t.Run(set[0], func(t *testing.T) {
			var want []int32
			for _, name := range set {
				want = append(want, decodeAll(t, name)...)
			}
			// SetNext, driven by the track-started event as the app does it.
			// The device is held a little way into each track until the next
			// one is named, so that the test does not depend on who is faster.
			r := newRig(t, Options{})
			held := int64(500)
			r.cap.SetBudget(held)
			if err := r.p.Play(audiotest.Path(set[0])); err != nil {
				t.Fatal(err)
			}
			// SetBudget replaces what is left, so the first frames must be gone.
			r.untilCaptured(int(held))
			for i := 1; i < len(set); i++ {
				if err := r.p.SetNext(audiotest.Path(set[i])); err != nil {
					t.Fatal(err)
				}
				// Let the device run to 500 frames into the next track.
				through := audiotest.Find(t, set[i-1]).Frames
				r.cap.SetBudget(through)
				held += through
				ev := r.until("start of "+set[i], func(ev Event) bool {
					return ev.Kind == EventTrackStarted && base(ev.Path) == set[i]
				})
				if !ev.Gapless {
					t.Fatalf("%s did not start gapless", set[i])
				}
				r.untilCaptured(int(held))
			}
			r.cap.SetBudget(-1)
			r.untilState(core.StatusStopped)
			sessions := r.cap.Sessions()
			if len(sessions) != 1 {
				t.Fatalf("the device was opened %d times, want once", len(sessions))
			}
			equal(t, "SetNext", words(t, sessions[0]), want)

			// The same through the Next callback.
			i := 0
			r = newRig(t, Options{Next: func() string {
				i++
				if i < len(set) {
					return audiotest.Path(set[i])
				}
				return ""
			}})
			if err := r.p.Play(audiotest.Path(set[0])); err != nil {
				t.Fatal(err)
			}
			r.untilState(core.StatusStopped)
			sessions = r.cap.Sessions()
			if len(sessions) != 1 {
				t.Fatalf("callback: the device was opened %d times, want once", len(sessions))
			}
			equal(t, "Next callback", words(t, sessions[0]), want)
			started, finished := 0, 0
			for _, ev := range r.events {
				switch ev.Kind {
				case EventTrackStarted:
					if (started > 0) != ev.Gapless {
						t.Fatalf("track %d: gapless=%v", started, ev.Gapless)
					}
					started++
				case EventTrackFinished:
					finished++
				}
			}
			if started != len(set) || finished != len(set) {
				t.Fatalf("%d started, %d finished, want %d each: %s", started, finished, len(set), r.kinds())
			}
		})
	}
}

// TestFormatChangeReopensDevice: a next track in another format cannot be
// gapless; the device is drained, reopened in the new format, and both
// tracks still arrive bit for bit.
func TestFormatChangeReopensDevice(t *testing.T) {
	set := []string{"a_44_16_2.flac", "a_96_24_2.flac", "a_48_16_1.m4a", "a_48_f32_2.wav"}
	r := newRig(t, Options{})
	held := int64(500)
	r.cap.SetBudget(held)
	if err := r.p.Play(audiotest.Path(set[0])); err != nil {
		t.Fatal(err)
	}
	// SetBudget replaces what is left, so the first frames must be gone.
	r.untilCaptured(int(held))
	for i := 1; i < len(set); i++ {
		if err := r.p.SetNext(audiotest.Path(set[i])); err != nil {
			t.Fatal(err)
		}
		through := audiotest.Find(t, set[i-1]).Frames
		r.cap.SetBudget(through)
		held += through
		ev := r.until("start of "+set[i], func(ev Event) bool {
			return ev.Kind == EventTrackStarted && base(ev.Path) == set[i]
		})
		if ev.Gapless {
			t.Fatalf("%s is reported gapless across a format change", set[i])
		}
		r.untilCaptured(int(held))
	}
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	sessions := r.cap.Sessions()
	if len(sessions) != len(set) {
		t.Fatalf("the device was opened %d times, want %d", len(sessions), len(set))
	}
	for i, name := range set {
		fx := audiotest.Find(t, name)
		if f := sessions[i].Config.Format; f.SampleRate != fx.Rate || f.Channels != fx.Channels || f.Float != fx.Float {
			t.Fatalf("%s: device opened as %v", name, f)
		}
		equal(t, name, words(t, sessions[i]), decodeAll(t, name))
	}
}

func TestFormatChangeRestartsTimer(t *testing.T) {
	const first, second = "a_44_16_2.flac", "a_96_24_2.flac"
	next := audiotest.Path(second)
	p, err := NewPlayer(Options{Backend: output.Null{}, Next: func() string {
		path := next
		next = ""
		return path
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if err := p.Play(audiotest.Path(first)); err != nil {
		t.Fatal(err)
	}
	r := rig{t: t, p: p}
	r.untilState(core.StatusStopped)
	if got := r.kinds(); got != "state:buffering state:playing started:"+first+":gapless=false position:start finished:"+first+
		" started:"+second+":gapless=false position:start finished:"+second+" state:stopped " {
		t.Fatalf("events: %s", got)
	}
}

// TestSeekIsSampleExact freezes the device at a known frame, seeks, and
// checks that the device then receives the file from exactly the target on.
func TestSeekIsSampleExact(t *testing.T) {
	for _, name := range []string{"a_96_24_2.flac", "a_96_24_2.m4a", "a_44_16_2.wav", "a_44_16_2.aif", "a_44_16_2_fixed.flac"} {
		t.Run(name, func(t *testing.T) {
			fx := audiotest.Find(t, name)
			all := decodeAll(t, name)
			ch := fx.Channels
			const before = 3000
			for _, target := range []int64{0, 1, 4097, fx.Frames / 2, fx.Frames - 7} {
				r := newRig(t, Options{})
				r.cap.SetBudget(before)
				if err := r.p.Play(audiotest.Path(name)); err != nil {
					t.Fatal(err)
				}
				r.untilCaptured(before)
				at := time.Duration(target) * time.Second / time.Duration(fx.Rate)
				// Rounding a frame number to nanoseconds and back must not
				// land on the frame before.
				for durationToFrames(at, fx.Rate) < target {
					at++
				}
				if err := r.p.Seek(at); err != nil {
					t.Fatal(err)
				}
				if pos := r.p.Position(); durationToFrames(pos.Position, fx.Rate) != target {
					t.Fatalf("position after seek is frame %d, want %d", durationToFrames(pos.Position, fx.Rate), target)
				}
				r.cap.SetBudget(-1)
				r.untilState(core.StatusStopped)
				want := append(append([]int32(nil), all[:before*ch]...), all[target*int64(ch):]...)
				equal(t, fmt.Sprintf("seek to %d", target), words(t, r.cap.Sessions()[0]), want)
			}
		})
	}
}

// TestLoadSeekResume covers starting paused at a position (resume on
// start), and PlayFrom.
func TestLoadSeekResume(t *testing.T) {
	const name = "a_96_24_2.flac"
	fx := audiotest.Find(t, name)
	all := decodeAll(t, name)
	r := newRig(t, Options{})
	if err := r.p.Load(audiotest.Path(name), 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if st := r.p.State(); st != core.StatusPaused {
		t.Fatalf("state after Load is %s", st)
	}
	if len(r.cap.Sessions()) != 0 {
		t.Fatal("Load opened the device")
	}
	if pos := r.p.Position(); pos.Position != 100*time.Millisecond || pos.Playing || pos.Duration != framesToDuration(fx.Frames, fx.Rate) {
		t.Fatalf("position after Load: %+v", pos)
	}
	if err := r.p.Seek(50 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := r.p.Resume(); err != nil {
		t.Fatal(err)
	}
	r.untilState(core.StatusStopped)
	equal(t, "Load+Seek+Resume", words(t, r.cap.Sessions()[0]), all[4800*2:])

	r = newRig(t, Options{})
	if err := r.p.PlayFrom(audiotest.Path(name), 150*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	r.untilState(core.StatusStopped)
	equal(t, "PlayFrom", words(t, r.cap.Sessions()[0]), all[14400*2:])
}

// TestSetNextReplacesBufferedTrack: the next track is already in the ring
// when the queue changes. As long as the device has not reached it, it is
// swapped out and never heard.
func TestSetNextReplacesBufferedTrack(t *testing.T) {
	a, b, c := "a_44_16_2.flac", "b_44_16_2.flac", "a_44_16_2.wav"
	pa, pb, pc := decodeAll(t, a), decodeAll(t, b), decodeAll(t, c)

	t.Run("in time", func(t *testing.T) {
		r := newRig(t, Options{Buffer: time.Second})
		r.cap.SetBudget(2000)
		if err := r.p.Play(audiotest.Path(a)); err != nil {
			t.Fatal(err)
		}
		if err := r.p.SetNext(audiotest.Path(b)); err != nil {
			t.Fatal(err)
		}
		r.untilCaptured(2000)
		if err := r.p.SetNext(audiotest.Path(c)); err != nil {
			t.Fatal(err)
		}
		r.cap.SetBudget(-1)
		r.untilState(core.StatusStopped)
		equal(t, "A then C", words(t, r.cap.Sessions()[0]), append(append([]int32(nil), pa...), pc...))
		for _, ev := range r.events {
			if base(ev.Path) == b {
				t.Fatalf("the replaced track produced an event: %s", r.kinds())
			}
		}
	})

	t.Run("too late", func(t *testing.T) {
		r := newRig(t, Options{Buffer: time.Second})
		into := len(pa)/2 + 500 // 500 frames into B
		r.cap.SetBudget(0)
		if err := r.p.Play(audiotest.Path(a)); err != nil {
			t.Fatal(err)
		}
		if err := r.p.SetNext(audiotest.Path(b)); err != nil {
			t.Fatal(err)
		}
		r.cap.SetBudget(int64(into))
		r.untilCaptured(into)
		if err := r.p.SetNext(audiotest.Path(c)); err != nil {
			t.Fatal(err)
		}
		r.cap.SetBudget(-1)
		r.untilState(core.StatusStopped)
		want := append(append(append([]int32(nil), pa...), pb...), pc...)
		equal(t, "A, B, then C", words(t, r.cap.Sessions()[0]), want)
	})

	t.Run("cleared", func(t *testing.T) {
		r := newRig(t, Options{Buffer: time.Second})
		r.cap.SetBudget(2000)
		if err := r.p.Play(audiotest.Path(a)); err != nil {
			t.Fatal(err)
		}
		if err := r.p.SetNext(audiotest.Path(b)); err != nil {
			t.Fatal(err)
		}
		r.untilCaptured(2000)
		if err := r.p.SetNext(""); err != nil {
			t.Fatal(err)
		}
		r.cap.SetBudget(-1)
		r.untilState(core.StatusStopped)
		equal(t, "A alone", words(t, r.cap.Sessions()[0]), pa)
	})
}

// TestSeekBackAcrossBufferedBoundary seeks inside track A while track B is
// already in the ring: B must still follow A, complete and gapless.
func TestSeekBackAcrossBufferedBoundary(t *testing.T) {
	a, b := "a_44_16_2.flac", "b_44_16_2.m4a"
	pa, pb := decodeAll(t, a), decodeAll(t, b)
	r := newRig(t, Options{Buffer: time.Second})
	r.cap.SetBudget(1000)
	if err := r.p.Play(audiotest.Path(a)); err != nil {
		t.Fatal(err)
	}
	if err := r.p.SetNext(audiotest.Path(b)); err != nil {
		t.Fatal(err)
	}
	r.untilCaptured(1000)
	if err := r.p.Seek(0); err != nil {
		t.Fatal(err)
	}
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	want := append(append(append([]int32(nil), pa[:2000]...), pa...), pb...)
	equal(t, "A[:1000], A, B", words(t, r.cap.Sessions()[0]), want)
}

func TestPauseResumeLosesNothing(t *testing.T) {
	const name = "a_96_24_2.m4a"
	r := newRig(t, Options{})
	r.cap.SetBudget(5000)
	if err := r.p.Play(audiotest.Path(name)); err != nil {
		t.Fatal(err)
	}
	r.untilCaptured(5000)
	if err := r.p.Pause(); err != nil {
		t.Fatal(err)
	}
	r.cap.SetBudget(-1)
	pos := r.p.Position()
	if pos.Playing || durationToFrames(pos.Position, 96000) != 5000 {
		t.Fatalf("paused position %+v, want frame 5000", pos)
	}
	if got := r.cap.Sessions()[0].Frames(); got != 5000 {
		t.Fatalf("a paused device took %d frames, want 5000", got)
	}
	if err := r.p.Pause(); err != nil { // pausing twice is fine
		t.Fatal(err)
	}
	if err := r.p.Resume(); err != nil {
		t.Fatal(err)
	}
	r.untilState(core.StatusStopped)
	equal(t, "pause and resume", words(t, r.cap.Sessions()[0]), decodeAll(t, name))
	if got := r.kinds(); got != "state:buffering state:playing started:a_96_24_2.m4a:gapless=false position:start "+
		"state:paused position:pause state:playing position:resume finished:a_96_24_2.m4a state:stopped " {
		t.Fatalf("events: %s", got)
	}
}

func TestVolumeAndMute(t *testing.T) {
	const name = "a_44_16_2.wav"
	ref := decodeAll(t, name)

	t.Run("half volume is dithered and reported", func(t *testing.T) {
		r := newRig(t, Options{})
		r.cap.SetBudget(0)
		r.p.SetVolume(0.5)
		if err := r.p.Play(audiotest.Path(name)); err != nil {
			t.Fatal(err)
		}
		sp, d := r.p.SignalPath(), r.p.Details()
		r.cap.SetBudget(-1)
		r.untilState(core.StatusStopped)
		if sp.BitPerfect || len(sp.Reasons) != 1 || sp.Reasons[0] != "volume" {
			t.Fatalf("signal path at half volume: %+v", sp)
		}
		if !d.Dither || d.Gain != 0.125 || d.Volume != 0.5 {
			t.Fatalf("details at half volume: %+v", d)
		}
		got := words(t, r.cap.Sessions()[0])
		if len(got) != len(ref) {
			t.Fatalf("%d samples, want %d", len(got), len(ref))
		}
		differ := 0
		for i, v := range got {
			// Gain 1/8, plus triangular dither of at most one LSB, rounded.
			if e := math.Abs(float64(v) - float64(ref[i])*0.125); e > 1.51 {
				t.Fatalf("sample %d: %d is not %d/8 within the dither", i, v, ref[i])
			}
			if float64(v) != math.Floor(float64(ref[i])*0.125+0.5) {
				differ++
			}
		}
		if differ < len(got)/10 {
			t.Fatalf("only %d of %d samples differ from plain rounding: no dither?", differ, len(got))
		}
	})

	t.Run("muted is silence, unmuted is bit-exact again", func(t *testing.T) {
		r := newRig(t, Options{})
		r.cap.SetBudget(4096)
		r.p.SetMuted(true)
		if err := r.p.Play(audiotest.Path(name)); err != nil {
			t.Fatal(err)
		}
		r.untilCaptured(4096)
		if sp := r.p.SignalPath(); sp.BitPerfect {
			t.Fatal("bit-perfect while muted")
		}
		r.p.SetMuted(false)
		r.cap.SetBudget(4096 + 1024) // one block to ramp back up
		r.untilCaptured(4096 + 1024)
		if sp := r.p.SignalPath(); !sp.BitPerfect {
			t.Fatalf("not bit-perfect after unmuting: %+v", sp)
		}
		r.cap.SetBudget(-1)
		r.untilState(core.StatusStopped)
		got := words(t, r.cap.Sessions()[0])
		for i := 0; i < 4096*2; i++ {
			if got[i] != 0 {
				t.Fatalf("sample %d is %d while muted", i, got[i])
			}
		}
		equal(t, "after the ramp", got[(4096+1024)*2:], ref[(4096+1024)*2:])
	})

	t.Run("volume 1 after a change is bit-exact", func(t *testing.T) {
		r := newRig(t, Options{})
		r.p.SetVolume(0.3)
		r.p.SetVolume(1)
		if err := r.p.Play(audiotest.Path(name)); err != nil {
			t.Fatal(err)
		}
		r.untilState(core.StatusStopped)
		equal(t, "volume 1", words(t, r.cap.Sessions()[0]), ref)
	})
}

func TestLossySourceIsNeverBitPerfect(t *testing.T) {
	for _, name := range []string{"a_44_16_2_vbr.mp3", "a_44_16_2.ogg"} {
		r := newRig(t, Options{})
		r.cap.SetBudget(0)
		if err := r.p.Play(audiotest.Path(name)); err != nil {
			t.Fatal(err)
		}
		sp := r.p.SignalPath()
		r.cap.SetBudget(-1)
		r.untilState(core.StatusStopped)
		if sp.BitPerfect || sp.Quality != "lossy" || len(sp.Reasons) != 1 || sp.Reasons[0] != "lossy_source" {
			t.Fatalf("%s: signal path %+v", name, sp)
		}
		s := r.cap.Sessions()[0]
		if s.Encoding != output.F32 || !s.Config.Format.Float {
			t.Fatalf("%s: device opened as %v %v, want float", name, s.Config.Format, s.Encoding)
		}
		// The float samples the decoder produced arrive unchanged.
		equal(t, name, words(t, s), decodeAll(t, name))
	}
}

// TestNarrowDevice: a device that only takes 16 bits gets 24-bit audio
// reduced with dither, and the path is not called bit-perfect.
func TestNarrowDevice(t *testing.T) {
	r := newRig(t, Options{})
	r.cap.SetBudget(0)
	r.cap.Encode = func(output.Format) output.Encoding { return output.S16 }
	if err := r.p.Play(audiotest.Path("a_48_24_2.wav")); err != nil {
		t.Fatal(err)
	}
	sp, d := r.p.SignalPath(), r.p.Details()
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	if sp.BitPerfect || !d.Dither || sp.Output.BitDepth != 16 {
		t.Fatalf("24-bit into a 16-bit device: %+v %+v", sp, d)
	}
	ref := decodeAll(t, "a_48_24_2.wav")
	raw := r.cap.Sessions()[0].Bytes()
	for i := range ref {
		got := float64(int16(binary.LittleEndian.Uint16(raw[2*i:])))
		if e := math.Abs(got - float64(ref[i])/256); e > 1.51 {
			t.Fatalf("sample %d: %v is not %d/256 within the dither", i, got, ref[i])
		}
	}
}

// TestFloatDevice: a device that takes float32 (the PipeWire graph, the
// Windows mixer, Core Audio) still gets 24-bit audio without loss.
func TestFloatDevice(t *testing.T) {
	r := newRig(t, Options{})
	r.cap.SetBudget(0)
	r.cap.Encode = func(output.Format) output.Encoding { return output.F32 }
	if err := r.p.Play(audiotest.Path("a_96_24_2.flac")); err != nil {
		t.Fatal(err)
	}
	sp := r.p.SignalPath()
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	if !sp.BitPerfect {
		t.Fatalf("24-bit through float32 should be exact: %+v", sp)
	}
	ref := decodeAll(t, "a_96_24_2.flac")
	raw := r.cap.Sessions()[0].Bytes()
	for i := range ref {
		f := math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
		if back := int32(f * (1 << 23)); back != ref[i] {
			t.Fatalf("sample %d: %d came back as %d", i, ref[i], back)
		}
	}
	// 32-bit integers do not fit a float32: no bit-perfect claim.
	r = newRig(t, Options{})
	r.cap.SetBudget(0)
	r.cap.Encode = func(output.Format) output.Encoding { return output.F32 }
	if err := r.p.Play(audiotest.Path("a_48_32_2.wav")); err != nil {
		t.Fatal(err)
	}
	sp = r.p.SignalPath()
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	if sp.BitPerfect || len(sp.Reasons) != 1 || sp.Reasons[0] != "unknown" {
		t.Fatalf("32-bit through float32: %+v", sp)
	}
}

func TestDeviceLostAndResume(t *testing.T) {
	const name = "a_96_24_2.flac"
	all := decodeAll(t, name)
	r := newRig(t, Options{})
	r.cap.SetBudget(6000)
	if err := r.p.Play(audiotest.Path(name)); err != nil {
		t.Fatal(err)
	}
	r.untilCaptured(6000)
	gone := errors.New("unplugged")
	r.cap.Fail(gone)
	ev := r.until("device lost", func(ev Event) bool { return ev.Kind == EventDeviceLost })
	if !errors.Is(ev.Err, gone) {
		t.Fatalf("lost event carries %v", ev.Err)
	}
	if st := r.p.State(); st != core.StatusPaused {
		t.Fatalf("state after losing the device: %s", st)
	}
	if pos := r.p.Position(); durationToFrames(pos.Position, 96000) != 6000 {
		t.Fatalf("position after losing the device: %+v", pos)
	}
	if sp := r.p.SignalPath(); sp.BitPerfect {
		t.Fatal("bit-perfect without a device")
	}
	r.cap.SetBudget(-1)
	if err := r.p.Resume(); err != nil {
		t.Fatal(err)
	}
	r.untilState(core.StatusStopped)
	s := r.cap.Sessions()
	if len(s) != 2 {
		t.Fatalf("%d streams, want 2", len(s))
	}
	equal(t, "before and after the loss", append(words(t, s[0]), words(t, s[1])...), all)
}

func TestSetDeviceAndExclusiveKeepThePosition(t *testing.T) {
	const name = "a_44_16_2.flac"
	all := decodeAll(t, name)
	r := newRig(t, Options{})
	r.cap.SetBudget(3000)
	if err := r.p.Play(audiotest.Path(name)); err != nil {
		t.Fatal(err)
	}
	r.untilCaptured(3000)
	if err := r.p.SetDevice("other"); err != nil {
		t.Fatal(err)
	}
	r.cap.SetBudget(2000)
	r.untilCaptured(5000)
	if err := r.p.SetExclusive(true); err != nil {
		t.Fatal(err)
	}
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	s := r.cap.Sessions()
	if len(s) != 3 {
		t.Fatalf("%d streams, want 3", len(s))
	}
	if s[1].Config.DeviceID != "other" || s[2].Config.DeviceID != "other" || s[1].Config.Exclusive || !s[2].Config.Exclusive {
		t.Fatalf("streams opened with %+v and %+v", s[1].Config, s[2].Config)
	}
	var got []int32
	for _, x := range s {
		got = append(got, words(t, x)...)
	}
	equal(t, "across two reopenings", got, all)
	changed := 0
	for _, ev := range r.events {
		if ev.Kind == EventDeviceChanged {
			changed++
		}
		if ev.Kind == EventTrackStarted && changed > 0 {
			t.Fatal("a reopened device announced the track as started again")
		}
	}
	if changed != 2 {
		t.Fatalf("%d device-changed events, want 2", changed)
	}
}

func TestStateMachine(t *testing.T) {
	r := newRig(t, Options{})
	p := r.p
	good := audiotest.Path("a_44_16_2.flac")
	if st := p.State(); st != core.StatusStopped {
		t.Fatalf("new player is %s", st)
	}
	if sp := p.SignalPath(); sp.Quality != "" || sp.Source != nil || sp.BitPerfect || sp.Reasons == nil {
		t.Fatalf("signal path of a stopped player: %+v", sp)
	}
	if err := p.Resume(); !errors.Is(err, ErrNothingLoaded) {
		t.Fatalf("Resume when stopped: %v", err)
	}
	if err := p.Seek(time.Second); !errors.Is(err, ErrNothingLoaded) {
		t.Fatalf("Seek when stopped: %v", err)
	}
	if err := p.Pause(); err != nil {
		t.Fatalf("Pause when stopped: %v", err)
	}
	if err := p.Stop(); err != nil {
		t.Fatalf("Stop when stopped: %v", err)
	}
	if err := p.Play(audiotest.Path("does-not-exist.flac")); err == nil {
		t.Fatal("playing a missing file did not fail")
	}
	if err := p.Play(audiotest.Path("a_48_16_1.opus")); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("playing Opus: %v", err)
	}
	if err := p.Play(audiotest.Path("gen.sh")); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("playing a shell script: %v", err)
	}
	if err := p.SetNext(audiotest.Path("a_44_16_2.aac")); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("SetNext with AAC: %v", err)
	}
	if st := p.State(); st != core.StatusStopped {
		t.Fatalf("state after failed plays: %s", st)
	}
	if len(r.cap.Sessions()) != 0 {
		t.Fatal("a failed Play opened the device")
	}

	// A device that cannot be opened.
	r.cap.OpenErr = errors.New("busy")
	if err := p.Play(good); err == nil || p.State() != core.StatusStopped {
		t.Fatalf("Play on a broken device: %v, state %s", err, p.State())
	}
	r.cap.OpenErr = nil

	r.cap.SetBudget(1024)
	if err := p.Play(good); err != nil {
		t.Fatal(err)
	}
	r.untilCaptured(1024)
	if st := p.State(); st != core.StatusPlaying {
		t.Fatalf("state while playing: %s", st)
	}
	if err := p.Pause(); err != nil || p.State() != core.StatusPaused {
		t.Fatalf("Pause: %v, state %s", err, p.State())
	}
	if err := p.Resume(); err != nil || p.State() != core.StatusPlaying {
		t.Fatalf("Resume: %v, state %s", err, p.State())
	}
	// Play while playing replaces the track on the same device stream.
	if err := p.Play(audiotest.Path("b_44_16_2.flac")); err != nil {
		t.Fatal(err)
	}
	if n := len(r.cap.Sessions()); n != 1 {
		t.Fatalf("replacing a track of the same format opened the device again (%d streams)", n)
	}
	if pos := p.Position(); base(pos.Path) != "b_44_16_2.flac" {
		t.Fatalf("position after replacing the track: %+v", pos)
	}
	if err := p.Stop(); err != nil || p.State() != core.StatusStopped {
		t.Fatalf("Stop: %v, state %s", err, p.State())
	}
	if pos := p.Position(); pos.Path != "" || pos.Position != 0 {
		t.Fatalf("position after Stop: %+v", pos)
	}
	r.cap.SetBudget(-1)

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Play(good); !errors.Is(err, ErrClosed) {
		t.Fatalf("Play after Close: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	for range p.Events() {
	}
}

// TestPositionEventsOnlyOnDiscontinuities plays several seconds' worth of
// device callbacks and expects exactly one position event.
func TestPositionEventsOnlyOnDiscontinuities(t *testing.T) {
	r := newRig(t, Options{})
	r.cap.SetBudget(0)
	if err := r.p.Play(audiotest.Path("a_96_24_2.flac")); err != nil {
		t.Fatal(err)
	}
	r.until("start position", func(ev Event) bool { return ev.Kind == EventPosition })
	r.cap.SetBudget(-1)
	r.untilState(core.StatusStopped)
	n := 0
	for _, ev := range r.events {
		if ev.Kind == EventPosition {
			n++
			if ev.Reason != "start" || ev.Position != 0 || ev.At.IsZero() {
				t.Fatalf("position event %+v", ev)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d position events for one uninterrupted track, want 1: %s", n, r.kinds())
	}
}

// TestCorruptTrackMidQueue: a track that breaks while playing reports an
// error and the queue goes on.
func TestCorruptTrackMidQueue(t *testing.T) {
	dir := t.TempDir()
	bad := dir + "/bad.flac"
	good, err := readFile(audiotest.Path("a_44_16_2.flac"))
	if err != nil {
		t.Fatal(err)
	}
	good[len(good)/2] ^= 0xff
	if err := writeFile(bad, good); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, Options{})
	r.cap.SetBudget(0) // the next track is known before the broken one ends
	if err := r.p.Play(bad); err != nil {
		t.Fatal(err)
	}
	if err := r.p.SetNext(audiotest.Path("b_44_16_2.flac")); err != nil {
		t.Fatal(err)
	}
	r.cap.SetBudget(-1)
	ev := r.until("error", func(ev Event) bool { return ev.Kind == EventError })
	if !errors.Is(ev.Err, ErrCorrupt) || ev.Path != bad {
		t.Fatalf("error event %+v", ev)
	}
	r.untilState(core.StatusStopped)
	got := words(t, r.cap.Sessions()[0])
	tail := decodeAll(t, "b_44_16_2.flac")
	if len(got) < len(tail) {
		t.Fatalf("only %d samples arrived", len(got))
	}
	equal(t, "the track after the broken one", got[len(got)-len(tail):], tail)
}

func TestProbeAllFixtures(t *testing.T) {
	for _, fx := range audiotest.Manifest(t) {
		af, dur, err := Probe(audiotest.Path(fx.File))
		playable := fx.Codec != "opus" && fx.Codec != "aac"
		if playable && err != nil {
			t.Errorf("%s: %v", fx.File, err)
			continue
		}
		if !playable && !IsUnsupported(err) {
			t.Errorf("%s: got %v, want ErrUnsupported", fx.File, err)
		}
		if af.Codec != fx.Codec || af.Lossless != fx.Lossless || af.Channels != fx.Channels {
			t.Errorf("%s: probe says %+v", fx.File, af)
		}
		if fx.File == "a_44_16_2.aac" {
			continue // raw AAC has no index: no length
		}
		if fx.Codec != "opus" && af.SampleRate != fx.Rate {
			t.Errorf("%s: probe says %d Hz", fx.File, af.SampleRate)
		}
		want := time.Duration(fx.Frames) * time.Second / time.Duration(fx.Rate)
		if diff := dur - want; diff < -30*time.Millisecond || diff > 30*time.Millisecond {
			t.Errorf("%s: probe says %v, want %v", fx.File, dur, want)
		}
	}
	if _, _, err := Probe(audiotest.Path("gen.sh")); !errors.Is(err, ErrCorrupt) {
		t.Errorf("probing a shell script: %v", err)
	}
	if _, _, err := Probe(audiotest.Path("missing.flac")); err == nil {
		t.Error("probing a missing file did not fail")
	}
}

func TestDevicesOfCapture(t *testing.T) {
	c := &output.Capture{}
	devs, err := c.Devices(context.Background())
	if err != nil || len(devs) != 1 || !devs[0].IsDefault || devs[0].Bluetooth != nil {
		t.Fatalf("%+v %v", devs, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := c.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, ok := <-ch; ok {
		t.Fatal("Watch channel still open after cancel")
	}
}
