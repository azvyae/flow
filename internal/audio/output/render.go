package output

import (
	"encoding/binary"
	"math"
	"sync/atomic"

	"github.com/azvyae/flow/internal/audio/ring"
)

// Renderer is the device callback of the backends that are driven from Go
// (WASAPI, capture, null): it takes frames out of the ring, converts them to
// the device encoding and applies the gain. The C callback of the PipeWire
// and Core Audio backends (rt.h) does the same arithmetic.
//
// Render must be called by one thread at a time; SetGain by anyone.
type Renderer struct {
	ring     *ring.Buffer
	src      Format
	enc      Encoding
	exact    bool // unity gain needs no arithmetic beyond a shift or a float conversion
	gain     atomic.Uint64
	current  float64 // gain at the end of the previous block
	primed   bool    // a block has been rendered: gain changes are ramped from now on
	rng      uint32
	dithered atomic.Bool
}

// NewRenderer builds the callback for a ring of src samples that go out in
// encoding enc.
func NewRenderer(r *ring.Buffer, src Format, enc Encoding) *Renderer {
	rd := &Renderer{ring: r, src: src, enc: enc, exact: Lossless(src, enc), current: 1, rng: 0x9e3779b9}
	rd.gain.Store(math.Float64bits(1))
	return rd
}

// FadeIn makes the gain ramp up from silence over the first block.
func (rd *Renderer) FadeIn() { rd.primed, rd.current = true, 0 }

// SetGain sets the linear gain, clamped to 0..1. The change is ramped over
// the next block so that it does not click; a gain set before the first
// block applies from the first sample.
func (rd *Renderer) SetGain(g float64) {
	rd.gain.Store(math.Float64bits(clampGain(g)))
}

func clampGain(g float64) float64 {
	if !(g > 0) { // also catches NaN
		return 0
	}
	if g > 1 {
		return 1
	}
	return g
}

// Stride is the size of one frame in the device buffer.
func (rd *Renderer) Stride() int { return rd.enc.Bytes() * rd.src.Channels }

// Dithered reports whether the last block went through the dithering path,
// that is: was not a bit-exact copy.
func (rd *Renderer) Dithered() bool { return rd.dithered.Load() }

// Render fills dst with frames frames. It returns how many of them came
// from the ring; the rest is silence. When pad is false it stops at what the
// ring has instead of adding silence.
func (rd *Renderer) Render(dst []byte, frames int, pad bool) int {
	ch := rd.src.Channels
	stride := rd.Stride()
	a, b, final := rd.ring.Begin(frames)
	got := (len(a) + len(b)) / ch
	target := math.Float64frombits(rd.gain.Load())
	from := rd.current
	if !rd.primed {
		from = target
	}
	switch {
	case got == 0:
	case from == 1 && target == 1 && rd.exact:
		rd.copyExact(dst, a)
		rd.copyExact(dst[len(a)*rd.enc.Bytes():], b)
		rd.dithered.Store(false)
	case from == 0 && target == 0:
		clear(dst[:got*stride])
		rd.dithered.Store(false)
	default:
		step := (target - from) / float64(got)
		rd.scale(dst, a, from, step, 0)
		rd.scale(dst[len(a)*rd.enc.Bytes():], b, from, step, len(a)/ch)
		rd.dithered.Store(rd.enc != F32)
	}
	if got > 0 {
		rd.primed, rd.current = true, target
	}
	if pad && got < frames {
		clear(dst[got*stride : frames*stride])
	}
	rd.ring.End(got, pad && got < frames && !final)
	return got
}

// copyExact writes words at unity gain into an encoding that holds them
// without loss.
func (rd *Renderer) copyExact(dst []byte, words []int32) {
	if rd.src.Float {
		for i, w := range words {
			binary.LittleEndian.PutUint32(dst[4*i:], uint32(w))
		}
		return
	}
	switch rd.enc {
	case S16:
		shift := uint(16 - rd.src.BitDepth)
		for i, w := range words {
			binary.LittleEndian.PutUint16(dst[2*i:], uint16(w<<shift))
		}
	case S24:
		shift := uint(24 - rd.src.BitDepth)
		for i, w := range words {
			v := w << shift
			d := dst[3*i : 3*i+3]
			d[0], d[1], d[2] = byte(v), byte(v>>8), byte(v>>16)
		}
	case S32:
		shift := uint(32 - rd.src.BitDepth)
		for i, w := range words {
			binary.LittleEndian.PutUint32(dst[4*i:], uint32(w<<shift))
		}
	case F32:
		scale := float32(1) / float32(int64(1)<<(rd.src.BitDepth-1))
		for i, w := range words {
			binary.LittleEndian.PutUint32(dst[4*i:], math.Float32bits(float32(w)*scale))
		}
	}
}

// scale writes words with a gain that moves by step per frame, starting at
// from + step*(frame+1). Integer output is dithered with triangular noise
// of one device LSB before rounding.
func (rd *Renderer) scale(dst []byte, words []int32, from, step float64, frame int) {
	ch := rd.src.Channels
	rng := rd.rng
	// toDevice turns one source unit into device units.
	var toDevice float64
	if rd.src.Float {
		toDevice = float64(int64(1) << (rd.enc.Bits() - 1))
	} else {
		toDevice = math.Ldexp(1, rd.enc.Bits()-rd.src.BitDepth)
	}
	if rd.enc == F32 {
		toDevice = 1
		if !rd.src.Float {
			toDevice = math.Ldexp(1, 1-rd.src.BitDepth)
		}
	}
	hi := float64(int64(1)<<(rd.enc.Bits()-1) - 1)
	lo := -hi - 1
	for i, w := range words {
		g := float64(from + step*float64(frame+i/ch+1))
		var x float64
		if rd.src.Float {
			x = float64(math.Float32frombits(uint32(w)))
		} else {
			x = float64(w)
		}
		y := float64(x * g * toDevice)
		if rd.enc == F32 {
			binary.LittleEndian.PutUint32(dst[4*i:], math.Float32bits(float32(y)))
			continue
		}
		rng ^= rng << 13
		rng ^= rng >> 17
		rng ^= rng << 5
		u1 := float64(rng>>8) * (1.0 / (1 << 24))
		rng ^= rng << 13
		rng ^= rng >> 17
		rng ^= rng << 5
		u2 := float64(rng>>8) * (1.0 / (1 << 24))
		y = math.Floor(float64(y+float64(u1-u2)) + 0.5)
		if y > hi {
			y = hi
		} else if y < lo {
			y = lo
		}
		v := int32(y)
		switch rd.enc {
		case S16:
			binary.LittleEndian.PutUint16(dst[2*i:], uint16(v))
		case S24:
			d := dst[3*i : 3*i+3]
			d[0], d[1], d[2] = byte(v), byte(v>>8), byte(v>>16)
		default:
			binary.LittleEndian.PutUint32(dst[4*i:], uint32(v))
		}
	}
	rd.rng = rng
}
