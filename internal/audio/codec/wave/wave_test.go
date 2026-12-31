package wave

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"testing"

	"github.com/azvyae/swara/internal/audio/codec"
	"github.com/azvyae/swara/internal/audio/internal/audiotest"
)

func fixtures(t *testing.T) []audiotest.Fixture {
	return audiotest.Select(t, func(f audiotest.Fixture) bool { return f.Codec == "wav" || f.Codec == "aiff" })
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
			wantBits := fx.Bits
			if fx.Float {
				wantBits = 32
			}
			if f.Codec != fx.Codec || !f.Lossless || f.SampleRate != fx.Rate || f.BitDepth != wantBits ||
				f.Channels != fx.Channels || d.Float() != fx.Float || d.Frames() != fx.Frames {
				t.Fatalf("format %+v float=%v frames=%d does not match the manifest %+v", f, d.Float(), d.Frames(), fx)
			}
			pcm, err := audiotest.ReadAll(d, 777)
			if err != nil {
				t.Fatal(err)
			}
			if got := audiotest.Hash(pcm, fx.Bits, fx.Float); got != fx.SHA256 {
				t.Fatalf("decoded PCM differs from the reference (%d frames)", len(pcm)/fx.Channels)
			}
			for _, target := range []int64{0, 1, fx.Frames / 2, fx.Frames - 1, fx.Frames} {
				if err := d.SeekFrame(target); err != nil {
					t.Fatal(err)
				}
				rest, err := audiotest.ReadAll(d, 500)
				if err != nil {
					t.Fatal(err)
				}
				want := pcm[target*int64(fx.Channels):]
				if len(rest) != len(want) {
					t.Fatalf("after SeekFrame(%d): %d samples, want %d", target, len(rest), len(want))
				}
				for i := range want {
					if rest[i] != want[i] {
						t.Fatalf("after SeekFrame(%d): sample %d differs", target, i)
					}
				}
			}
			if d.SeekFrame(fx.Frames+1) == nil || d.SeekFrame(-1) == nil {
				t.Fatal("seeking outside the file did not fail")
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
		if af.SampleRate != fx.Rate || af.Channels != fx.Channels || dur.Milliseconds() != fx.Frames*1000/int64(fx.Rate) {
			t.Errorf("%s: probe %+v %v", fx.File, af, dur)
		}
	}
}

