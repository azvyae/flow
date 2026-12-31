package mp3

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

// reference decodes the WAV a lossy fixture was made from.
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
	"a_44_16_2_cbr.mp3": "a_44_16_2.wav",
	"a_44_16_2_vbr.mp3": "a_44_16_2.wav",
	"a_48_16_1.mp3":     "a_48_16_1_list.wav",
}

func TestDecode(t *testing.T) {
	for _, fx := range audiotest.Select(t, func(f audiotest.Fixture) bool { return f.Codec == "mp3" }) {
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
			if af.Codec != "mp3" || af.Lossless || af.BitDepth != 0 || !d.Float() || af.SampleRate != fx.Rate || af.Channels != fx.Channels {
				t.Fatalf("format %+v", af)
			}
			// The fixtures carry a LAME tag, so the length is exact: the
			// encoder delay and padding are gone.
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
			for i, v := range got {
				if math.IsNaN(v) || v < -1.5 || v > 1.5 {
					t.Fatalf("sample %d = %v", i, v)
				}
			}
			if c := audiotest.Correlation(got, reference(t, sources[fx.File])); c < 0.98 {
				t.Fatalf("correlation with the source is %.4f: wrong audio, or shifted in time", c)
			}
			// Seeking lands on the exact sample.
			for _, target := range []int64{0, 1, 1151, 1152, 2000, fx.Frames / 2, fx.Frames - 300} {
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
	for _, fx := range audiotest.Select(t, func(f audiotest.Fixture) bool { return f.Codec == "mp3" }) {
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
		want := fx.Frames * 1000 / int64(fx.Rate)
		if af.Codec != "mp3" || af.SampleRate != fx.Rate || af.Channels != fx.Channels || dur.Milliseconds() != want || af.BitrateKbps <= 0 {
			t.Errorf("%s: probe %+v %v, want %d ms", fx.File, af, dur, want)
		}
	}
}

// TestProbeWithoutXing checks the estimate for a plain CBR stream, with an
// ID3v2 tag in front and an ID3v1 tag behind.
func TestProbeWithoutXing(t *testing.T) {
	// 128 kbit/s, 44.1 kHz, stereo, no padding: 417 bytes per frame.
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x00})
	var file bytes.Buffer
	file.Write([]byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0x02, 0x00}) // 256 bytes of tag
	file.Write(make([]byte, 256))
	const frames = 500
	for range frames {
		file.Write(frame)
	}
	file.Write(append([]byte("TAG"), make([]byte, 125)...))
	af, dur, err := Probe(bytes.NewReader(file.Bytes()), int64(file.Len()))
	if err != nil {
		t.Fatal(err)
	}
	want := float64(frames*417*8) / 128000
	if af.SampleRate != 44100 || af.Channels != 2 || af.BitrateKbps != 128 || math.Abs(dur.Seconds()-want) > 0.001 {
		t.Fatalf("probe %+v %v, want %.3f s", af, dur, want)
	}
}

func TestRefused(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":   nil,
		"text":    bytes.Repeat([]byte("not an mp3 file. "), 400),
		"zeros":   make([]byte, 5000),
		"id3 end": {'I', 'D', '3', 4, 0, 0, 0, 0, 0, 10},
	} {
		if _, _, err := Probe(bytes.NewReader(data), int64(len(data))); !errors.Is(err, codec.ErrCorrupt) {
			t.Errorf("Probe %s: got %v, want ErrCorrupt", name, err)
		}
		if _, err := Open(bytes.NewReader(data)); !errors.Is(err, codec.ErrCorrupt) {
			t.Errorf("Open %s: got %v, want ErrCorrupt", name, err)
		}
	}
}

func TestDamagedFiles(t *testing.T) {
	good, err := os.ReadFile(audiotest.Path("a_44_16_2_vbr.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	for at := 0; at < len(good); at += 61 {
		bad := bytes.Clone(good)
		bad[at] ^= 0xff
		Probe(bytes.NewReader(bad), int64(len(bad)))
		if d, err := Open(bytes.NewReader(bad[:len(bad)-at/2])); err == nil {
			audiotest.ReadAll(d, 512)
		}
	}
}
