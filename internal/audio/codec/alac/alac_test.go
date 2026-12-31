package alac

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/azvyae/swara/internal/audio/codec"
	"github.com/azvyae/swara/internal/audio/internal/audiotest"
)

func fixtures(t *testing.T) []audiotest.Fixture {
	return audiotest.Select(t, func(f audiotest.Fixture) bool { return f.Codec == "alac" })
}

func open(t *testing.T, name string) *Decoder {
	t.Helper()
	f, err := os.Open(audiotest.Path(name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	d, err := Open(f)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return d
}

func TestBitExact(t *testing.T) {
	for _, fx := range fixtures(t) {
		t.Run(fx.File, func(t *testing.T) {
			d := open(t, fx.File)
			f := d.Format()
			if f.Codec != "alac" || !f.Lossless || f.SampleRate != fx.Rate || f.BitDepth != fx.Bits || f.Channels != fx.Channels {
				t.Fatalf("format %+v does not match the manifest %+v", f, fx)
			}
			if d.Frames() != fx.Frames {
				t.Fatalf("Frames() = %d, want %d", d.Frames(), fx.Frames)
			}
			pcm, err := audiotest.ReadAll(d, 1000)
			if err != nil {
				t.Fatal(err)
			}
			if got := int64(len(pcm) / fx.Channels); got != fx.Frames {
				t.Fatalf("decoded %d frames, want %d", got, fx.Frames)
			}
			if got := audiotest.Hash(pcm, fx.Bits, false); got != fx.SHA256 {
				t.Fatalf("decoded PCM differs from the reference")
			}
		})
	}
}

func TestSeekIsSampleAccurate(t *testing.T) {
	for _, fx := range fixtures(t) {
		t.Run(fx.File, func(t *testing.T) {
			d := open(t, fx.File)
			all, err := audiotest.ReadAll(d, 4096)
			if err != nil {
				t.Fatal(err)
			}
			ch := int64(fx.Channels)
			buf := make([]int32, 5000*fx.Channels)
			for _, target := range []int64{0, 1, 4095, 4096, 4097, fx.Frames / 2, fx.Frames - 1, fx.Frames, 3} {
				if target > fx.Frames {
					continue
				}
				if err := d.SeekFrame(target); err != nil {
					t.Fatalf("SeekFrame(%d): %v", target, err)
				}
				n, err := d.Read(buf)
				if target == fx.Frames {
					if n != 0 || err != io.EOF {
						t.Fatalf("read at the end: %d frames, %v", n, err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				want := all[target*ch:]
				if int64(len(want)) > int64(n)*ch {
					want = want[:int64(n)*ch]
				}
				for i := range want {
					if buf[i] != want[i] {
						t.Fatalf("after SeekFrame(%d): sample %d differs", target, i)
					}
				}
			}
			if d.SeekFrame(fx.Frames+1) == nil {
				t.Fatal("seeking past the end did not fail")
			}
		})
	}
}

func TestProbe(t *testing.T) {
	for _, fx := range fixtures(t) {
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
		if af.Codec != "alac" || af.SampleRate != fx.Rate || af.BitDepth != fx.Bits || af.Channels != fx.Channels ||
			dur.Milliseconds() != fx.Frames*1000/int64(fx.Rate) {
			t.Errorf("%s: probe %+v %v", fx.File, af, dur)
		}
	}
}

func TestAACIsUnsupported(t *testing.T) {
	f, err := os.Open(audiotest.Path("a_44_16_2_aac.m4a"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := Open(f); !errors.Is(err, codec.ErrUnsupported) {
		t.Fatalf("Open: got %v, want ErrUnsupported", err)
	}
	st, _ := f.Stat()
	af, dur, err := Probe(f, st.Size())
	if !errors.Is(err, codec.ErrUnsupported) || af.Codec != "aac" || af.SampleRate != 44100 || af.Channels != 2 || dur <= 0 {
		t.Fatalf("Probe: %+v %v %v", af, dur, err)
	}
}

// TestDamagedFiles: truncated and bit-flipped files may fail, never panic.
func TestDamagedFiles(t *testing.T) {
	for _, name := range []string{"a_44_16_2.m4a", "a_44_24_1.m4a", "a_48_16_1_faststart.m4a"} {
		good, err := os.ReadFile(audiotest.Path(name))
		if err != nil {
			t.Fatal(err)
		}
		try := func(data []byte) {
			d, err := Open(bytes.NewReader(data))
			if err == nil {
				_, err = audiotest.ReadAll(d, 512)
				d.SeekFrame(d.Frames() / 2)
			}
			if err != nil && !errors.Is(err, codec.ErrCorrupt) && !errors.Is(err, codec.ErrUnsupported) {
				t.Errorf("%s: error %v is neither ErrCorrupt nor ErrUnsupported", name, err)
			}
		}
		for _, cut := range []int{0, 7, 8, 30, 100, len(good) / 3, len(good) / 2, len(good) - 1} {
			try(good[:cut])
		}
		for at := 0; at < len(good); at += 211 {
			for _, mask := range []byte{0x01, 0x80, 0xff} {
				bad := bytes.Clone(good)
				bad[at] ^= mask
				try(bad)
			}
		}
	}
}

func BenchmarkDecode2496(b *testing.B) {
	data, err := os.ReadFile(audiotest.Path("a_96_24_2.m4a"))
	if err != nil {
		b.Fatal(err)
	}
	d, err := Open(bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	buf := make([]int32, 4096*2)
	b.ReportAllocs()
	b.SetBytes(d.Frames() * 2 * 3)
	for b.Loop() {
		if err := d.SeekFrame(0); err != nil {
			b.Fatal(err)
		}
		for {
			if _, err := d.Read(buf); err != nil {
				break
			}
		}
	}
}
