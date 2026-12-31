package vorbis

import (
	"bytes"
	"errors"
	"math"
	"os"
	"testing"

	"github.com/azvyae/swara/internal/audio/codec"
	"github.com/azvyae/swara/internal/audio/codec/wave"
	"github.com/azvyae/swara/internal/audio/internal/audiotest"
)

func reference(t *testing.T, name string) []float64 {
	t.Helper()
	f, err := os.Open(audiotest.Path(name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := wave.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := audiotest.ReadAll(d, 4096)
	if err != nil {
		t.Fatal(err)
	}
	return audiotest.IntsToFloats(pcm, d.Format().BitDepth)
}

var sources = map[string]string{
	"a_44_16_2.ogg": "a_44_16_2.wav",
	"a_48_16_1.ogg": "a_48_16_1_list.wav",
}

func TestDecode(t *testing.T) {
	for _, fx := range audiotest.Select(t, func(f audiotest.Fixture) bool { return f.Codec == "vorbis" }) {
		t.Run(fx.File, func(t *testing.T) {
			f, err := os.Open(audiotest.Path(fx.File))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			d, err := Open(f)
			if err != nil {
				t.Fatal(err)
			}
			af := d.Format()
			if af.Codec != "vorbis" || af.Lossless || af.BitDepth != 0 || !d.Float() || af.SampleRate != fx.Rate || af.Channels != fx.Channels {
				t.Fatalf("format %+v", af)
			}
			if d.Frames() != fx.Frames {
				t.Fatalf("Frames() = %d, want %d", d.Frames(), fx.Frames)
			}
			words, err := audiotest.ReadAll(d, 1000)
			if err != nil {
				t.Fatal(err)
			}
			if got := int64(len(words) / fx.Channels); got != fx.Frames {
				t.Fatalf("decoded %d frames, want %d", got, fx.Frames)
			}
			got := audiotest.Floats(words)
			if c := audiotest.Correlation(got, reference(t, sources[fx.File])); c < 0.98 {
				t.Fatalf("correlation with the source is %.4f", c)
			}
			for _, target := range []int64{0, 1, 1000, fx.Frames / 2, fx.Frames - 300} {
				if err := d.SeekFrame(target); err != nil {
					t.Fatalf("SeekFrame(%d): %v", target, err)
				}
				buf := make([]int32, 256*fx.Channels)
				n, err := d.Read(buf)
				if err != nil || n == 0 {
					t.Fatalf("read after SeekFrame(%d): %d, %v", target, n, err)
				}
				want := got[target*int64(fx.Channels):]
				for i, w := range audiotest.Floats(buf[:n*fx.Channels]) {
					if math.Abs(w-want[i]) > 1e-4 {
						t.Fatalf("after SeekFrame(%d): sample %d = %v, want %v", target, i, w, want[i])
					}
				}
			}
		})
	}
}

func TestProbe(t *testing.T) {
	for _, fx := range audiotest.Select(t, func(f audiotest.Fixture) bool { return f.Codec == "vorbis" }) {
		f, err := os.Open(audiotest.Path(fx.File))
		if err != nil {
			t.Fatal(err)
		}
		st, _ := f.Stat()
		af, dur, err := Probe(f, st.Size())
		f.Close()
		if err != nil {
			t.Fatalf("%s: %v", fx.File, err)
		}
		if af.Codec != "vorbis" || af.SampleRate != fx.Rate || af.Channels != fx.Channels ||
			dur.Milliseconds() != fx.Frames*1000/int64(fx.Rate) || af.BitrateKbps <= 0 {
			t.Errorf("%s: probe %+v %v", fx.File, af, dur)
		}
	}
}

func TestOpusIsUnsupported(t *testing.T) {
	f, err := os.Open(audiotest.Path("a_48_16_1.opus"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := Open(f); !errors.Is(err, codec.ErrUnsupported) {
		t.Fatalf("Open: got %v, want ErrUnsupported", err)
	}
	st, _ := f.Stat()
	af, dur, err := Probe(f, st.Size())
	if !errors.Is(err, codec.ErrUnsupported) || af.Codec != "opus" || af.Channels != 1 || af.SampleRate != 48000 || dur.Milliseconds() != 250 {
		t.Fatalf("Probe: %+v %v %v", af, dur, err)
	}
}

func TestDamagedFiles(t *testing.T) {
	good, err := os.ReadFile(audiotest.Path("a_48_16_1.ogg"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bytes.NewReader([]byte("OggS but nothing else"))); !errors.Is(err, codec.ErrCorrupt) {
		t.Fatalf("got %v, want ErrCorrupt", err)
	}
	for at := 0; at < len(good); at += 41 {
		bad := bytes.Clone(good)
		bad[at] ^= 0xff
		Probe(bytes.NewReader(bad), int64(len(bad)))
		func() {
			// The decoder library is wrapped against panics one level up, in
			// package audio; here it is enough that nothing hangs.
			defer func() { recover() }()
			if d, err := Open(bytes.NewReader(bad[:len(bad)-at/3])); err == nil {
				audiotest.ReadAll(d, 512)
			}
		}()
	}
}
