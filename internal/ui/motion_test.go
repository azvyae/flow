package ui

import (
	"testing"
	"time"

	"gioui.org/io/key"
)

// A panel must grow over several frames, and shrink again after it closed.
func TestPanelsAnimate(t *testing.T) {
	s := newStage(t, 3)
	seen := func(x func() (float64, bool)) (steps int) {
		for range 400 {
			time.Sleep(4 * time.Millisecond)
			s.frame()
			v, ok := x()
			if !ok {
				break
			}
			if v > 0.02 && v < 0.98 {
				steps++
			}
		}
		return steps
	}
	s.u.openSettings("general")
	if n := seen(func() (float64, bool) { d := s.u.dialog; return d.in.x, d.in.moving || d.in.x == 0 }); n < 3 {
		t.Errorf("the dialog opened in %d visible steps", n)
	}
	s.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	s.frame()
	if s.u.dialog != nil || s.u.oldDialog == nil {
		t.Fatal("Escape closes the dialog, which then leaves")
	}
	if n := seen(func() (float64, bool) {
		if s.u.oldDialog == nil {
			return 0, false
		}
		return s.u.oldDialog.in.x, true
	}); n < 3 || s.u.oldDialog != nil {
		t.Errorf("the dialog closed in %d visible steps", n)
	}
	s.settle()

	s.u.goTo("album", s.u.albums.list.pages[0][0].ID)
	s.frame()
	if s.u.page.kind != pagePush {
		t.Fatalf("opening an album moves as %v", s.u.page.kind)
	}
	for range 4 {
		time.Sleep(8 * time.Millisecond)
		s.frame()
	}
	x := s.u.page.travel.x
	s.u.back() // half way
	s.frame()
	if got := s.u.page.travel.x; s.u.page.kind != pagePop || got > 1-x+0.3 {
		t.Errorf("turning round at %.2f starts at %.2f, kind %v", x, got, s.u.page.kind)
	}
	s.settle()
	if s.u.page.kind != pageStill {
		t.Error("the page never came to rest")
	}
}
