package flac

import (
	"bytes"
	"crypto/md5"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/azvyae/swara/internal/audio/codec"
	"github.com/azvyae/swara/internal/audio/internal/audiotest"
)

func fixtures(t *testing.T) []audiotest.Fixture {
	return audiotest.Select(t, func(f audiotest.Fixture) bool { return f.Codec == "flac" })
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

// TestBitExact decodes every FLAC fixture and compares the result with two
// independent references: the hash of the PCM the file was encoded from
// (manifest) and the MD5 the encoder stored in the stream.
func TestBitExact(t *testing.T) {
	for _, fx := range fixtures(t) {
		t.Run(fx.File, func(t *testing.T) {
			d := open(t, fx.File)
			f := d.Format()
			if f.Codec != "flac" || !f.Lossless || f.SampleRate != fx.Rate || f.BitDepth != fx.Bits || f.Channels != fx.Channels {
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
				t.Fatalf("decoded PCM differs from the reference (sha256 %s, want %s)", got, fx.SHA256)
			}
			if sum := md5.Sum(audiotest.Pack(pcm, fx.Bits, false)); d.Info().MD5 != [16]byte{} && sum != d.Info().MD5 {
				t.Fatalf("decoded PCM does not match the MD5 in the stream")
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
			ch := fx.Channels
			targets := []int64{0, 1, fx.Frames / 3, fx.Frames/2 + 7, fx.Frames - 1, fx.Frames, 4095, 4096, 4097, 17}
			buf := make([]int32, 300*ch)
			for _, target := range targets {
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
					t.Fatalf("read after SeekFrame(%d): %v", target, err)
				}
				want := all[target*int64(ch):]
				if len(want) > n*ch {
					want = want[:n*ch]
				}
				for i := range want {
					if buf[i] != want[i] {
						t.Fatalf("after SeekFrame(%d): sample %d = %d, want %d", target, i, buf[i], want[i])
					}
				}
			}
			if err := d.SeekFrame(fx.Frames + 1); err == nil {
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
		wantMs := fx.Frames * 1000 / int64(fx.Rate)
		if af.SampleRate != fx.Rate || af.BitDepth != fx.Bits || af.Channels != fx.Channels || dur.Milliseconds() != wantMs || af.BitrateKbps == 0 {
			t.Errorf("%s: probe %+v %v, want %d ms", fx.File, af, dur, wantMs)
		}
	}
}

// TestDamagedFiles feeds the decoder truncated and bit-flipped copies of a
// fixture. It may fail with an error; it must never panic or loop.
func TestDamagedFiles(t *testing.T) {
	for _, name := range []string{"a_44_16_2.flac", "a_48_24_2_max.flac", "a_48_32_2.flac"} {
		good, err := os.ReadFile(audiotest.Path(name))
		if err != nil {
			t.Fatal(err)
		}
		try := func(label string, data []byte, wantErr bool) {
			d, err := Open(bytes.NewReader(data))
			if err == nil {
				_, err = audiotest.ReadAll(d, 512)
				if err == nil {
					err = d.SeekFrame(d.Frames() / 2)
				}
			}
			if wantErr && err == nil {
				t.Errorf("%s %s: no error", name, label)
			}
			if err != nil && !errors.Is(err, codec.ErrCorrupt) && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("%s %s: error %v is not ErrCorrupt", name, label, err)
			}
		}
		for _, cut := range []int{0, 3, 4, 20, 41, 42, 100, len(good) / 2, len(good) - 1} {
			try("truncated", good[:cut], true)
		}
		ref, err := Open(bytes.NewReader(good))
		if err != nil {
			t.Fatal(err)
		}
		for at := 0; at < len(good); at += 97 {
			bad := bytes.Clone(good)
			bad[at] ^= 0x55
			// A flip in the metadata (mostly padding) may go unnoticed; a flip
			// in a frame must not.
			try("flipped", bad, int64(at) >= ref.first)
		}
	}
}

func TestNotFLAC(t *testing.T) {
	if _, err := Open(bytes.NewReader([]byte("RIFF....WAVEfmt "))); !errors.Is(err, codec.ErrCorrupt) {
		t.Fatalf("got %v, want ErrCorrupt", err)
	}
}

func BenchmarkDecode2496(b *testing.B) {
	data, err := os.ReadFile(audiotest.Path("a_96_24_2.flac"))
	if err != nil {
		b.Fatal(err)
	}
	buf := make([]int32, 4096*2)
	d, err := Open(bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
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
