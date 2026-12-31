package ui

import (
	"image"
	"math"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// popover is a transient panel attached to a control, or a menu.
type popover struct {
	id     string
	anchor image.Rectangle // in window pixels
	width  unit.Dp
	// draw lays the content out in the given width from the top left corner
	// and returns its height in pixels.
	draw func(gtx C, w int) int

	height  int
	in      spring
	born    int
	menu    bool
	closing bool // shrinking back into its control; draws, but takes no input
}

// openPopover shows a panel below the control at r of the current box, or
// closes it when it is already open.
func (u *UI) openPopover(id string, r image.Rectangle, width unit.Dp, draw func(gtx C, w int) int) {
	if u.pop != nil && u.pop.id == id {
		u.pop = nil
		return
	}
	u.pop = &popover{id: id, anchor: r.Add(u.org), width: width, draw: draw, in: popoverSpring(), born: u.frame}
	u.pop.in.from(0, 0)
}

func (u *UI) popped(id string) bool { return u.pop != nil && u.pop.id == id }

// catchOutside closes p on a press anywhere else, which does nothing more.
func (u *UI) catchOutside(gtx C, p *popover) {
	all := clip.Rect{Max: u.size}.Push(gtx.Ops)
	event.Op(gtx.Ops, p)
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: p, Kinds: pointer.Press | pointer.Scroll, ScrollY: pointer.ScrollRange{Min: math.MinInt32, Max: math.MaxInt32}})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Kind == pointer.Press && u.frame > p.born+1 && u.pop == p {
			u.pop = nil
		}
	}
	all.Pop()
}

func (u *UI) drawPopover(gtx C, p *popover) {
	if !p.closing {
		u.catchOutside(gtx, p)
	}

	m := gtx.Dp(8)
	w := min(gtx.Dp(p.width), u.size.X-2*m)
	x := p.anchor.Min.X
	if p.anchor.Dx() > 0 { // centred under a control; menus open at the pointer
		x = p.anchor.Min.X + (p.anchor.Dx()-w)/2
	}
	x = max(m, min(x, u.size.X-w-m))
	y := p.anchor.Max.Y + gtx.Dp(6)
	if p.anchor.Dx() == 0 {
		y = p.anchor.Max.Y
	}
	maxH := u.size.Y - 2*m
	pointed := p.id == "output" || p.id == "signal"
	above := false
	if pointed {
		belowSpace := u.size.Y - y - m
		aboveSpace := p.anchor.Min.Y - gtx.Dp(6) - m
		above = p.height > belowSpace && aboveSpace > belowSpace
		maxH = max(1, belowSpace)
		if above {
			maxH = aboveSpace
		}
	}
	h := min(p.height, maxH)
	if above {
		y = p.anchor.Min.Y - gtx.Dp(6) - h
	} else if !pointed && y+h > u.size.Y-m {
		y = max(m, u.size.Y-m-h)
	}
	// Out of the control it belongs to, and back into it.
	target := 1.0
	if p.closing {
		target = 0
	} else if p.height == 0 { // measured in this frame, shown from the next
		target = 0
		gtx.Execute(op.InvalidateCmd{})
	}
	k := p.in.to(gtx, target, u.reduced)
	r := rect(x, y, w, h)
	origin := image.Pt(p.anchor.Min.X+p.anchor.Dx()/2, p.anchor.Max.Y)
	defer paint.PushOpacity(gtx.Ops, float32(min(1, max(0, k*2)))).Pop()
	if k != 1 {
		defer scaled(gtx.Ops, origin, float32(max(0.01, k))).Pop()
	}
	rad := gtx.Dp(radiusL)
	shadow(gtx, u.th.shadow, r, rad, gtx.Dp(18))
	fillRound(gtx.Ops, u.th.raised, r, rad)
	strokeRound(gtx.Ops, u.th.edge, r, rad, float32(gtx.Metric.PxPerDp))
	if pointed && h > 0 {
		cx := min(r.Max.X-rad, max(r.Min.X+rad, origin.X))
		base, rise := r.Min.Y, -gtx.Dp(6)
		if above {
			base, rise = r.Max.Y, -rise
		}
		half := gtx.Dp(6)
		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(pt(image.Pt(cx-half, base)))
		path.LineTo(pt(image.Pt(cx, base+rise)))
		path.LineTo(pt(image.Pt(cx+half, base)))
		paint.FillShape(gtx.Ops, u.th.edge, clip.Stroke{Path: path.End(), Width: float32(gtx.Metric.PxPerDp)}.Op())
		var tip clip.Path
		tip.Begin(gtx.Ops)
		tip.MoveTo(pt(image.Pt(cx-half+1, base-rise/3)))
		tip.LineTo(pt(image.Pt(cx, base+rise)))
		tip.LineTo(pt(image.Pt(cx+half-1, base-rise/3)))
		tip.Close()
		paint.FillShape(gtx.Ops, u.th.raised, clip.Outline{Path: tip.End()}.Op())
	}
	u.box(gtx, r.Union(rect(x, y, w, 1)), func(gtx C) {
		defer clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Max}, rad).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &p.height) // swallow presses between controls
		u.swallow(gtx, &p.height)
		if p.height > maxH {
			u.scroll(gtx, "popover/"+p.id, image.Rectangle{Max: gtx.Constraints.Max}, p.height, func(gtx C, off int) {
				u.box(gtx, rect(0, -off, w, p.height), func(gtx C) {
					if n := p.draw(gtx, w); n != p.height {
						p.height = n
						gtx.Execute(op.InvalidateCmd{})
					}
				})
			})
			return
		}
		if n := p.draw(gtx, w); n != p.height {
			p.height = n
			gtx.Execute(op.InvalidateCmd{})
		}
	})
}

