package audio

import (
	"io"
	"math"
	"time"

	"github.com/azvyae/flow/internal/audio/eq"
	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/audio/ring"
	"github.com/azvyae/flow/internal/core"
)

// The equalizer and the crossfade work on floats. While one of them is on,
// the stream is opened as float32 and everything goes through a processor;
// while both are off the player does not touch the samples at all.

const (
	// revertDelay is how long the stream stays in floats after the equalizer
	// and the crossfade were switched off, so that somebody comparing on and
	// off does not reopen the device each time. Flat floats sound the same.
	revertDelay = 2 * time.Second
	// shortestFade is the shortest overlap worth making; what is left of a
	// track below it is simply played out.
	shortestFade = 20 * time.Millisecond
	// processFrames is the most that is processed in one step.
	processFrames = 4096
)

// SetEqualizer changes the equalizer, also while music plays: the change
// glides in and is heard about a tenth of a second later.
func (p *Player) SetEqualizer(e core.Equalizer) error {
	return p.do(func() error {
		old := p.equalizer
		p.equalizer = e
		if err := p.reprocess(); err != nil {
			p.equalizer = old
			return err
		}
		return nil
	})
}

// SetCrossfade makes tracks overlap for the given time, up to
// core.MaxCrossfade seconds; 0 switches it off. Only tracks with the same
// sample rate and channel count overlap, never for more than half of either,
// and never one set with SetNextSeamless. The new track counts as started,
// and the old one as finished, when the overlap begins to be heard.
//
// A change applies to the next overlap that is not in the buffer yet.
func (p *Player) SetCrossfade(d time.Duration) error {
	return p.do(func() error {
		old := p.crossfade
		p.crossfade = clampCrossfade(d)
		if err := p.reprocess(); err != nil {
			p.crossfade = old
			return err
		}
		return nil
	})
}

func clampCrossfade(d time.Duration) time.Duration {
	return min(max(d, 0), core.MaxCrossfade*time.Second)
}

// ---- the player goroutine ----

// processing reports whether samples should go through the processor.
func (p *Player) processing() bool { return p.equalizer.On || p.crossfade > 0 }

// gains are the equalizer gains in effect.
func (p *Player) gains() [6]float64 {
	if !p.equalizer.On {
		return [6]float64{}
	}
	return eq.Clamp(p.equalizer.Gains)
}

// fits reports whether a track can follow in the open stream.
func (p *Player) fits(s *source) bool {
	if p.dsp != nil {
		return p.format.SampleRate == s.format.SampleRate && p.format.Channels == s.format.Channels
	}
	return p.format.Compatible(s.format)
}

// carriedBits is the bit depth of a track's integer samples, 0 for floats.
func (s *source) carriedBits() int {
	if s.format.Float {
		return 0
	}
	return s.format.BitDepth
}

// exact reports whether samples of format f survive the open stream bit for
// bit, apart from what the equalizer and an overlap do on purpose.
func (p *Player) exact(f output.Format, enc output.Encoding) bool {
	if p.dsp == nil {
		return output.Lossless(f, enc)
	}
	return enc == output.F32 && (f.Float || (f.BitDepth <= 24 && f.BitDepth <= p.dsp.bits))
}

// overlapping reports whether two tracks are being heard at once.
func (p *Player) overlapping() bool {
	return p.stream != nil && len(p.segs) > 0 && p.segs[0].fade > 0 && p.played() < p.segs[0].ringStart+p.segs[0].fade
}

// reprocess applies changed equalizer and crossfade settings.
func (p *Player) reprocess() error {
	p.revert.Stop()
	if p.stream == nil {
		return nil // used when the device is next opened
	}
	if p.dsp == nil {
		if p.processing() {
			return p.handover()
		}
		return nil
	}
	if g := p.gains(); g != p.dsp.gains {
		active := p.dsp.gains != [6]float64{}
		p.dsp.move(g, p.margin())
		if active != (g != [6]float64{}) {
			p.emit(Event{Kind: EventDeviceChanged, Path: p.playingPath()})
		}
	}
	if !p.processing() {
		p.revert.Reset(revertDelay)
	}
	return nil
}

