package output

import (
	"encoding/binary"
	"testing"

	"github.com/azvyae/swara/internal/audio/ring"
)

func TestEmptyCallbackPreservesGain(t *testing.T) {
	r := ring.New(2, 1)
	render := NewRenderer(r, Format{SampleRate: 48000, BitDepth: 16, Channels: 1}, S16)
	var buf [4]byte
	samples := []int32{10000, 10000}

	render.Render(buf[:], 2, true)
	render.SetGain(0)
	r.Write(samples)
	render.Render(buf[:], 2, true)
	if buf != [4]byte{} {
		t.Fatalf("first PCM block at zero gain contains %v", buf)
	}

	render.SetGain(1)
	render.Render(buf[:], 2, true)
	r.Write(samples)
	render.Render(buf[:], 2, true)
	if first := binary.LittleEndian.Uint16(buf[:]); first < 4999 || first > 5001 {
		t.Fatalf("first sample after unmute = %d, want 5000 within the dither", first)
	}
}