func (u *UI) swallow(gtx C, tag event.Tag) {
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Release | pointer.Scroll, ScrollY: pointer.ScrollRange{Min: math.MinInt32, Max: math.MaxInt32}}); !ok {
			return
		}
	}
}

// ---- menus ----

// menuItem is one line of a menu; the zero value is a separator.
type menuItem struct {
	label   string
	icon    string
	checked bool
	danger  bool
	off     bool
	do      func()
}

// openMenu shows a context menu at the pointer.
func (u *UI) openMenu(id string, items []menuItem) {
	u.pop = nil
	u.menuAt(id, image.Rectangle{Min: u.pointer, Max: u.pointer}.Sub(u.org), items)
}

// menuAt shows a menu under the control at r of the current box.
func (u *UI) menuAt(id string, r image.Rectangle, items []menuItem) {
	u.openPopover(id, r, 232, u.menuDraw(id, items))
	if u.pop != nil {
		u.pop.menu, u.pop.in = true, menuSpring()
		u.pop.in.from(0, 0)
	}
}

func (u *UI) menuDraw(id string, items []menuItem) func(gtx C, w int) int {
	return func(gtx C, w int) int {
		pad := gtx.Dp(5)
		y := pad
		for i, it := range items {
			if it.label == "" {
				fillRect(gtx.Ops, u.th.separator, rect(gtx.Dp(12), y+gtx.Dp(4), w-gtx.Dp(24), max(1, gtx.Dp(1))))
				y += gtx.Dp(9)
				continue
			}
			h := gtx.Dp(28)
			t := u.pressable(gtx, id+"/"+it.label+string(rune('a'+i)), rect(pad, y, w-2*pad, h), it.label, !it.off, func(gtx C, t touch) {
				size := gtx.Constraints.Max
				fg := u.th.text
				if it.danger {
					fg = u.th.danger
				}
				if t.hover || t.focus {
					fillRound(gtx.Ops, u.th.accent, image.Rectangle{Max: size}, gtx.Dp(radiusS+1))
					fg = u.th.onAccent
				}
				if it.off {
					fg = u.th.disabled
				}
				x := gtx.Dp(8)
				name := it.icon
				if it.checked {
					name = "check"
				}
				if name != "" {
					u.icon(gtx, rect(x, 0, gtx.Dp(16), size.Y), name, 15, fg)
				}
				x += gtx.Dp(24)
				u.label(gtx, rect(x, 0, size.X-x-gtx.Dp(8), size.Y), body, fg, it.label)
			})
			if t.clicked() {
				u.pop = nil
				if it.do != nil {
					it.do()
				}
			}
			y += h
		}
		return y + pad
	}
}

