//go:build linux && cgo

package output

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/audio/eq"
	"github.com/azvyae/flow/internal/audio/internal/audiotest"
	"github.com/azvyae/flow/internal/core"
)

const sinkA, sinkB = "flow-test-a", "flow-test-b"

// chord writes a WAV file with one tone for each band.
func chord(t *testing.T, seconds int, amp float64, freqs ...float64) string {
	t.Helper()
	const rate = 48000
	n := seconds * rate
	b := make([]byte, 44+8*n)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 3)
	binary.LittleEndian.PutUint16(b[22:], 2)
	binary.LittleEndian.PutUint32(b[24:], rate)
	binary.LittleEndian.PutUint32(b[28:], 8*rate)
	binary.LittleEndian.PutUint16(b[32:], 8)
	binary.LittleEndian.PutUint16(b[34:], 32)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(8*n))
	for i := range n {
		v := 0.0
		for _, f := range freqs {
			v += amp * math.Sin(2*math.Pi*f*float64(i)/rate)
		}
		w := math.Float32bits(float32(v))
		binary.LittleEndian.PutUint32(b[44+8*i:], w)
		binary.LittleEndian.PutUint32(b[48+8*i:], w)
	}
	path := filepath.Join(t.TempDir(), "chord.wav")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestPipeWireEqualizerSink stands pw-play in for Soloist, in a private
// PipeWire.
func TestPipeWireEqualizerSink(t *testing.T) {
	pw := audiotest.StartPipeWire(t)
	pw.AddSink(sinkA)
	removeB := pw.AddSink(sinkB)
	pw.SetDefault(sinkA)
	s, err := NewEqualizerSink()
	must(t, err)
	defer s.Close()
	music := chord(t, 60, 0.03, core.EqualizerBands[:]...)

	// Attached before it has a stream, as when Soloist has just started.
	player := pw.Run("pw-play", music)
	pid := player.Process.Pid
	must(t, s.Attach(pid))
	pw.Await("the stream", func() bool { return pw.NodeID(pid) != 0 })
	node := pw.NodeID(pid)
	pw.AwaitLink(node, s.name)
	pw.AwaitLink(s.name+".output", sinkA)

	t.Run("hidden", func(t *testing.T) {
		b, err := newSystem()
		must(t, err)
		defer b.Close()
		list, err := b.Devices(context.Background())
		must(t, err)
		if len(list) != 2 {
			t.Fatalf("devices: %+v", list)
		}
		if def := pw.Output("pw-metadata", "0", "default.audio.sink"); !strings.Contains(def, sinkA) {
			t.Fatalf("the default became %s", def)
		}
	})

	t.Run("response", func(t *testing.T) {
		measure := func() (db [6]float64) {
			time.Sleep(400 * time.Millisecond)
			stop := pw.Record(sinkA)
			time.Sleep(1200 * time.Millisecond)
			rec := stop()
			rec = rec[len(rec)-48000:]
			for i, f := range core.EqualizerBands {
				db[i] = 20 * math.Log10(audiotest.Tone(rec, f, 48000)/0.03)
			}
			return db
		}
		worst := 0.0
		for _, p := range []eq.Preset{{Name: "Flat"}, {Name: "Rock", Gains: [6]float64{5, 3, -1, -0.5, 2.5, 4.5}},
			{Name: "zigzag", Gains: [6]float64{10, -10, 10, -10, 10, -10}}} {
			must(t, s.Set(core.Equalizer{On: true, Gains: p.Gains}))
			got := measure()
			for i, g := range p.Gains {
				off := got[i] - g - eq.Preamp(p.Gains)
				worst = max(worst, math.Abs(off))
				if math.Abs(off) > 0.15 {
					t.Errorf("%s: %.2f dB at %.0f Hz, want %.2f", p.Name, got[i], core.EqualizerBands[i], g+eq.Preamp(p.Gains))
				}
			}
		}
		// The filter follows the rate of the graph.
		for _, rate := range []string{"44100", "96000", "0"} {
			pw.Output("pw-metadata", "-n", "settings", "0", "clock.force-rate", rate)
			gains := [6]float64{5, 3, -1, -0.5, 2.5, 4.5}
			must(t, s.Set(core.Equalizer{On: true, Gains: gains}))
			got := measure()
			for i, g := range gains {
				off := got[i] - g - eq.Preamp(gains)
				worst = max(worst, math.Abs(off))
				if math.Abs(off) > 0.2 {
					t.Errorf("graph at %s Hz: %.2f dB off at %.0f Hz", rate, off, core.EqualizerBands[i])
				}
			}
		}
		t.Logf("worst difference %.3f dB", worst)
		must(t, s.Set(core.Equalizer{}))
	})

	t.Run("target", func(t *testing.T) {
		must(t, s.Target(sinkB))
		pw.AwaitLink(s.name+".output", sinkB)
		removeB()
		pw.AwaitLink(s.name+".output", sinkA)
		removeB = pw.AddSink(sinkB)
		pw.AwaitLink(s.name+".output", sinkB)
		must(t, s.Target(""))
		pw.AwaitLink(s.name+".output", sinkA)
		pw.SetDefault(sinkB)
		pw.AwaitLink(s.name+".output", sinkB)
		pw.SetDefault(sinkA)
		pw.AwaitLink(s.name+".output", sinkA)
	})

	t.Run("session manager restarts", func(t *testing.T) {
		must(t, s.Target(sinkB))
		pw.RestartManager()
		pw.AwaitLink(node, s.name)
		pw.AwaitLink(s.name+".output", sinkB)
		must(t, s.Target(""))
		pw.AwaitLink(s.name+".output", sinkA)
	})

	t.Run("detach", func(t *testing.T) {
		must(t, s.Detach())
		pw.AwaitLink(node, sinkA)
		if out := pw.Output("pw-metadata", strconv.Itoa(node)); strings.Contains(out, "target.object") {
			t.Fatalf("a target is left: %s", out)
		}
		// A stream that somebody had moved goes back there.
		pw.Output("pw-metadata", strconv.Itoa(node), "target.object", sinkB, "Spa:String")
		pw.AwaitLink(node, sinkB)
		must(t, s.Attach(pid))
		pw.AwaitLink(node, s.name)
		must(t, s.Detach())
		pw.AwaitLink(node, sinkB)
		pw.Output("pw-metadata", "-d", strconv.Itoa(node), "target.object")
		pw.AwaitLink(node, sinkA)
	})

	t.Run("close", func(t *testing.T) {
		must(t, s.Attach(pid))
		pw.AwaitLink(node, s.name)
		must(t, s.Close())
		pw.AwaitLink(node, sinkA)
		if player.ProcessState != nil {
			t.Fatal("the player ended")
		}
		if err := s.Set(core.Equalizer{}); err == nil {
			t.Fatal("Set works after Close")
		}
	})
}

