// Package ring is the lock-free single-producer single-consumer queue of
// audio samples between the decode goroutine and the device callback.
//
// Samples are 32-bit words: integers sign-extended at the source bit depth,
// or IEEE float32 bit patterns. Positions are absolute sample counts since
// the buffer was created, so the consumer's position doubles as "samples the
// device took".
//
// Exactly one goroutine may call the producer methods and exactly one thread
// may call the consumer methods. The consumer side never blocks, allocates or
// takes a lock. The same memory layout is read by the C realtime code of the
// PipeWire and Core Audio outputs (see output/rt.h).
package ring

import (
	"math"
	"math/bits"
	"runtime"
	"sync/atomic"
	"time"
)

// State is the control block shared by producer and consumer. Its layout is
// mirrored in C (output/rt.h); a test pins the offsets.
type State struct {
	// Written by the producer.
	write atomic.Uint64 // samples written
	skip  atomic.Uint64 // the consumer drops everything below this position
	limit atomic.Uint64 // the consumer never reads at or beyond this position
	final atomic.Uint32 // the last sample was written: running dry is not an underrun
	_     [36]byte

	// Written by the consumer.
	read      atomic.Uint64 // samples consumed
	underruns atomic.Uint64 // callbacks that found too little data
	busy      atomic.Uint32 // odd while the consumer is inside a callback
	_         [44]byte
}

// StateSize is the size of State in bytes, for callers that allocate it
// outside the Go heap.
const StateSize = 128

// noLimit is the value of State.limit when nothing is being truncated.
const noLimit = math.MaxUint64

// Buffer is a ring of samples grouped in frames of a fixed channel count.
type Buffer struct {
	st       *State
	data     []int32
	mask     uint64
	channels uint64
}

// SamplesFor returns the storage size, in samples, that New would allocate
// for the given number of frames.
func SamplesFor(frames, channels int) int {
	n := frames * channels
	if n < 2 {
		n = 2
	}
	return 1 << bits.Len(uint(n-1))
}

// New allocates a buffer that holds at least frames frames on the Go heap.
func New(frames, channels int) *Buffer {
	return Over(new(State), make([]int32, SamplesFor(frames, channels)), channels)
}

// Over builds a buffer on storage owned by the caller (for example C memory
// that a realtime callback reads). len(data) must be a power of two and st
// must be zeroed.
func Over(st *State, data []int32, channels int) *Buffer {
	if channels < 1 {
		channels = 1
	}
	st.limit.Store(noLimit)
	return &Buffer{st: st, data: data, mask: uint64(len(data) - 1), channels: uint64(channels)}
}

// Channels returns the number of samples in one frame.
func (b *Buffer) Channels() int { return int(b.channels) }

// Capacity returns the number of whole frames the buffer can hold.
func (b *Buffer) Capacity() int { return len(b.data) / int(b.channels) }

// readPos is the consumer position as the producer may rely on it.
func (b *Buffer) readPos() uint64 {
	r, s := b.st.read.Load(), b.st.skip.Load()
	if s > r {
		return s
	}
	return r
}

// ---- producer side ----

// Free returns how many frames can be written now.
func (b *Buffer) Free() int {
	used := b.st.write.Load() - b.readPos()
	return int((uint64(len(b.data)) - used) / b.channels)
}

// Buffered returns how many frames are written but not yet consumed.
func (b *Buffer) Buffered() int {
	return int((b.st.write.Load() - b.readPos()) / b.channels)
}

// Write appends whole frames from src and returns how many frames it took.
func (b *Buffer) Write(src []int32) int {
	n := len(src) / int(b.channels)
	if free := b.Free(); n > free {
		n = free
	}
	if n <= 0 {
		return 0
	}
	samples := uint64(n) * b.channels
	w := b.st.write.Load()
	at := w & b.mask
	first := copy(b.data[at:], src[:samples])
	copy(b.data, src[first:samples])
	b.st.write.Store(w + samples)
	return n
}

