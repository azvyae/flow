package ring

import (
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"
)

func TestStateLayout(t *testing.T) {
	var s State
	if got := unsafe.Sizeof(s); got != StateSize {
		t.Fatalf("State is %d bytes, the C mirror expects %d", got, StateSize)
	}
	offsets := map[string][2]uintptr{
		"write":     {unsafe.Offsetof(s.write), 0},
		"skip":      {unsafe.Offsetof(s.skip), 8},
		"limit":     {unsafe.Offsetof(s.limit), 16},
		"final":     {unsafe.Offsetof(s.final), 24},
		"read":      {unsafe.Offsetof(s.read), 64},
		"underruns": {unsafe.Offsetof(s.underruns), 72},
		"busy":      {unsafe.Offsetof(s.busy), 80},
	}
	for name, o := range offsets {
		if o[0] != o[1] {
			t.Errorf("offset of %s = %d, want %d", name, o[0], o[1])
		}
	}
}

func TestCapacityIsPowerOfTwo(t *testing.T) {
	for _, tc := range []struct{ frames, ch, want int }{
		{1, 1, 2}, {1000, 2, 2048}, {1024, 2, 2048}, {1025, 2, 4096}, {100, 6, 1024},
	} {
		if got := SamplesFor(tc.frames, tc.ch); got != tc.want {
			t.Errorf("SamplesFor(%d,%d) = %d, want %d", tc.frames, tc.ch, got, tc.want)
		}
	}
}

// consume takes up to max frames, as a device callback would.
func consume(b *Buffer, dst []int32, max int) int {
	a, c, _ := b.Begin(max)
	n := copy(dst, a)
	n += copy(dst[n:], c)
	frames := n / b.Channels()
	b.End(frames, false)
	return frames
}

func TestWriteReadWrap(t *testing.T) {
	b := New(8, 3) // 32 samples of storage: frames straddle the wrap
	src := make([]int32, 9*3)
	dst := make([]int32, 9*3)
	next, want := int32(0), int32(0)
	for round := 0; round < 200; round++ {
		for i := range src {
			src[i] = next + int32(i)
		}
		n := b.Write(src)
		next += int32(n * 3)
		got := consume(b, dst, 7)
		for i := 0; i < got*3; i++ {
			if dst[i] != want {
				t.Fatalf("round %d: sample %d = %d, want %d", round, i, dst[i], want)
			}
			want++
		}
	}
	if b.ReadPos()*3 != int64(want) {
		t.Fatalf("ReadPos = %d frames, want %d samples", b.ReadPos(), want)
	}
}

func TestFreeAndBuffered(t *testing.T) {
	b := New(16, 2)
	if b.Free() != 16 || b.Buffered() != 0 || b.Capacity() != 16 {
		t.Fatalf("fresh buffer: free %d buffered %d capacity %d", b.Free(), b.Buffered(), b.Capacity())
	}
	if n := b.Write(make([]int32, 40*2)); n != 16 {
		t.Fatalf("Write took %d frames, want 16", n)
	}
	if b.Free() != 0 || b.Buffered() != 16 {
		t.Fatalf("full buffer: free %d buffered %d", b.Free(), b.Buffered())
	}
	if n := b.Write([]int32{1, 2}); n != 0 {
		t.Fatalf("Write into a full buffer took %d frames", n)
	}
}

func TestFlushDropsEverything(t *testing.T) {
	b := New(16, 2)
	b.Write([]int32{1, 1, 2, 2, 3, 3})
	b.Flush()
	if b.Buffered() != 0 || b.Free() != 16 {
		t.Fatalf("after Flush: buffered %d free %d", b.Buffered(), b.Free())
	}
	if b.ReadPos() != 3 || b.WritePos() != 3 {
		t.Fatalf("after Flush: read %d write %d, want 3 and 3", b.ReadPos(), b.WritePos())
	}
	b.Write([]int32{9, 9})
	dst := make([]int32, 8)
	if n := consume(b, dst, 4); n != 1 || dst[0] != 9 {
		t.Fatalf("after Flush the consumer got %d frames, first %d", n, dst[0])
	}
}

func TestTruncate(t *testing.T) {
	b := New(16, 1)
	b.Write([]int32{1, 2, 3, 4, 5, 6})
	dst := make([]int32, 16)
	consume(b, dst, 2)
	if !b.Truncate(4) {
		t.Fatal("Truncate(4) refused although the consumer is at 2")
	}
	if b.WritePos() != 4 {
		t.Fatalf("WritePos = %d after Truncate(4)", b.WritePos())
	}
	b.Write([]int32{50, 60})
	n := consume(b, dst, 16)
	if n != 4 || dst[0] != 3 || dst[1] != 4 || dst[2] != 50 || dst[3] != 60 {
		t.Fatalf("after Truncate got %v", dst[:n])
	}
	b.Write([]int32{7, 8, 9})
	consume(b, dst, 2)
	if b.Truncate(7) {
		t.Fatal("Truncate(7) accepted although the consumer is at 8")
	}
	if n := consume(b, dst, 16); n != 1 || dst[0] != 9 {
		t.Fatalf("a refused Truncate changed the stream: %v", dst[:n])
	}
}