// TestPipeWireEqualizerSound listens to a pure tone while it is moved into
// the filter and out of it and while the bands move.
func TestPipeWireEqualizerSound(t *testing.T) {
	pw := audiotest.StartPipeWire(t)
	pw.AddSink(sinkA)
	pw.SetDefault(sinkA)
	const freq = 200.0
	player := pw.Run("pw-play", chord(t, 30, 0.25, freq))
	pid := player.Process.Pid
	pw.Await("the stream", func() bool { return pw.NodeID(pid) != 0 })
	pw.AwaitLink(pw.NodeID(pid), sinkA)
	s, err := NewEqualizerSink()
	must(t, err)
	defer s.Close()

	// steps is the largest break in the tone, and silence the longest one.
	listen := func(what string, limit float64, during func()) {
		t.Helper()
		stop := pw.Record(sinkA)
		time.Sleep(300 * time.Millisecond)
		during()
		time.Sleep(400 * time.Millisecond)
		x := stop()
		x = x[4800:]
		c, worst, quiet, longest, at := 2*math.Cos(2*math.Pi*freq/48000), 0.0, 0, 0, 0
		for i := 2; i < len(x); i++ {
			if d := math.Abs(x[i] - c*x[i-1] + x[i-2]); d > worst {
				worst, at = d, i
			}
			if quiet++; math.Abs(x[i]) > 1e-4 {
				quiet = 0
			}
			longest = max(longest, quiet)
		}
		t.Logf("%s: largest break %.5f at %d of %d, longest silence %.1f ms", what, worst, at, len(x), float64(longest)/48)
		if limit > 0 && worst > limit {
			t.Errorf("%s: a click of %.4f", what, worst)
		}
	}
	listen("attach", 0, func() { must(t, s.Attach(pid)) })
	pw.AwaitLink(pw.NodeID(pid), s.name)
	listen("steady", 0.001, func() {})
	listen("one band by 12 dB", 0.002, func() { must(t, s.Set(core.Equalizer{On: true, Gains: [6]float64{0, 12, 0, 0, 0, 0}})) })
	listen("dragging", 0.002, func() {
		for i := range 60 {
			must(t, s.Set(core.Equalizer{On: true, Gains: [6]float64{0, 12 * math.Cos(float64(i)/10), 0, 0, 0, 0}}))
			time.Sleep(16 * time.Millisecond)
		}
	})
	listen("detach", 0, func() { must(t, s.Detach()) })
}

