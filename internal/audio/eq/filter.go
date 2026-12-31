package eq

import "math"

const (
	// glide is how long a change of gains takes, in seconds. It is short
	// enough to follow a finger and long enough not to be heard as a step.
	glide = 0.03
	// settle is how long a band that went back to 0 dB keeps running until
	// its memory of the old curve has died away and it can be left out.
	settle = 0.25
	block  = 256
)

// Filter is the equalizer for one interleaved float32 stream. Changed gains
// glide to their new values, and at flat gains samples pass untouched, bit
// for bit.
//
// The preamp keeps every steady tone below full scale. A transient can still
// add up to more; a Limiter that is idle otherwise catches those peaks.
//
// Process does not allocate. A Filter belongs to one goroutine.
type Filter struct {
	rate, channels int
	step           int // frames between two coefficient updates while gliding
	coefs          [6]coefs
	s              state
	hist           []history // per channel
}

// state is what Save keeps, besides the history.
type state struct {
	gain, target [7]float64 // dB: the bands, then the preamp
	level        float64    // linear preamp at the current gain
	left         int        // updates until the gains are at their target
	idle         int        // frames since the gains came to rest
	limit        Limiter
}

// history holds the last two inputs and outputs of each band. In this form
// (direct form I) a coefficient change does not make the output jump.
type history [6]struct{ x1, x2, y1, y2 float64 }

// State is a saved Filter state. The zero value is ready for Save.
type State struct {
	s    state
	hist []history
}

// NewFilter returns a filter that has the given gains from its first sample.
func NewFilter(rate, channels int, gains [6]float64) *Filter {
	f := &Filter{
		rate: rate, channels: channels,
		step: min(max(rate/1400, 16), block),
		hist: make([]history, channels),
	}
	f.s.target = f.targets(gains)
	f.Reset()
	return f
}

func (f *Filter) targets(gains [6]float64) (t [7]float64) {
	bands := Bands(gains, f.rate)
	for i, b := range bands {
		t[i] = b.Gain
	}
	t[6] = preamp(bands, f.rate)
	return t
}

// Set makes the gains glide to new values.
func (f *Filter) Set(gains [6]float64) {
	t := f.targets(gains)
	if t == f.s.target {
		return
	}
	f.s.target = t
	f.s.left = max(int(glide*float64(f.rate))/f.step, 1)
}

// Reset forgets the past, as after a seek: the next sample is the first one
// of a new sound, at the target gains.
func (f *Filter) Reset() {
	clear(f.hist)
	f.s = state{gain: f.s.target, target: f.s.target, limit: NewLimiter(f.rate, f.channels), idle: int(settle * float64(f.rate))}
	f.update()
}

// Transparent reports whether samples currently pass untouched.
func (f *Filter) Transparent() bool {
	return f.s.left == 0 && f.s.gain == [7]float64{} && f.s.idle >= int(settle*float64(f.rate)) && f.s.limit.Idle()
}

// Save copies the state into st, reusing its memory.
func (f *Filter) Save(st *State) {
	st.s = f.s
	st.hist = append(st.hist[:0], f.hist...)
}

// Load goes back to a state saved from this filter.
func (f *Filter) Load(st *State) {
	f.s = st.s
	copy(f.hist, st.hist)
	f.update()
}

func (f *Filter) update() {
	for i := range f.coefs {
		b := shapes[i]
		b.Gain = f.s.gain[i]
		f.coefs[i] = b.coefs(float64(f.rate))
	}
	f.s.level = math.Pow(10, f.s.gain[6]/20)
}

// Process filters interleaved samples in place.
func (f *Filter) Process(samples []float32) {
	for len(samples) > 0 {
		frames := min(len(samples)/f.channels, block)
		if frames == 0 {
			return
		}
		from := f.s.level
		if f.s.left > 0 {
			frames = min(frames, f.step)
			for i := range f.s.gain {
				f.s.gain[i] += (f.s.target[i] - f.s.gain[i]) / float64(f.s.left)
			}
			if f.s.left--; f.s.left == 0 {
				f.s.gain = f.s.target
				f.s.idle = 0
			}
			f.update()
		}
		part := samples[:frames*f.channels]
		samples = samples[len(part):]
		// Once at rest, bands at 0 dB are left out when their memory is gone.
		all := f.s.left > 0 || f.s.idle < int(settle*float64(f.rate))
		if all && f.s.left == 0 {
			f.s.idle += frames
		}
		if all || f.s.gain != [7]float64{} {
			for ch := range f.channels {
				f.channel(part, ch, all, from)
			}
			f.s.limit.Process(part)
		} else {
			f.remember(part)
			if !f.s.limit.Idle() {
				f.s.limit.Process(part)
			}
		}
	}
}

// remember keeps the end of samples that passed untouched as the history of
// every band, so that a band can start to move without a jump.
func (f *Filter) remember(samples []float32) {
	for ch := range f.channels {
		h := f.hist[ch][0]
		for i := max(ch, len(samples)-2*f.channels+ch); i < len(samples); i += f.channels {
			h.x2, h.x1 = h.x1, float64(samples[i])
		}
		h.y1, h.y2 = h.x1, h.x2
		for i := range f.hist[ch] {
			f.hist[ch][i] = h
		}
	}
}

func (f *Filter) channel(samples []float32, ch int, all bool, from float64) {
	var buf [block]float64
	n := 0
	for i := ch; i < len(samples); i += f.channels {
		buf[n] = float64(samples[i])
		n++
	}
	x := buf[:n]
	for i := range f.coefs {
		h := &f.hist[ch][i]
		if !all && f.s.gain[i] == 0 {
			// Keep the history, for when the band starts to move.
			if n >= 2 {
				h.x1, h.x2 = x[n-1], x[n-2]
			} else {
				h.x1, h.x2 = x[0], h.x1
			}
			h.y1, h.y2 = h.x1, h.x2
			continue
		}
		c := f.coefs[i]
		x1, x2, y1, y2 := h.x1, h.x2, h.y1, h.y2
		for j, v := range x {
			y := c.b0*v + c.b1*x1 + c.b2*x2 - c.a1*y1 - c.a2*y2
			x2, x1 = x1, v
			y2, y1 = y1, y
			x[j] = y
		}
		// Silence must not decay into denormal numbers, which are slow.
		if math.Abs(y1) < 1e-30 && math.Abs(y2) < 1e-30 {
			y1, y2 = 0, 0
		}
		h.x1, h.x2, h.y1, h.y2 = x1, x2, y1, y2
	}
	level := from
	step := (f.s.level - from) / float64(n)
	for j, i := 0, ch; j < n; j, i = j+1, i+f.channels {
		level += step
		samples[i] = float32(x[j] * level)
	}
}

// Rate returns the sample rate the filter was made for.
func (f *Filter) Rate() int { return f.rate }
