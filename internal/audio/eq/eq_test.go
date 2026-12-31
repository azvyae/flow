package eq

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/azvyae/flow/internal/core"
)

// tone runs a sine through a new filter and returns the gain in dB after the
// filter has settled, and the highest sample.
func tone(rate int, gains [6]float64, freq, amp float64) (db, peak float64) {
	f := NewFilter(rate, 1, gains)
	n := rate / 2
	buf := make([]float32, n)
	for i := range buf {
		buf[i] = float32(amp * math.Sin(2*math.Pi*freq*float64(i)/float64(rate)))
	}
	f.Process(buf)
	// Correlating with the tone measures it whatever its phase.
	var re, im float64
	w := 0.0
	for i := n / 2; i < n; i++ {
		s, c := math.Sincos(2 * math.Pi * freq * float64(i) / float64(rate))
		h := 0.5 - 0.5*math.Cos(4*math.Pi*float64(i-n/2)/float64(n))
		re, im, w = re+h*c*float64(buf[i]), im+h*s*float64(buf[i]), w+h
		peak = max(peak, math.Abs(float64(buf[i])))
	}
	return 20 * math.Log10(2*math.Hypot(re, im)/w/amp), peak
}

func TestResponseHasTheWantedGains(t *testing.T) {
	sets := []Preset{
		{"all up", [6]float64{12, 12, 12, 12, 12, 12}},
		{"zigzag", [6]float64{8, -8, 8, -8, 8, -8}},
		{"extreme V", [6]float64{12, 6, -12, -12, 6, 12}},
	}
	for i := range 6 {
		var g [6]float64
		g[i] = 12
		sets = append(sets, Preset{fmt.Sprint("band ", i), g})
		g[i] = -12
		sets = append(sets, Preset{fmt.Sprint("band ", i, " down"), g})
	}
	worst := 0.0
	for _, rate := range []int{44100, 48000, 192000} {
		for _, p := range append(Presets(), sets...) {
			pre := preamp(Bands(p.Gains, rate), rate)
			for i, freq := range core.EqualizerBands {
				db, _ := tone(rate, p.Gains, freq, 0.1)
				off := math.Abs(db - pre - p.Gains[i])
				worst = max(worst, off)
				if off > 0.05 {
					t.Errorf("%s at %d Hz: %.2f dB at %.0f Hz, want %.2f", p.Name, rate, db-pre, freq, p.Gains[i])
				}
			}
		}
	}
	t.Logf("worst difference %.4f dB", worst)
}

func TestLowRates(t *testing.T) {
	for _, rate := range []int{8000, 11025, 16000, 22050} {
		f := NewFilter(rate, 1, [6]float64{12, -12, 12, -12, 12, 12})
		buf := make([]float32, rate)
		buf[0] = 1
		f.Process(buf)
		if v := math.Abs(float64(buf[rate-1])); !(v < 1e-6) {
			t.Errorf("%d Hz: still %g after a second", rate, v)
		}
	}
}

func TestPreampKeepsTonesBelowFullScale(t *testing.T) {
	for _, p := range Presets() {
		if pre := Preamp(p.Gains); pre > 0 || (p.Name == "Flat") != (pre == 0) && p.Name != "Bass reducer" && p.Name != "Treble reducer" {
			t.Errorf("%s: preamp %.2f dB", p.Name, pre)
		}
		// The filter without its limiter, so that the preamp has to do it alone.
		top := math.Inf(-1)
		for f := 15.0; f < 22000; f *= 1.01 {
			b := Bands(p.Gains, 44100)
			top = max(top, sum(&b, f, 44100)+preamp(b, 44100))
		}
		if top > 0 {
			t.Errorf("%s: a tone reaches %+.3f dB", p.Name, top)
		}
	}
}

// signals are full-scale inputs that are harder on a filter than music.
func signals(rate, frames int) map[string][]float32 {
	rng := rand.New(rand.NewPCG(1, 2))
	out := map[string][]float32{}
	noise, square, sweep, flips := make([]float32, 2*frames), make([]float32, 2*frames), make([]float32, 2*frames), make([]float32, 2*frames)
	sign, phase := float32(1), 0.0
	for i := range frames {
		noise[2*i], noise[2*i+1] = rng.Float32()*2-1, rng.Float32()*2-1
		s := float32(1)
		if i*2*70/rate%2 == 1 {
			s = -1
		}
		square[2*i], square[2*i+1] = s, -s
		phase += 2 * math.Pi * 20 * math.Pow(1000, float64(i)/float64(frames)) / float64(rate)
		v := float32(math.Sin(phase))
		sweep[2*i], sweep[2*i+1] = v, v
		if rng.IntN(100) == 0 {
			sign = -sign
		}
		flips[2*i], flips[2*i+1] = sign, sign
	}
	out["noise"], out["square"], out["sweep"], out["random flips"] = noise, square, sweep, flips
	return out
}

