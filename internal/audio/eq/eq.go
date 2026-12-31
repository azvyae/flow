// Package eq is Flow's six band equalizer: a low shelf, four peaks and a
// high shelf, the presets, and the level reduction that keeps a raised curve
// from clipping.
//
// The gains a user sets are what is heard at core.EqualizerBands: the bands
// overlap, so Bands solves for the filter gains whose combined curve passes
// through the wanted points.
package eq

import (
	"math"

	"github.com/azvyae/flow/internal/core"
)

// Preset is a named set of band gains.
type Preset struct {
	Name  string
	Gains [6]float64 // dB at core.EqualizerBands
}

var presets = []Preset{
	{"Flat", [6]float64{}},
	{"Acoustic", [6]float64{4.5, 3.5, 1, 1.5, 3, 2.5}},
	{"Bass Booster", [6]float64{6, 4.5, 1.5, 0, 0, 0}},
	{"Bass Reducer", [6]float64{-6, -4.5, -1.5, 0, 0, 0}},
	{"Classical", [6]float64{4, 3, -1, -1, 1, 3.5}},
	{"Dance", [6]float64{5.5, 4, 0, 1.5, 3.5, 2}},
	{"Deep", [6]float64{5, 3, 1.5, 2, 0, -4.5}},
	{"Electronic", [6]float64{5, 3.5, -1, 1, 1.5, 5}},
	{"Hip-Hop", [6]float64{5, 3.5, -0.5, -0.5, 1, 3}},
	{"Jazz", [6]float64{3.5, 2, -1, -1, 1, 3.5}},
	{"Latin", [6]float64{4, 1.5, -1.5, -1.5, 0, 4.5}},
	{"Loudness", [6]float64{6, 3, -1, -1, 1.5, 4}},
	{"Lounge", [6]float64{-2.5, 0.5, 3.5, 2, -1, 1.5}},
	{"Piano", [6]float64{2.5, 1, 2, 3, 2.5, 3.5}},
	{"Pop", [6]float64{-1.5, 0.5, 3, 3, 0.5, -1.5}},
	{"R&B", [6]float64{6, 4.5, -1, -1.5, 2, 3}},
	{"Rock", [6]float64{5, 3, -1, -0.5, 2.5, 4.5}},
	{"Small Speakers", [6]float64{5.5, 4, 1.5, 0, -1.5, -4}},
	{"Spoken Word", [6]float64{-4, -1, 2.5, 4, 3.5, 0}},
	{"Treble Booster", [6]float64{0, 0, 0, 1, 3.5, 6}},
	{"Treble Reducer", [6]float64{0, 0, 0, -1, -3.5, -6}},
	{"Vocal Booster", [6]float64{-2, -1, 2.5, 4, 3, -1}},
}

// Presets returns the presets in the order to show them, "Flat" first.
func Presets() []Preset { return append([]Preset(nil), presets...) }

// Kind is the shape of a band.
type Kind uint8

// The shapes of the bands.
const (
	LowShelf Kind = iota
	Peak
	HighShelf
)

// Band is one biquad: a shape, its frequency in Hz, its Q and its gain in
// dB. The coefficients follow the Audio EQ Cookbook.
type Band struct {
	Kind Kind
	Freq float64
	Q    float64
	Gain float64
}

// The shelves turn between their own band and the neighbour, so that they
// have reached their level at the band they are named after.
var shapes = [6]Band{
	{Kind: LowShelf, Freq: 95, Q: math.Sqrt2 / 2},
	{Kind: Peak, Freq: core.EqualizerBands[1], Q: 1},
	{Kind: Peak, Freq: core.EqualizerBands[2], Q: 1},
	{Kind: Peak, Freq: core.EqualizerBands[3], Q: 1},
	{Kind: Peak, Freq: core.EqualizerBands[4], Q: 0.9},
	{Kind: HighShelf, Freq: 7000, Q: math.Sqrt2 / 2},
}

// maxBandGain bounds what Bands may ask of one filter when neighbouring
// gains pull in opposite directions.
const maxBandGain = 24

type coefs struct{ b0, b1, b2, a1, a2 float64 }

func (b Band) coefs(rate float64) coefs {
	a := math.Pow(10, b.Gain/40)
	sin, cos := math.Sincos(2 * math.Pi * b.Freq / rate)
	alpha := sin / (2 * b.Q)
	var b0, b1, b2, a0, a1, a2 float64
	switch b.Kind {
	case Peak:
		b0, b1, b2 = 1+alpha*a, -2*cos, 1-alpha*a
		a0, a1, a2 = 1+alpha/a, -2*cos, 1-alpha/a
	default:
		// The high shelf is the low shelf with the spectrum mirrored.
		s := 2 * math.Sqrt(a) * alpha
		c := cos
		if b.Kind == HighShelf {
			c = -cos
		}
		b0 = a * ((a + 1) - (a-1)*c + s)
		b1 = 2 * a * ((a - 1) - (a+1)*c)
		b2 = a * ((a + 1) - (a-1)*c - s)
		a0 = (a + 1) + (a-1)*c + s
		a1 = -2 * ((a - 1) + (a+1)*c)
		a2 = (a + 1) + (a-1)*c - s
		if b.Kind == HighShelf {
			b1, a1 = -b1, -a1
		}
	}
	return coefs{b0 / a0, b1 / a0, b2 / a0, a1 / a0, a2 / a0}
}

