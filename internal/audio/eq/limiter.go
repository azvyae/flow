package eq

import "math"

// ceiling is what the limiter lets through: just below full scale, so that
// rounding to float32 cannot go above it.
const ceiling = 0.99999

// Limiter turns the level down at once when a sample would exceed full
// scale, and back up slowly. While nothing does, samples pass untouched.
type Limiter struct {
	channels int
	release  float64 // per frame
	gain     float64
}

// NewLimiter returns an idle limiter for interleaved samples.
func NewLimiter(rate, channels int) Limiter {
	return Limiter{channels: channels, release: 1 - math.Exp(-1/(0.15*float64(rate))), gain: 1}
}

// Idle reports whether the level is not turned down.
func (l *Limiter) Idle() bool { return l.gain == 1 }

// Process limits interleaved samples in place.
func (l *Limiter) Process(samples []float32) {
	var top float32
	for _, v := range samples {
		top = max(top, v, -v)
	}
	if l.gain == 1 && top <= ceiling {
		return
	}
	g := l.gain
	for i := 0; i+l.channels <= len(samples); i += l.channels {
		frame := samples[i : i+l.channels]
		var peak float32
		for _, v := range frame {
			peak = max(peak, v, -v)
		}
		g += (1 - g) * l.release
		if p := float64(peak); p*g > ceiling {
			g = ceiling / p
		}
		for j := range frame {
			frame[j] = float32(float64(frame[j]) * g)
		}
	}
	if g > 0.99999 {
		g = 1
	}
	l.gain = g
}