// wavFile builds a WAV in memory.
func wavFile(tag uint16, channels, rate, bits, container int, extValid int, data []byte) []byte {
	var b bytes.Buffer
	le := binary.LittleEndian
	fmtLen := 16
	if extValid > 0 {
		fmtLen = 40
	}
	b.WriteString("RIFF")
	binary.Write(&b, le, uint32(4+8+fmtLen+8+len(data)))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, le, uint32(fmtLen))
	if extValid > 0 {
		binary.Write(&b, le, uint16(0xfffe))
	} else {
		binary.Write(&b, le, tag)
	}
	binary.Write(&b, le, uint16(channels))
	binary.Write(&b, le, uint32(rate))
	binary.Write(&b, le, uint32(rate*channels*container))
	binary.Write(&b, le, uint16(channels*container))
	binary.Write(&b, le, uint16(bits))
	if extValid > 0 {
		binary.Write(&b, le, uint16(22))
		binary.Write(&b, le, uint16(extValid))
		binary.Write(&b, le, uint32(3))
		binary.Write(&b, le, tag)
		b.Write([]byte{0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71})
	}
	b.WriteString("data")
	binary.Write(&b, le, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

func TestWAVVariants(t *testing.T) {
	// 24 valid bits in a 32-bit container, left-justified.
	data := []byte{0x00, 0x56, 0x34, 0x12, 0x00, 0x00, 0x00, 0x80}
	d, err := Open(bytes.NewReader(wavFile(1, 1, 48000, 32, 4, 24, data)))
	if err != nil {
		t.Fatal(err)
	}
	if f := d.Format(); f.BitDepth != 24 || d.Frames() != 2 {
		t.Fatalf("24-in-32: %+v frames %d", f, d.Frames())
	}
	got := make([]int32, 4)
	if n, _ := d.Read(got); n != 2 || got[0] != 0x123456 || got[1] != -0x800000 {
		t.Fatalf("24-in-32 samples: %d %#x %#x", n, got[0], got[1])
	}
	// 20 bits in three bytes.
	d, err = Open(bytes.NewReader(wavFile(1, 1, 44100, 20, 3, 0, []byte{0x50, 0x34, 0x12, 0xf0, 0xff, 0xff})))
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Read(got); n != 2 || got[0] != 0x12345 || got[1] != -1 || d.Format().BitDepth != 20 {
		t.Fatalf("20-bit samples: %d %#x %#x", n, got[0], got[1])
	}
	// A data length that lies (streamed file): play what is there.
	lying := wavFile(1, 2, 44100, 16, 2, 0, make([]byte, 400))
	binary.LittleEndian.PutUint32(lying[40:], 0xffffffff)
	d, err = Open(bytes.NewReader(lying))
	if err != nil || d.Frames() != 100 {
		t.Fatalf("streamed WAV: frames %d, err %v", d.Frames(), err)
	}
	// Cut in the middle of the samples: the frames that exist are played.
	d, err = Open(bytes.NewReader(wavFile(1, 2, 44100, 16, 2, 0, make([]byte, 400))[:44+202]))
	if err != nil || d.Frames() != 50 {
		t.Fatalf("truncated WAV: frames %d, err %v", d.Frames(), err)
	}
	if pcm, err := audiotest.ReadAll(d, 64); err != nil || len(pcm) != 100 {
		t.Fatalf("truncated WAV: %d samples, %v", len(pcm), err)
	}
}

func TestRefused(t *testing.T) {
	cases := map[string]struct {
		data []byte
		want error
	}{
		"empty":         {nil, codec.ErrCorrupt},
		"not audio":     {[]byte("this is not an audio file at all"), codec.ErrCorrupt},
		"header only":   {wavFile(1, 2, 44100, 16, 2, 0, nil)[:20], codec.ErrCorrupt},
		"no data chunk": {wavFile(1, 2, 44100, 16, 2, 0, nil)[:36], codec.ErrCorrupt},
		"zero channels": {wavFile(1, 0, 44100, 16, 2, 0, make([]byte, 8)), codec.ErrCorrupt},
		"zero rate":     {wavFile(1, 2, 0, 16, 2, 0, make([]byte, 8)), codec.ErrCorrupt},
		"a-law":         {wavFile(6, 1, 8000, 8, 1, 0, make([]byte, 8)), codec.ErrUnsupported},
		"float64":       {wavFile(3, 1, 48000, 64, 8, 0, make([]byte, 16)), codec.ErrUnsupported},
		"aiff no COMM":  {[]byte("FORM\x00\x00\x00\x04AIFF"), codec.ErrCorrupt},
		"aifc ulaw": {append([]byte("FORM\x00\x00\x00\x2eAIFCCOMM\x00\x00\x00\x18\x00\x01\x00\x00\x00\x08\x00\x08\x40\x0b\xfa\x00\x00\x00\x00\x00\x00\x00ulaw\x00\x00"),
			[]byte("SSND\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00")...), codec.ErrUnsupported},
	}
	for name, tc := range cases {
		if _, err := Open(bytes.NewReader(tc.data)); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
}

func TestExtended(t *testing.T) {
	for rate, b := range map[int][]byte{
		44100:  {0x40, 0x0e, 0xac, 0x44, 0, 0, 0, 0, 0, 0},
		48000:  {0x40, 0x0e, 0xbb, 0x80, 0, 0, 0, 0, 0, 0},
		96000:  {0x40, 0x0f, 0xbb, 0x80, 0, 0, 0, 0, 0, 0},
		192000: {0x40, 0x10, 0xbb, 0x80, 0, 0, 0, 0, 0, 0},
		8000:   {0x40, 0x0b, 0xfa, 0x00, 0, 0, 0, 0, 0, 0},
	} {
		if got := extended(b); got != rate {
			t.Errorf("extended(% x) = %d, want %d", b, got, rate)
		}
	}
}