func TestUnderrunAndFinal(t *testing.T) {
	b := New(8, 1)
	_, _, final := b.Begin(4)
	b.End(0, !final)
	if b.Underruns() != 1 {
		t.Fatalf("underruns = %d, want 1", b.Underruns())
	}
	b.SetFinal(true)
	_, _, final = b.Begin(4)
	b.End(0, !final)
	if b.Underruns() != 1 {
		t.Fatalf("running dry after SetFinal counted as an underrun")
	}
}

// TestConcurrent runs one producer against one consumer and checks that the
// consumer sees every sample once and in order. Run it with -race.
func TestConcurrent(t *testing.T) {
	const total = 400_000
	b := New(256, 2)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		src := make([]int32, 2*97)
		next := int32(0)
		for next < total {
			n := len(src)
			if rest := int(total - next); n > rest {
				n = rest
			}
			for i := 0; i < n; i++ {
				src[i] = next + int32(i)
			}
			next += int32(b.Write(src[:n]) * 2)
		}
		b.SetFinal(true)
	}()
	dst := make([]int32, 2*61)
	want := int32(0)
	for want < total {
		n := consume(b, dst, 61)
		for i := 0; i < n*2; i++ {
			if dst[i] != want {
				t.Fatalf("sample %d arrived as %d", want, dst[i])
			}
			want++
		}
	}
	wg.Wait()
}

// TestFlushNeverDeliversLater checks, with a consumer running, that a
// callback which starts after Flush returned never sees a dropped sample.
// Every round writes its own negative marker so sightings can be attributed.
func TestFlushNeverDeliversLater(t *testing.T) {
	b := New(512, 1)
	var flushed atomic.Int64 // highest round whose Flush has returned
	stop := make(chan struct{})
	var violations atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		dst := make([]int32, 64)
		for {
			select {
			case <-stop:
				return
			default:
			}
			before := flushed.Load()
			n := consume(b, dst, 64)
			for _, v := range dst[:n] {
				if v < 0 && int64(-v) <= before {
					violations.Add(1)
				}
			}
		}
	}()
	good := make([]int32, 32)
	marker := make([]int32, 32)
	for round := int64(1); round <= 20_000; round++ {
		for b.Write(good) == 0 {
		}
		for i := range marker {
			marker[i] = int32(-round)
		}
		b.Write(marker)
		b.Flush()
		flushed.Store(round)
	}
	close(stop)
	wg.Wait()
	if v := violations.Load(); v > 0 {
		t.Fatalf("%d dropped samples were delivered after Flush returned", v)
	}
}

// TestTruncateNeverLeaks checks that samples taken back by a successful
// Truncate are never delivered, and that a refused Truncate loses nothing.
func TestTruncateNeverLeaks(t *testing.T) {
	const rounds = 20_000
	b := New(1024, 1)
	stop := make(chan struct{})
	seen := make([]bool, rounds+1) // written by the consumer, read after it stopped
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		dst := make([]int32, 16)
		for {
			select {
			case <-stop:
				// Take what is left so refused rounds are fully accounted for.
				for consumeMark(b, dst, seen) > 0 {
				}
				return
			default:
			}
			consumeMark(b, dst, seen)
		}
	}()
	filler := make([]int32, 256)
	marker := make([]int32, 4)
	taken := make([]bool, rounds+1)
	written := make([]bool, rounds+1)
	for round := 1; round <= rounds; round++ {
		for b.Write(filler) == 0 {
		}
		for i := range marker {
			marker[i] = int32(-round)
		}
		mark := b.WritePos()
		if b.Write(marker) != len(marker) {
			b.Truncate(mark)
			continue
		}
		written[round] = true
		taken[round] = b.Truncate(mark)
	}
	close(stop)
	wg.Wait()
	for round := 1; round <= rounds; round++ {
		switch {
		case taken[round] && seen[round]:
			t.Fatalf("round %d: delivered after a successful Truncate", round)
		case written[round] && !taken[round] && !seen[round]:
			t.Fatalf("round %d: Truncate refused but the samples were lost", round)
		}
	}
}

func consumeMark(b *Buffer, dst []int32, seen []bool) int {
	n := consume(b, dst, len(dst))
	for _, v := range dst[:n] {
		if v < 0 {
			seen[-v] = true
		}
	}
	return n
}