// margin is how far ahead of the device samples can be replaced: what it
// may take in the next callback and a little time to do the work.
func (p *Player) margin() int64 {
	if p.state == core.StatusPaused {
		return 0
	}
	q := p.format.SampleRate / 50
	if s, ok := p.stream.(output.Quantumer); ok && s.Quantum() > 0 {
		q = s.Quantum()
	}
	return int64(q + q/4 + p.format.SampleRate/200)
}

// unprocess goes back to the untouched path some time after everything was
// switched off.
func (p *Player) unprocess() {
	if p.stream == nil || p.dsp == nil || p.processing() {
		return
	}
	if p.overlapping() {
		p.revert.Reset(revertDelay)
		return
	}
	if err := p.handover(); err != nil {
		p.log.Debug("staying in floats", "err", err)
	}
}

// handover moves playback to a new stream of the kind the settings ask for.
// The new stream starts with the very samples the old one would play next
// and rises while the old one falls, so that nothing is missing in between.
func (p *Player) handover() error {
	if p.state == core.StatusPaused {
		return p.reopen("processing")
	}
	if p.ended && p.rb.Buffered() == 0 || len(p.segs) == 0 {
		return nil // the last samples are playing out; the next track reopens
	}
	p.fill()
	p.stream.Wake()
	old, oldRing, oldFormat, oldDSP := p.stream, p.rb, p.format, p.dsp
	if old.Info().Exclusive {
		// Nobody else can open the device meanwhile, not even Flow.
		old.SetGain(0)
		p.awaitCallbacks(oldRing, oldRing.ReadPos())
		p.fadeIn = true
		return p.reopen("processing")
	}
	p.stream, p.rb, p.dsp, p.fadeIn = nil, nil, nil, true
	underruns := p.underruns
	if err := p.openStream(p.playing()); err != nil {
		p.stream, p.rb, p.format, p.dsp, p.underruns = old, oldRing, oldFormat, oldDSP, underruns
		return err
	}
	defer old.Close()
	at := oldRing.ReadPos()
	p.boundaries(at)
	seg := p.segs[0]
	heard := seg.src
	frame := seg.trackStart + at - seg.ringStart
	if err := p.rewind(frame); err != nil {
		old.Stop()
		p.closeStream()
		return p.lose(err)
	}
	if !p.fits(heard) {
		// The device moved on to a track in another format just now.
		old.Stop()
		p.closeStream()
		if err := p.startStream(frame, false); err != nil {
			p.closeStream()
			return p.lose(err)
		}
		p.segs[0].started = true
		p.emit(Event{Kind: EventDeviceChanged, Path: heard.path})
		p.emitPosition("resume")
		return nil
	}
	p.segs = append(p.segs[:0], segment{src: p.cur, ringStart: p.rb.WritePos(), trackStart: frame, ringEnd: -1, started: true})
	p.fill()
	// The old stream went on while the new one was being filled.
	now := oldRing.ReadPos()
	p.rb.Skip(p.segs[0].ringStart + now - at)
	old.SetGain(0)
	if err := p.stream.Start(); err != nil {
		old.Stop()
		p.closeStream()
		return p.lose(err)
	}
	p.stream.Wake()
	p.awaitCallbacks(oldRing, now)
	old.Stop()
	p.emit(Event{Kind: EventDeviceChanged, Path: heard.path})
	p.emitPosition("resume")
	return nil
}

// awaitCallbacks waits until the device has come for samples twice since the
// ring position from: once to fade out and once more after that.
func (p *Player) awaitCallbacks(rb *ring.Buffer, from int64) {
	calls := 0
	for end := time.Now().Add(250 * time.Millisecond); calls < 2 && rb.Buffered() > 0 && time.Now().Before(end); {
		if at := rb.ReadPos(); at != from {
			from = at
			calls++
			continue
		}
		time.Sleep(time.Millisecond)
	}
}

// mix is an overlap: out is ending while Player.cur begins.
type mix struct {
	out         *source
	total, done int64 // frames
	over        bool  // out has no more samples
}

