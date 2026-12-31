package ui

import (
	"image"
	"image/color"
	"time"

	"gioui.org/f32"
	"gioui.org/unit"
)

type (
	unitDp     = unit.Dp
	colorNRGBA = color.NRGBA
)

func pt(p image.Point) f32.Point { return f32.Pt(float32(p.X), float32(p.Y)) }

// throttle passes on the first value at once and then the newest one, at
// most every 40 ms. Window goroutine only.
type throttle struct {
	u       *UI
	last    time.Time
	pending bool
	value   float64
}

func (t *throttle) send(v float64, f func(float64)) {
	t.value = v
	if t.pending {
		return
	}
	wait := 40*time.Millisecond - time.Since(t.last)
	if wait <= 0 {
		t.last = time.Now()
		f(v)
		return
	}
	t.pending = true
	time.AfterFunc(wait, func() {
		t.u.post(func() {
			t.pending, t.last = false, time.Now()
			f(t.value)
		})
	})
}