// WritePos returns the absolute frame position of the next frame to write.
func (b *Buffer) WritePos() int64 { return int64(b.st.write.Load() / b.channels) }

// ReadPos returns the absolute frame position of the next frame the consumer
// will take.
func (b *Buffer) ReadPos() int64 { return int64(b.readPos() / b.channels) }

// Underruns returns how many callbacks ran short of data.
func (b *Buffer) Underruns() uint64 { return b.st.underruns.Load() }

// SetFinal tells the consumer whether the producer has written everything it
// has, so that running dry is the end of the stream and not an underrun.
func (b *Buffer) SetFinal(final bool) {
	var v uint32
	if final {
		v = 1
	}
	b.st.final.Store(v)
}

// Flush drops everything that is buffered. When it returns, the consumer can
// no longer deliver a dropped sample and the space is free again.
func (b *Buffer) Flush() {
	b.st.skip.Store(b.st.write.Load())
	b.waitIdle()
}

// Skip makes the consumer go on at the absolute frame position pos, which
// must have been written already. It never goes back.
func (b *Buffer) Skip(pos int64) {
	p := min(uint64(pos)*b.channels, b.st.write.Load())
	if p > b.st.skip.Load() {
		b.st.skip.Store(p)
		b.waitIdle()
	}
}

// Truncate takes back the frames written at and after the absolute frame
// position pos, so that the producer can write something else there. It
// reports false, and changes nothing, when the consumer has already taken
// frames beyond pos.
func (b *Buffer) Truncate(pos int64) bool {
	p := uint64(pos) * b.channels
	if p >= b.st.write.Load() {
		return true
	}
	b.st.limit.Store(p)
	b.waitIdle()
	// The consumer loads limit before write, so from here on it cannot read
	// at or beyond p until both stores below are done.
	if b.readPos() > p {
		b.st.limit.Store(noLimit)
		return false
	}
	b.st.write.Store(p)
	b.st.limit.Store(noLimit)
	return true
}

// waitIdle returns once no callback that started before the call is still
// running. A callback lasts microseconds; the bound only protects against a
// device thread that died inside one.
func (b *Buffer) waitIdle() {
	if b.st.busy.Load()&1 == 0 {
		return
	}
	start := b.st.busy.Load()
	deadline := time.Now().Add(100 * time.Millisecond)
	for spins := 0; ; spins++ {
		cur := b.st.busy.Load()
		if cur&1 == 0 || cur != start {
			return
		}
		if spins < 200 {
			runtime.Gosched()
			continue
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(50 * time.Microsecond)
	}
}

// ---- consumer side ----

// Begin opens a consumer callback and returns the readable samples as up to
// two slices (the second one is the part after the wrap), holding at most
// maxFrames frames. The caller copies what it needs and must call End.
// It also reports whether the producer has marked the stream as final.
func (b *Buffer) Begin(maxFrames int) (first, second []int32, final bool) {
	b.st.busy.Add(1)
	r := b.st.read.Load()
	if s := b.st.skip.Load(); s > r {
		r = s
		b.st.read.Store(r)
	}
	// limit must be loaded before write: see Truncate.
	end := b.st.limit.Load()
	if w := b.st.write.Load(); w < end {
		end = w
	}
	final = b.st.final.Load() != 0
	if end <= r || maxFrames <= 0 {
		return nil, nil, final
	}
	n := end - r
	if want := uint64(maxFrames) * b.channels; n > want {
		n = want
	}
	n -= n % b.channels
	at := r & b.mask
	if at+n <= uint64(len(b.data)) {
		return b.data[at : at+n], nil, final
	}
	return b.data[at:], b.data[:at+n-uint64(len(b.data))], final
}

// End closes the callback opened by Begin. frames is how many frames the
// caller consumed; short says the device wanted more than was available
// while the stream was not final.
func (b *Buffer) End(frames int, short bool) {
	if frames > 0 {
		b.st.read.Add(uint64(frames) * b.channels)
	}
	if short {
		b.st.underruns.Add(1)
	}
	b.st.busy.Add(1)
}