// plan returns how many frames of p.cur to decode next, at most want. When
// the time for it has come it starts the overlap with the next track.
func (p *Player) plan(want int) int {
	if p.crossfade <= 0 || len(p.upcoming) == 0 {
		return want
	}
	next := p.upcoming[0]
	if next.seamless || !p.fits(next) || p.cur.frames <= 0 || next.frames <= 0 {
		return want
	}
	rate := p.format.SampleRate
	length := min(durationToFrames(p.crossfade, rate), p.cur.frames/2, next.frames/2)
	seg := &p.segs[len(p.segs)-1]
	pos := seg.trackStart + p.rb.WritePos() - seg.ringStart
	if before := p.cur.frames - length - pos; before > 0 {
		return int(min(int64(want), before))
	}
	length = p.cur.frames - pos
	if length < durationToFrames(shortestFade, rate) {
		return want
	}
	seg.ringEnd = p.rb.WritePos()
	p.mix = &mix{out: p.cur, total: length}
	p.cur, p.upcoming, p.asked = next, p.upcoming[1:], false
	p.segs = append(p.segs, segment{src: next, ringStart: p.rb.WritePos(), ringEnd: -1, gapless: true, fade: length})
	return want
}

// continueDecoding positions the last track in the ring, whose end was taken
// out of it, to go on where the ring ends. It reports whether that worked.
func (p *Player) continueDecoding() bool {
	p.mix = nil
	p.dsp.limiter = eq.NewLimiter(p.format.SampleRate, p.format.Channels)
	seg := &p.segs[len(p.segs)-1]
	if err := seg.src.dec.SeekFrame(seg.trackStart + p.rb.WritePos() - seg.ringStart); err != nil {
		p.emit(Event{Kind: EventError, Path: seg.src.path, Err: err})
		return false
	}
	seg.ringEnd = -1
	return true
}

func (p *Player) endMix() {
	if p.mix != nil {
		out := p.mix.out
		p.mix = nil
		p.release(out)
	}
}

// fillProcessed is fill for a processed stream.
func (p *Player) fillProcessed() {
	d := p.dsp
	ch := p.format.Channels
	idle := 0
	for !p.ended {
		p.preload()
		free := p.rb.Free()
		if free < 256 && free < p.rb.Capacity() {
			return
		}
		want := min(free, processFrames)
		if p.mix == nil {
			want = p.plan(want)
		}
		if p.mix != nil {
			want = int(min(int64(want), p.mix.total-p.mix.done))
		}
		n, err := p.cur.dec.Read(p.scratch[:want*ch])
		if n > 0 {
			toFloat(d.block[:n*ch], p.scratch, p.cur.format)
			if p.mix != nil {
				p.blend(n)
			} else if !d.limiter.Idle() {
				d.limiter.Process(d.block[:n*ch])
			}
			d.put(n)
			if p.mix != nil && p.mix.done == p.mix.total {
				p.endMix()
			}
			idle = 0
		}
		if err == nil && (n > 0 || idle < 3) {
			if n == 0 {
				idle++
			}
			continue
		}
		if err != nil && err != io.EOF {
			p.emit(Event{Kind: EventError, Path: p.cur.path, Err: err})
		}
		idle = 0
		p.endMix()
		p.advance()
	}
}

// blend adds the end of the old track to the n frames of the new one in
// p.dsp.block, with equal power.
func (p *Player) blend(n int) {
	d, m, ch := p.dsp, p.mix, p.format.Channels
	tail := d.tail[:n*ch]
	got := 0
	for tries := 0; got < n && !m.over; {
		k, err := m.out.dec.Read(p.scratch[:(n-got)*ch])
		toFloat(tail[got*ch:(got+k)*ch], p.scratch, m.out.format)
		got += k
		if k == 0 {
			tries++
		}
		// An end that comes early, or damage, leaves silence.
		m.over = err != nil || tries > 3
	}
	clear(tail[got*ch:])
	step := math.Pi / 2 / float64(m.total)
	sin, cos := math.Sincos((float64(m.done) + 0.5) * step)
	turnSin, turnCos := math.Sincos(step)
	for i := range n {
		in, out := float32(sin), float32(cos)
		for c := i * ch; c < (i+1)*ch; c++ {
			d.block[c] = d.block[c]*in + tail[c]*out
		}
		sin, cos = sin*turnCos+cos*turnSin, cos*turnCos-sin*turnSin
	}
	m.done += int64(n)
	d.limiter.Process(d.block[:n*ch])
}

// toFloat converts the first len(dst) decoded words.
func toFloat(dst []float32, words []int32, f output.Format) {
	words = words[:len(dst)]
	if f.Float {
		for i, w := range words {
			dst[i] = math.Float32frombits(uint32(w))
		}
		return
	}
	scale := float32(math.Ldexp(1, 1-f.BitDepth))
	for i, w := range words {
		dst[i] = float32(w) * scale
	}
}

