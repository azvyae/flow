package ui

import (
	"math"
	"testing"
)

func TestSpringIsFrameRateIndependent(t *testing.T) {
	for _, damping := range []float64{0.8, 1} {
		a, b := newSpring(0.35, damping), newSpring(0.35, damping)
		a.target, b.target = 1, 1
		a.advance(0.2)
		for range 20 {
			b.advance(0.01)
		}
		if math.Abs(a.x-b.x) > 1e-9 || math.Abs(a.v-b.v) > 1e-9 {
			t.Errorf("damping %v: one step %v, twenty steps %v", damping, a.x, b.x)
		}
		a.advance(3)
		if math.Abs(a.x-1) > 1e-6 {
			t.Errorf("damping %v settles at %v", damping, a.x)
		}
	}
}