// ---- dialogs ----

// dialog is a modal panel in the middle of the window.
type dialog struct {
	id     string
	title  string // accessible name
	width  unit.Dp
	height unit.Dp // 0 = as tall as the content
	draw   func(gtx C, w int) int

	measured int
	in       spring
	born     int
	closing  bool
}

func (u *UI) openDialog(d *dialog) {
	d.in = alertSpring()
	d.in.from(0, 0)
	d.born = u.frame
	u.pop, u.dialog = nil, d
}

func (u *UI) drawDialog(gtx C, d *dialog) {
	target := 0.0
	if !d.closing {
		if d.measured > 0 || d.height > 0 {
			target = 1
		} else {
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	k := d.in.to(gtx, target, u.reduced)
	all := clip.Rect{Max: u.size}.Push(gtx.Ops)
	if !d.closing {
		event.Op(gtx.Ops, d)
		u.swallow(gtx, d)
	}
	paint.Fill(gtx.Ops, fade(u.th.scrim, k))
	all.Pop()

	w := min(gtx.Dp(d.width), u.size.X-gtx.Dp(32))
	h := d.measured
	if d.height > 0 {
		h = gtx.Dp(d.height)
	}
	h = min(max(h, 1), u.size.Y-gtx.Dp(32))
	r := rect((u.size.X-w)/2, (u.size.Y-h)/2, w, h)
	defer paint.PushOpacity(gtx.Ops, float32(min(1, max(0, k)))).Pop()
	if k != 1 && !d.closing { // lands from the viewer's side, leaves by fading only
		defer scaled(gtx.Ops, r.Min.Add(r.Max).Div(2), float32(1.2-0.2*k)).Pop()
	}
	rad := gtx.Dp(radiusL)
	shadow(gtx, u.th.shadow, r, rad, gtx.Dp(36))
	fillRound(gtx.Ops, u.th.raised, r, rad)
	strokeRound(gtx.Ops, u.th.edge, r, rad, float32(gtx.Metric.PxPerDp))
	u.box(gtx, r, func(gtx C) {
		defer clip.UniformRRect(image.Rectangle{Max: r.Size()}, rad).Push(gtx.Ops).Pop()
		semantic.LabelOp(d.title).Add(gtx.Ops)
		d.measured = d.draw(gtx, w)
	})
}

// overlays draws what floats above the shell. A popover opened from a dialog
// is drawn over it. Whoever closes a panel only clears u.pop or u.dialog: the
// panel that was on screen is kept here until it has left.
func (u *UI) overlays(gtx C) {
	if d := u.lastDialog; d != nil && d != u.dialog {
		d.closing = true
		u.oldDialog = d
	}
	if p := u.lastPop; p != nil && p != u.pop {
		if u.pop != nil && u.pop.id == p.id { // opened again while leaving
			u.pop.in, u.pop.height = p.in, p.height
		} else {
			p.closing = true
			if p.menu {
				p.in.tune(0.35, 0.85)
			} else {
				p.in.tune(0.373, 0.85)
			}
			u.oldPop = p
		}
	}
	u.lastDialog, u.lastPop = u.dialog, u.pop
	if u.oldPop != nil && u.pop != nil && u.oldPop.id == u.pop.id {
		u.pop.in.from(u.oldPop.in.x, u.oldPop.in.v)
		u.pop.height, u.oldPop = u.oldPop.height, nil
	}

	// Panels on their way out take no input. A disabled context cannot ask for
	// frames either, so that is done here.
	quiet := gtx.Disabled()
	if u.oldDialog != nil || u.oldPop != nil {
		gtx.Execute(op.InvalidateCmd{})
	}
	if d := u.oldDialog; d != nil && u.dialog == nil {
		u.drawDialog(quiet, d)
		if !d.in.moving {
			u.oldDialog = nil
		}
	} else {
		u.oldDialog = nil
	}
	if u.dialog != nil {
		u.drawDialog(gtx, u.dialog)
	}
	if p := u.oldPop; p != nil {
		u.drawPopover(quiet, p)
		if !p.in.moving {
			u.oldPop = nil
		}
	}
	if u.pop != nil {
		u.drawPopover(gtx, u.pop)
	}
}