// response is the gain in dB at a frequency.
func (c coefs) response(freq, rate float64) float64 {
	sin, cos := math.Sincos(2 * math.Pi * freq / rate)
	cos2, sin2 := cos*cos-sin*sin, 2*sin*cos
	nr, ni := c.b0+c.b1*cos+c.b2*cos2, c.b1*sin+c.b2*sin2
	dr, di := 1+c.a1*cos+c.a2*cos2, c.a1*sin+c.a2*sin2
	return 10 * math.Log10((nr*nr+ni*ni)/(dr*dr+di*di))
}

// usable reports whether a band fits below the Nyquist frequency.
func usable(i int, rate float64) bool {
	if i == 5 {
		return rate >= 32000
	}
	return core.EqualizerBands[i] < 0.4*rate
}

// Clamp limits gains to what the equalizer offers.
func Clamp(gains [6]float64) [6]float64 {
	for i, g := range gains {
		if g != g {
			g = 0
		}
		gains[i] = min(max(g, -core.MaxEqualizerGain), core.MaxEqualizerGain)
	}
	return gains
}

func sum(bands *[6]Band, freq, rate float64) float64 {
	total := 0.0
	for i := range bands {
		if bands[i].Gain != 0 {
			total += bands[i].coefs(rate).response(freq, rate)
		}
	}
	return total
}

// Bands returns the filters whose combined curve has the wanted gains, in
// dB, at core.EqualizerBands for audio at the given sample rate. Bands above
// what the rate can carry have gain 0.
func Bands(gains [6]float64, rate int) [6]Band {
	bands := shapes
	want := Clamp(gains)
	if want == ([6]float64{}) || rate <= 0 {
		return bands
	}
	fs := float64(rate)
	at := core.EqualizerBands
	// In dB a band's curve is close to proportional to its gain, so the
	// influence of the bands on each other is nearly a matrix. A few rounds
	// with it settle what is left of the difference.
	var m [6][6]float64
	for i := range m {
		m[i][i] = 1
		for j := range m {
			if usable(i, fs) && usable(j, fs) {
				b := shapes[j]
				b.Gain = 6
				m[i][j] = b.coefs(fs).response(at[i], fs) / b.Gain
			}
		}
	}
	for range 12 {
		var miss [6]float64
		worst := 0.0
		for i := range miss {
			if usable(i, fs) {
				miss[i] = want[i] - sum(&bands, at[i], fs)
				worst = max(worst, math.Abs(miss[i]))
			}
		}
		if worst < 0.001 {
			break
		}
		for i, d := range solve(m, miss) {
			bands[i].Gain = min(max(bands[i].Gain+d, -maxBandGain), maxBandGain)
		}
	}
	return bands
}

// solve is Gaussian elimination. The matrix is diagonally dominant enough
// that it needs no pivoting.
func solve(m [6][6]float64, v [6]float64) [6]float64 {
	for i := range m {
		for j := i + 1; j < len(m); j++ {
			f := m[j][i] / m[i][i]
			for k := i; k < len(m); k++ {
				m[j][k] -= f * m[i][k]
			}
			v[j] -= f * v[i]
		}
	}
	for i := len(m) - 1; i >= 0; i-- {
		for k := i + 1; k < len(m); k++ {
			v[i] -= m[i][k] * v[k]
		}
		v[i] /= m[i][i]
	}
	return v
}

// Preamp is the level change in dB, 0 or below, that keeps the highest point
// of the combined curve at full scale.
func Preamp(gains [6]float64) float64 { return preamp(Bands(gains, 48000), 48000) }

func preamp(bands [6]Band, rate int) float64 {
	fs := float64(rate)
	var c [6]coefs
	flat := true
	for i, b := range bands {
		c[i] = b.coefs(fs)
		flat = flat && b.Gain == 0
	}
	if flat {
		return 0
	}
	top := 0.0
	for f := 10.0; f < fs/2; f *= 1.03 {
		total := 0.0
		for i := range c {
			total += c[i].response(f, fs)
		}
		top = max(top, total)
	}
	if top < 0.001 {
		return 0
	}
	// The maximum can lie between two points of the grid.
	return -(top + 0.02)
}