// processor turns decoded floats into what goes into the ring. It keeps the
// samples from before the equalizer for as long as the ring holds the ones
// from after it: when a band is moved, what the device has not taken yet is
// made again with the new gains. That way the ring can stay as long as
// without an equalizer.
//
// Positions are ring positions, in frames.
type processor struct {
	rb       *ring.Buffer
	channels int
	bits     int        // of the integer samples the stream was opened for, 0 for floats
	gains    [6]float64 // last asked for
	filter   *eq.Filter
	limiter  eq.Limiter // for overlaps, which can add up to more than full scale

	raw    []float32 // the input at position i is at frame i % rawLen
	rawLen int64
	block  []float32 // the input of the next put
	tail   []float32 // the old track of an overlap
	work   []float32
	words  []int32

	// The filter state at every multiple of grid, and at the last reset.
	grid   int64
	saves  []eq.State
	origin int64
	first  eq.State
}

func newProcessor(rb *ring.Buffer, rate, channels, bits int, gains [6]float64) *processor {
	size := processFrames * channels
	d := &processor{
		rb: rb, channels: channels, bits: bits, gains: gains,
		filter:  eq.NewFilter(rate, channels, gains),
		limiter: eq.NewLimiter(rate, channels),
		block:   make([]float32, size),
		tail:    make([]float32, size),
		work:    make([]float32, size),
		words:   make([]int32, size),
		grid:    int64(min(max(rate/100, 64), processFrames)),
	}
	d.rawLen = int64(rb.Capacity()) + d.grid + 1
	d.raw = make([]float32, d.rawLen*int64(channels))
	d.saves = make([]eq.State, d.rawLen/d.grid+2)
	for i := range d.saves {
		d.filter.Save(&d.saves[i])
	}
	d.reset()
	return d
}

// reset starts a new sound at the current ring position.
func (d *processor) reset() {
	d.filter.Reset()
	d.limiter = eq.NewLimiter(d.filter.Rate(), d.channels)
	d.origin = d.rb.WritePos()
	d.filter.Save(&d.first)
}

// span is the raw samples from a position on, at most n frames and not
// beyond the end of the storage.
func (d *processor) span(pos, n int64) []float32 {
	at := pos % d.rawLen
	n = min(n, d.rawLen-at)
	return d.raw[at*int64(d.channels) : (at+n)*int64(d.channels)]
}

// put processes the first n frames of block into the ring, which must have
// room for them.
func (d *processor) put(n int) {
	from := d.rb.WritePos()
	for in := d.block[:n*d.channels]; len(in) > 0; {
		k := copy(d.span(from+int64(n)-int64(len(in)/d.channels), int64(n)), in)
		in = in[k:]
	}
	d.render(from, from+int64(n), true)
}

// render runs the raw samples between two positions through the filter, and
// into the ring when write is set.
func (d *processor) render(from, to int64, write bool) {
	for from < to {
		if write && from%d.grid == 0 {
			d.filter.Save(&d.saves[from/d.grid%int64(len(d.saves))])
		}
		n := min(to-from, d.grid-from%d.grid)
		n = int64(copy(d.work, d.span(from, n)) / d.channels)
		work := d.work[:n*int64(d.channels)]
		d.filter.Process(work)
		if write {
			words := d.words[:len(work)]
			for i, v := range work {
				words[i] = int32(math.Float32bits(v))
			}
			d.rb.Write(words)
		}
		from += n
	}
}

// restore puts the filter in the state it had at a position in the ring.
func (d *processor) restore(pos int64) {
	at := pos - pos%d.grid
	if at < d.origin {
		at = d.origin
		d.filter.Load(&d.first)
	} else {
		d.filter.Load(&d.saves[at/d.grid%int64(len(d.saves))])
	}
	d.render(at, pos, false)
}

// move changes the gains from margin frames ahead of the device on.
func (d *processor) move(gains [6]float64, margin int64) {
	d.gains = gains
	end := d.rb.WritePos()
	pos := d.rb.ReadPos() + margin
	if pos >= end || !d.rb.Truncate(pos) {
		d.filter.Set(gains)
		return
	}
	d.restore(pos)
	d.filter.Set(gains)
	d.render(pos, end, true)
}