// TestPipeWireEqualizerLosesDaemon ends PipeWire under the sink.
func TestPipeWireEqualizerLosesDaemon(t *testing.T) {
	pw := audiotest.StartPipeWire(t)
	pw.AddSink(sinkA)
	s, err := NewEqualizerSink()
	must(t, err)
	must(t, s.Attach(os.Getpid()))
	pw.Crash()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done was not closed")
	}
	if err := s.Set(core.Equalizer{On: true}); !errors.Is(err, ErrNoAudioSystem) {
		t.Fatalf("Set: %v", err)
	}
	must(t, s.Close())
	must(t, s.Close())
	if _, err := NewEqualizerSink(); !errors.Is(err, ErrNoAudioSystem) {
		t.Fatalf("a new one without a daemon: %v", err)
	}
}

// TestPipeWireEqualizerCrash kills a process that holds the filter: the
// player must be heard again without anybody's help.
func TestPipeWireEqualizerCrash(t *testing.T) {
	if pid, _ := strconv.Atoi(os.Getenv("FLOW_TEST_HOLD")); pid != 0 {
		s, err := NewEqualizerSink()
		must(t, err)
		must(t, s.Attach(pid))
		fmt.Println("holding", s.name)
		select {}
	}
	pw := audiotest.StartPipeWire(t)
	pw.AddSink(sinkA)
	pw.SetDefault(sinkA)
	player := pw.Run("pw-play", chord(t, 30, 0.25, 440))
	pid := player.Process.Pid
	pw.Await("the stream", func() bool { return pw.NodeID(pid) != 0 })
	node := pw.NodeID(pid)

	holder := exec.Command(os.Args[0], "-test.run", "^TestPipeWireEqualizerCrash$")
	holder.Env = append(os.Environ(), "FLOW_TEST_HOLD="+strconv.Itoa(pid))
	holder.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := holder.StdoutPipe()
	must(t, err)
	must(t, holder.Start())
	defer audiotest.Kill(holder)
	name := ""
	for lines := bufio.NewScanner(out); name == "" && lines.Scan(); {
		if f := strings.Fields(lines.Text()); len(f) == 2 && f[0] == "holding" {
			name = f[1]
		}
	}
	pw.AwaitLink(node, name)
	stop := pw.Record(sinkA)
	time.Sleep(300 * time.Millisecond)
	audiotest.Kill(holder)
	pw.AwaitLink(node, sinkA)
	time.Sleep(500 * time.Millisecond)
	x := stop()
	quiet, longest := 0, 0
	for _, v := range x[4800:] {
		if quiet++; math.Abs(v) > 1e-4 {
			quiet = 0
		}
		longest = max(longest, quiet)
	}
	t.Logf("%.1f ms of silence", float64(longest)/48)
	if longest > 48000/2 {
		t.Fatal("the sound stayed away")
	}
	if a := audiotest.Tone(x[len(x)-9600:], 440, 48000); math.Abs(a-0.25) > 0.01 {
		t.Fatalf("the tone is back at %.3f, want 0.25", a)
	}
	if slices.Contains(pw.Links(node), name) {
		t.Fatal("still linked to the dead filter")
	}
}
