package ui

import (
	"math"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
)

// spring is an interruptible animated value: a new target keeps the current
// position and speed. Response and damping are Apple's parameters.
type spring struct {
	response, damping float64
	x, v, target      float64
	last              time.Time
	set, moving       bool
}

func newSpring(response, damping float64) spring { return spring{response: response, damping: damping} }

// Springs measured on iOS (the smooth-animation skill).
func sheetSpring() spring   { return newSpring(0.344, 1) }
func popoverSpring() spring { return newSpring(0.345, 0.8) }
func menuSpring() spring    { return newSpring(0.32, 0.8) }
func alertSpring() spring   { return newSpring(0.275, 1) }
func pushSpring() spring    { return newSpring(0.3, 1) }

// pushImpulse is the speed, in page widths per second, at which iOS starts a
// page: from rest the same spring feels sluggish.
const pushImpulse = 8.773

// from puts the spring at x, moving at v, so that the next to animates.
func (s *spring) from(x, v float64) {
	s.set, s.x, s.v, s.target, s.moving = true, x, v, x, false
}

// tune changes the spring's character and keeps its place and speed.
func (s *spring) tune(response, damping float64) { s.response, s.damping = response, damping }

// maxStep keeps a slow frame, such as the first one of a new panel, from
// swallowing the start of its motion.
const maxStep = 1.0 / 30

func switchSpring() spring  { return newSpring(0.3, 1) }
func segmentSpring() spring { return newSpring(0.4, 0.85) }

// to moves towards target and returns the value for this frame. The first
// call jumps there. It asks for another frame only while moving.
func (s *spring) to(gtx layout.Context, target float64, reduced bool) float64 {
	if !s.set || reduced {
		s.set, s.x, s.v, s.target, s.moving = true, target, 0, target, false
		return target
	}
	if target != s.target {
		s.target = target
		if !s.moving {
			s.moving, s.last = true, gtx.Now
		}
	}
	if !s.moving {
		return s.x
	}
	s.advance(min(maxStep, gtx.Now.Sub(s.last).Seconds()))
	s.last = gtx.Now
	if math.Abs(s.x-target) < 0.0008 && math.Abs(s.v) < 0.01 {
		s.x, s.v, s.moving = target, 0, false
		return target
	}
	gtx.Execute(op.InvalidateCmd{})
	return s.x
}

// advance solves the damped oscillator exactly, so any frame rate gives the
// same curve.
func (s *spring) advance(dt float64) {
	if dt <= 0 {
		return
	}
	w := 2 * math.Pi / s.response
	d, v := s.x-s.target, s.v
	if s.damping >= 1 {
		e := math.Exp(-w * dt)
		b := v + w*d
		s.x = s.target + (d+b*dt)*e
		s.v = (b - w*(d+b*dt)) * e
		return
	}
	z := s.damping
	wd := w * math.Sqrt(1-z*z)
	e := math.Exp(-z * w * dt)
	sin, cos := math.Sincos(wd * dt)
	b := (v + z*w*d) / wd
	s.x = s.target + e*(d*cos+b*sin)
	s.v = e * (wd*(b*cos-d*sin) - z*w*(d*cos+b*sin))
}
