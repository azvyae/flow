package ui

import (
	"image"

	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/azvyae/flow/internal/core"
)

// pageMotion moves between pages. Opening something pushes it in from the
// right over the page it came from, going back returns it there. Choosing
// another place in the sidebar is a change of subject, not a step deeper, so
// that page only fades in.
type pageMotion struct {
	shown  route // drawn in the last frame
	at     int   // its place in the history
	ready  bool
	other  route // the page on its way out, or under the new one
	kind   pageKind
	travel spring // 0: other covers the view, 1: shown does
}

type pageKind int

const (
	pageStill pageKind = iota
	pageFade
	pagePush
	pagePop
)

// deep reports whether r is reached from another page, not the sidebar.
func (r route) deep() bool {
	return r.view == "album" || r.view == "artist" || r.view == "playlist" && source(r.id) == core.SourceSpotify
}

func (u *UI) drawPages(gtx C) {
	m, now := &u.page, u.here()
	switch {
	case !m.ready:
		m.ready, m.shown, m.at = true, now, u.at
	case now != m.shown:
		kind := pageFade
		// Two pages of one kind share their state and cannot both be drawn.
		if now.view != m.shown.view {
			switch {
			case u.at > m.at && now.deep():
				kind = pagePush
			case u.at < m.at && m.shown.deep():
				kind = pagePop
			}
		}
		// Turning round half way keeps the place and the speed.
		x, v := 0.0, 0.0
		if m.kind != pageStill && m.kind != pageFade && kind != pageFade && m.other == now {
			x, v = 1-m.travel.x, -m.travel.v
		} else if kind != pageFade {
			v = pushImpulse
		}
		m.other, m.shown, m.at, m.kind = m.shown, now, u.at, kind
		m.travel = pushSpring()
		m.travel.from(x, v)
	}
	k := 1.0
	if m.kind != pageStill {
		k = m.travel.to(gtx, 1, u.reduced)
		if !m.travel.moving {
			m.kind, k = pageStill, 1
		}
	}
	size := gtx.Constraints.Max
	page := func(gtx C, r route, x int) {
		u.clipped(gtx, image.Rectangle{Max: size}.Add(image.Pt(x, 0)), func(gtx C) {
			if m.kind == pagePush || m.kind == pagePop {
				paint.Fill(gtx.Ops, u.th.bg)
			}
			if draw := views[r.view]; draw != nil {
				draw(u, gtx, r.id)
			}
		})
	}
	// The page underneath moves 0.3 as far and is dimmed by up to a tenth.
	under := func(gtx C, r route, k float64) {
		page(gtx, r, -int(0.3*float64(size.X)*k))
		paint.FillShape(gtx.Ops, grey(0, 0.1*min(1, max(0, k))), clip.Rect{Max: size}.Op())
	}
	switch m.kind {
	case pagePush:
		under(gtx.Disabled(), m.other, k)
		page(gtx, now, int(float64(size.X)*(1-k)))
	case pagePop:
		under(gtx, now, 1-k)
		page(gtx.Disabled(), m.other, int(float64(size.X)*k))
	case pageFade:
		o := paint.PushOpacity(gtx.Ops, float32(min(1, max(0, k))))
		page(gtx, now, 0)
		o.Pop()
	default:
		page(gtx, now, 0)
	}
}