func TestFullScaleNeverClips(t *testing.T) {
	const rate = 44100
	for name, in := range signals(rate, rate) {
		for _, p := range Presets() {
			f := NewFilter(rate, 2, p.Gains)
			buf := append([]float32(nil), in...)
			f.Process(buf)
			var top float32
			for _, v := range buf {
				top = max(top, v, -v)
			}
			if top > 1 {
				t.Errorf("%s with %s peaks at %v", p.Name, name, top)
			}
			if name == "sweep" && !f.s.limit.Idle() {
				t.Errorf("%s: a tone needed the limiter", p.Name)
			}
		}
	}
}

func TestFlatIsBitExact(t *testing.T) {
	in := signals(48000, 48000)["noise"]
	f := NewFilter(48000, 2, [6]float64{})
	got := append([]float32(nil), in...)
	f.Process(got)
	for i := range in {
		if got[i] != in[i] {
			t.Fatalf("sample %d changed", i)
		}
	}
	// And again after an equalizer was on for a while.
	f.Set([6]float64{12, -12, 5, 3, -7, 12})
	f.Process(append([]float32(nil), in...))
	f.Set([6]float64{})
	f.Process(append([]float32(nil), in...))
	f.Process(append([]float32(nil), in[:len(in)/2]...))
	if !f.Transparent() {
		t.Fatalf("not transparent again: %+v", f.s)
	}
	got = append([]float32(nil), in...)
	f.Process(got)
	for i := range in {
		if got[i] != in[i] {
			t.Fatalf("sample %d changed after switching off", i)
		}
	}
}

// TestMovingBandsDoNotClick drags every band across its range under a low
// tone. A click would show as a jump in the second difference, which for a
// clean 100 Hz tone is tiny.
func TestMovingBandsDoNotClick(t *testing.T) {
	const rate, freq = 44100, 100.0
	for band := range 6 {
		f := NewFilter(rate, 1, [6]float64{})
		buf := make([]float32, 2*rate)
		for i := range buf {
			buf[i] = float32(0.5 * math.Sin(2*math.Pi*freq*float64(i)/rate))
		}
		clean := 0.5 * math.Pow(2*math.Pi*freq/rate, 2)
		for i := 0; i < len(buf); i += rate / 60 {
			var g [6]float64
			g[band] = 12 * math.Sin(float64(i)/3000)
			if i > rate {
				g[band] = 0
			}
			f.Set(g)
			f.Process(buf[i:min(i+rate/60, len(buf))])
		}
		worst := 0.0
		for i := 2; i < len(buf); i++ {
			worst = max(worst, math.Abs(float64(buf[i])-2*float64(buf[i-1])+float64(buf[i-2])))
		}
		// The steepest clean signal is 12 dB louder; allow as much again.
		if worst > 8*clean {
			t.Errorf("band %d: a step of %g, a clean tone has %g", band, worst, clean)
		}
		t.Logf("band %d: %.2f times the clean tone", band, worst/clean)
	}
}

func TestSaveAndLoad(t *testing.T) {
	in := signals(44100, 20000)["noise"]
	f := NewFilter(44100, 2, [6]float64{3, 0, -4, 0, 5, 6})
	f.Process(append([]float32(nil), in[:8000]...))
	f.Set([6]float64{-3, 1, 4, 0, 5, 6})
	f.Process(append([]float32(nil), in[8000:8400]...))
	var st State
	f.Save(&st)
	a := append([]float32(nil), in[8400:]...)
	f.Process(a)
	f.Load(&st)
	b := append([]float32(nil), in[8400:]...)
	f.Process(b)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("sample %d differs after Load", i)
		}
	}
	if n := testing.AllocsPerRun(20, func() { f.Save(&st); f.Set([6]float64{1}); f.Process(b[:4096]); f.Load(&st) }); n != 0 {
		t.Fatalf("%v allocations per block", n)
	}
}

func BenchmarkFilter(b *testing.B) {
	for _, rate := range []int{44100, 192000} {
		in := signals(rate, rate)["noise"]
		for _, moving := range []bool{false, true} {
			b.Run(fmt.Sprintf("%d/moving=%v", rate, moving), func(b *testing.B) {
				f := NewFilter(rate, 2, [6]float64{6, 4, -1, -1, 2, 5})
				buf := make([]float32, len(in))
				b.ReportAllocs()
				for i := range b.N {
					copy(buf, in)
					for j := 0; j < len(buf); j += len(buf) / 60 {
						if moving {
							f.Set([6]float64{float64(i%7 + j%5), 4, -1, -1, 2, 5})
						}
						f.Process(buf[j:min(j+len(buf)/60, len(buf))])
					}
				}
				// One iteration is one second of audio.
				b.ReportMetric(b.Elapsed().Seconds()/float64(b.N)*100, "%core")
			})
		}
	}
}
