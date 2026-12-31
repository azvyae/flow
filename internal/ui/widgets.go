package ui

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
)

// ---- shapes ----

func rect(x, y, w, h int) image.Rectangle { return image.Rect(x, y, x+w, y+h) }

func fillRect(ops *op.Ops, c color.NRGBA, r image.Rectangle) {
	paint.FillShape(ops, c, clip.Rect(r).Op())
}

func fillRound(ops *op.Ops, c color.NRGBA, r image.Rectangle, radius int) {
	radius = min(radius, r.Dx()/2, r.Dy()/2)
	paint.FillShape(ops, c, clip.UniformRRect(r, radius).Op(ops))
}

func strokeRound(ops *op.Ops, c color.NRGBA, r image.Rectangle, radius int, width float32) {
	radius = min(radius, r.Dx()/2, r.Dy()/2)
	paint.FillShape(ops, c, clip.Stroke{Path: clip.UniformRRect(r, radius).Path(ops), Width: width}.Op())
}

// shadow is a soft drop shadow made of a few widening layers.
func shadow(gtx C, c color.NRGBA, r image.Rectangle, radius, depth int) {
	const layers = 8
	for i := layers; i > 0; i-- {
		d := depth * i / layers
		o := r.Inset(-d).Add(image.Pt(0, depth/3))
		k := float64(layers-i+1) / layers
		fillRound(gtx.Ops, fade(c, 0.28*k*k), o, radius+d)
	}
}

// ---- text ----

type textOpts struct {
	lines int
	align text.Alignment
}

// textSize lays s out in at most width pixels and returns the drawing and
// its size.
func (u *UI) layoutText(gtx C, width int, s style, c color.NRGBA, str string, o textOpts) (op.CallOp, image.Point) {
	macro := op.Record(gtx.Ops)
	mat := op.Record(gtx.Ops)
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	material := mat.Stop()
	gtx.Constraints.Min = image.Point{}
	if o.align != text.Start {
		gtx.Constraints.Min.X = width
	}
	gtx.Constraints.Max = image.Pt(max(0, width), 1<<16)
	lines := o.lines
	if lines == 0 {
		lines = 1
	}
	l := widget.Label{MaxLines: max(0, lines), Alignment: o.align, LineHeightScale: 1.25}
	d := l.Layout(gtx, u.sh, font.Font{Typeface: typeface, Weight: s.weight}, s.size, str, material)
	return macro.Stop(), d.Size
}

// label draws one line, vertically centred in r, and returns its width.
func (u *UI) label(gtx C, r image.Rectangle, s style, c color.NRGBA, str string) int {
	return u.labelAligned(gtx, r, s, c, str, text.Start)
}

func (u *UI) labelAligned(gtx C, r image.Rectangle, s style, c color.NRGBA, str string, a text.Alignment) int {
	if r.Dx() <= 0 || str == "" {
		return 0
	}
	call, size := u.layoutText(gtx, r.Dx(), s, c, str, textOpts{align: a})
	defer op.Offset(image.Pt(r.Min.X, r.Min.Y+(r.Dy()-size.Y)/2)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return size.X
}

// paragraph draws wrapped text at the top of r and returns its height.
func (u *UI) paragraph(gtx C, r image.Rectangle, s style, c color.NRGBA, str string, a text.Alignment) int {
	call, size := u.layoutText(gtx, r.Dx(), s, c, str, textOpts{lines: -1, align: a})
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return size.Y
}

func (u *UI) textWidth(gtx C, s style, str string) int {
	_, size := u.layoutText(gtx, 1<<16, s, color.NRGBA{}, str, textOpts{})
	return size.X
}

// icon draws an icon of size dp centred in r.
func (u *UI) icon(gtx C, r image.Rectangle, name string, size unit.Dp, c color.NRGBA) {
	px := gtx.Dp(size)
	defer op.Offset(r.Min.Add(image.Pt((r.Dx()-px)/2, (r.Dy()-px)/2))).Push(gtx.Ops).Pop()
	drawIcon(gtx.Ops, name, px, c)
}

// ---- pressing ----

// press is the state of one clickable thing, kept under a name.
type press struct {
	widget.Clickable
	seen     int
	pointer  bool // focus came from a click: no focus ring
	hoverAt  time.Time
	released time.Time
	menuTag  bool
}

// touch is what a pressable looks like in this frame.
type touch struct {
	hover, down, focus bool
	fading             float64 // 1 right after a release, then 0
	clicks             int     // 1 or 2 when clicked in this frame
	menu               bool    // secondary click
}

// clicked reports a click of any count.
func (t touch) clicked() bool { return t.clicks > 0 }

// pressable makes r a button called label (its accessible name) and calls
// draw. The id must be unique in the window.
func (u *UI) pressable(gtx C, id string, r image.Rectangle, label string, enabled bool, draw func(gtx C, t touch)) touch {
	b := u.clicks[id]
	if b == nil {
		b = &press{}
		u.clicks[id] = b
	}
	b.seen = u.frame
	var t touch
	if !enabled {
		gtx = gtx.Disabled()
	}
	for {
		c, ok := b.Update(gtx)
		if !ok {
			break
		}
		t.clicks = max(1, c.NumClicks)
		b.released = gtx.Now
	}
	if b.Pressed() {
		b.pointer = true
	}
	focused := gtx.Focused(&b.Clickable)
	if !focused && !b.Pressed() {
		b.pointer = false
	}
	t.hover, t.down, t.focus = b.Hovered() && enabled, b.Pressed(), focused && !b.pointer
	if d := gtx.Now.Sub(b.released); d < 250*time.Millisecond && !u.reduced {
		t.fading = 1 - d.Seconds()/0.25
		gtx.Execute(op.InvalidateCmd{})
	}
	if t.hover && label != "" {
		if b.hoverAt.IsZero() {
			b.hoverAt = gtx.Now
		}
	} else {
		b.hoverAt = time.Time{}
	}
	u.box(gtx, r, func(gtx C) {
		area := clip.Rect{Max: r.Size()}.Push(gtx.Ops)
		event.Op(gtx.Ops, &b.menuTag)
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &b.menuTag, Kinds: pointer.Press})
			if !ok {
				break
			}
			if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
				t.menu = true
			}
		}
		b.Layout(gtx, func(gtx C) D {
			semantic.Button.Add(gtx.Ops)
			semantic.LabelOp(label).Add(gtx.Ops)
			semantic.EnabledOp(enabled).Add(gtx.Ops)
			draw(gtx, t)
			return D{Size: r.Size()}
		})
		area.Pop()
		if t.focus {
			o := gtx.Dp(2)
			strokeRound(gtx.Ops, u.th.focus, image.Rectangle{Max: r.Size()}.Inset(-o/2), gtx.Dp(radiusS)+o/2, float32(gtx.Dp(3)))
		}
	})
	return t
}

// wash is the fill behind a borderless control: quick on hover, instant on
// press, slow to leave.
func (u *UI) wash(gtx C, t touch, radius int, on bool) {
	c := color.NRGBA{}
	switch {
	case t.down:
		c = u.th.fill3
	case t.hover, on:
		c = u.th.fill2
	}
	if t.fading > 0 && !t.down {
		if k := fade(u.th.fill3, t.fading); k.A > c.A {
			c = k
		}
	}
	if c.A > 0 {
		fillRound(gtx.Ops, c, image.Rectangle{Max: gtx.Constraints.Max}, radius)
	}
}

// iconButton is a borderless toolbar button with a tooltip. on shows a
// toggle that is active.
func (u *UI) iconButton(gtx C, id string, r image.Rectangle, name string, size unit.Dp, tip string, enabled, on bool) bool {
	t := u.pressable(gtx, id, r, tip, enabled, func(gtx C, t touch) {
		u.wash(gtx, t, gtx.Dp(radiusS), false)
		c := u.th.text2
		if on {
			c = u.th.accentText
		}
		if !enabled {
			c = u.th.disabled
		}
		u.icon(gtx, image.Rectangle{Max: gtx.Constraints.Max}, name, size, c)
	})
	u.tip(gtx, id, r, tip)
	return t.clicked()
}

type buttonKind int

const (
	buttonNormal buttonKind = iota
	buttonProminent
	buttonDanger
	buttonPlain // text only, in the accent colour
)

// buttonWidth is the natural width of a push button.
func (u *UI) buttonWidth(gtx C, label, icon string) int {
	w := u.textWidth(gtx, bodyMedium, label) + gtx.Dp(32)
	if icon != "" {
		w += gtx.Dp(20)
	}
	return w
}

// button is a push button in r (28 or 32 dp high).
func (u *UI) button(gtx C, id string, r image.Rectangle, label, icon string, kind buttonKind, enabled bool) bool {
	return u.pressable(gtx, id, r, label, enabled, func(gtx C, t touch) {
		all := image.Rectangle{Max: gtx.Constraints.Max}
		rad := gtx.Dp(radiusS + 1)
		fg := u.th.text
		switch kind {
		case buttonProminent, buttonDanger:
			bg := u.th.accent
			if kind == buttonDanger {
				bg = u.th.danger
			}
			fg = u.th.onAccent
			if kind == buttonDanger && u.th.dark {
				fg = grey(0, .9)
			}
			fillRound(gtx.Ops, bg, all, rad)
			if t.down {
				fillRound(gtx.Ops, grey(0, .18), all, rad)
			} else if t.hover {
				fillRound(gtx.Ops, grey(255, .1), all, rad)
			}
		case buttonPlain:
			fg = u.th.accentText
			u.wash(gtx, t, rad, false)
		default:
			fillRound(gtx.Ops, u.th.control, all, rad)
			u.wash(gtx, t, rad, false)
			strokeRound(gtx.Ops, u.th.controlBorder, all, rad, float32(gtx.Metric.PxPerDp))
		}
		if !enabled {
			fg = fade(fg, .35)
		}
		w := u.textWidth(gtx, bodyMedium, label)
		x := (all.Dx() - w) / 2
		if icon != "" {
			x += gtx.Dp(10)
			u.icon(gtx, rect(x-gtx.Dp(22), 0, gtx.Dp(16), all.Dy()), icon, 14, fg)
		}
		u.label(gtx, rect(max(x, gtx.Dp(4)), 0, all.Dx()-max(x, gtx.Dp(4)), all.Dy()), bodyMedium, fg, label)
	}).clicked()
}

// toggle is a switch, 36x20 dp. It returns the new value and whether it
// changed.
func (u *UI) toggle(gtx C, id string, at image.Point, label string, on, enabled bool) (bool, bool) {
	size := image.Pt(gtx.Dp(36), gtx.Dp(20))
	t := u.pressable(gtx, id, image.Rectangle{Min: at, Max: at.Add(size)}, label, enabled, func(gtx C, t touch) {
		semantic.Switch.Add(gtx.Ops)
		semantic.SelectedOp(on).Add(gtx.Ops)
		target := 0.0
		if on {
			target = 1
		}
		k := u.spring(id, switchSpring).to(gtx, target, u.reduced)
		all := image.Rectangle{Max: size}
		fillRound(gtx.Ops, u.th.fill3, all, size.Y)
		fillRound(gtx.Ops, fade(u.th.accent, k), all, size.Y)
		d := gtx.Dp(2)
		x := d + int(math.Round(k*float64(size.X-size.Y)))
		thumb := rect(x, d, size.Y-2*d, size.Y-2*d)
		fillRound(gtx.Ops, u.th.shadow, thumb.Add(image.Pt(0, gtx.Dp(1))), size.Y)
		fillRound(gtx.Ops, u.th.thumb, thumb, size.Y)
		if !enabled {
			fillRound(gtx.Ops, fade(u.th.raised, .5), all, size.Y)
		}
	})
	return !on, t.clicked()
}

func (u *UI) spring(id string, kind func() spring) *spring {
	s := u.springs[id]
	if s == nil {
		n := kind()
		s = &n
		u.springs[id] = s
	}
	return s
}

// segmented is a row of exclusive choices. It returns the chosen index and
// whether it changed.
func (u *UI) segmented(gtx C, id string, r image.Rectangle, labels []string, sel int) (int, bool) {
	out, changed := sel, false
	u.box(gtx, r, func(gtx C) {
		all := image.Rectangle{Max: r.Size()}
		fillRound(gtx.Ops, u.th.fill2, all, gtx.Dp(radiusS+1))
		w := r.Dx() / len(labels)
		x := u.spring(id, segmentSpring).to(gtx, float64(sel), u.reduced)
		d := gtx.Dp(2)
		knob := rect(int(x*float64(w))+d, d, w-2*d, r.Dy()-2*d)
		if u.th.dark {
			fillRound(gtx.Ops, grey(255, .2), knob, gtx.Dp(radiusS))
		} else {
			fillRound(gtx.Ops, fade(u.th.shadow, .7), knob.Add(image.Pt(0, 1)), gtx.Dp(radiusS))
			fillRound(gtx.Ops, u.th.raised, knob, gtx.Dp(radiusS))
		}
		for i, l := range labels {
			t := u.pressable(gtx, id+"/"+l, rect(i*w, 0, w, r.Dy()), l, true, func(gtx C, t touch) {
				semantic.RadioButton.Add(gtx.Ops)
				semantic.SelectedOp(i == sel).Add(gtx.Ops)
				c, s := u.th.text2, body
				if i == sel {
					c, s = u.th.text, bodyMedium
				}
				u.labelAligned(gtx, image.Rectangle{Max: gtx.Constraints.Max}, s, c, l, text.Middle)
			})
			if t.clicked() && i != sel {
				out, changed = i, true
			}
		}
	})
	return out, changed
}

// ---- sliders ----

type dragger struct {
	gesture.Drag
	value float64
	hover gesture.Hover
}

// slider is a thin track with a thumb. While dragging it returns the value
// under the pointer and active; done is true in the frame of the release.
func (u *UI) slider(gtx C, id string, r image.Rectangle, value float64, thumbAlways bool) (v float64, active, done bool) {
	s := u.drags[id]
	if s == nil {
		s = &dragger{}
		u.drags[id] = s
	}
	was := s.Dragging() || s.Pressed()
	u.box(gtx, r, func(gtx C) {
		for {
			e, ok := s.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
			if !ok {
				break
			}
			if e.Kind == pointer.Press || e.Kind == pointer.Drag {
				s.value = min(1, max(0, float64(e.Position.X)/float64(r.Dx())))
				was = true
			}
			if e.Kind == pointer.Release {
				done = true
			}
		}
		active = s.Dragging() || s.Pressed()
		hover := s.hover.Update(gtx.Source)
		if active || done {
			value = s.value
		}
		area := clip.Rect{Max: r.Size()}.Push(gtx.Ops)
		s.Add(gtx.Ops)
		s.hover.Add(gtx.Ops)
		area.Pop()
		h := gtx.Dp(4)
		if hover || active {
			h = gtx.Dp(5)
		}
		y := (r.Dy() - h) / 2
		fillRound(gtx.Ops, u.th.track, rect(0, y, r.Dx(), h), h)
		x := int(value * float64(r.Dx()))
		if x > 0 {
			fillRound(gtx.Ops, u.th.trackFill, rect(0, y, max(x, h), h), h)
		}
		if thumbAlways || hover || active {
			d := gtx.Dp(14)
			o := rect(min(max(x-d/2, 0), r.Dx()-d), (r.Dy()-d)/2, d, d)
			fillRound(gtx.Ops, fade(u.th.shadow, 1.2), o.Inset(-1).Add(image.Pt(0, 1)), d)
			fillRound(gtx.Ops, u.th.thumb, o, d)
			strokeRound(gtx.Ops, u.th.separatorStrong, o, d, float32(gtx.Metric.PxPerDp))
		}
	})
	return value, active, done && was
}

// ---- scrolling ----

type scroller struct {
	gesture.Scroll
	bar   dragger
	off   float64
	shown time.Time // last movement, for the overlay scroll bar
	grab  float64
}

// scroll clips r and lets its content, height pixels tall, move. draw gets
// the offset to subtract from content coordinates.
func (u *UI) scroll(gtx C, id string, r image.Rectangle, height int, draw func(gtx C, off int)) {
	s := u.scrolls[id]
	if s == nil {
		s = &scroller{}
		u.scrolls[id] = s
	}
	limit := float64(max(0, height-r.Dy()))
	u.clipped(gtx, r, func(gtx C) {
		o := int(s.off)
		d := s.Update(gtx.Metric, gtx.Source, gtx.Now, gesture.Vertical, pointer.ScrollRange{}, pointer.ScrollRange{Min: -o, Max: int(limit) - o})
		if d != 0 {
			s.off += float64(d)
			s.shown = gtx.Now
		}
		bw := gtx.Dp(12)
		barH := 0
		if limit > 0 {
			barH = max(gtx.Dp(28), r.Dy()*r.Dy()/height)
		}
		for {
			e, ok := s.bar.Update(gtx.Metric, gtx.Source, gesture.Vertical)
			if !ok {
				break
			}
			top := s.off / max(limit, 1) * float64(r.Dy()-barH)
			switch e.Kind {
			case pointer.Press:
				s.grab = float64(e.Position.Y) - top
				if s.grab < 0 || s.grab > float64(barH) {
					s.grab = float64(barH) / 2
				}
			case pointer.Drag:
				s.off = (float64(e.Position.Y) - s.grab) / max(1, float64(r.Dy()-barH)) * limit
				s.shown = gtx.Now
			}
		}
		s.off = min(limit, max(0, s.off))
		s.Add(gtx.Ops)
		draw(gtx, int(s.off))

		if barH == 0 {
			return
		}
		u.box(gtx, rect(r.Dx()-bw, 0, bw, r.Dy()), func(gtx C) {
			area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
			s.bar.Add(gtx.Ops)
			s.bar.hover.Add(gtx.Ops)
			area.Pop()
			hover := s.bar.hover.Update(gtx.Source)
			k := 1 - (gtx.Now.Sub(s.shown).Seconds()-0.9)/0.3
			if hover || s.bar.Dragging() {
				k = 1
				s.shown = gtx.Now
			}
			if k <= 0 {
				return
			}
			if k >= 1 {
				gtx.Execute(op.InvalidateCmd{At: s.shown.Add(910 * time.Millisecond)})
			} else {
				gtx.Execute(op.InvalidateCmd{})
			}
			w := gtx.Dp(6)
			y := int(s.off / limit * float64(r.Dy()-barH))
			fillRound(gtx.Ops, fade(u.th.text3, min(1, k)*.8), rect(bw-w-gtx.Dp(3), y+gtx.Dp(2), w, barH-gtx.Dp(4)), w)
		})
	})
}

// ---- text fields ----

// field is a one-line text field with an optional leading icon.
func (u *UI) field(gtx C, r image.Rectangle, e *widget.Editor, hint, icon string) {
	e.SingleLine = true
	u.editors[e] = struct{}{}
	u.box(gtx, r, func(gtx C) {
		all := image.Rectangle{Max: r.Size()}
		rad := gtx.Dp(radiusS + 1)
		if gtx.Focused(e) {
			strokeRound(gtx.Ops, u.th.focus, all.Inset(-gtx.Dp(1)), rad+gtx.Dp(1), float32(gtx.Dp(3)))
		}
		fillRound(gtx.Ops, u.th.fill2, all, rad)
		x := gtx.Dp(8)
		if icon != "" {
			u.icon(gtx, rect(x, 0, gtx.Dp(16), r.Dy()), icon, 15, u.th.text2)
			x += gtx.Dp(21)
		}
		inner := rect(x, 0, r.Dx()-x-gtx.Dp(8), r.Dy())
		if e.Text() == "" {
			u.label(gtx, inner, body, u.th.text3, hint)
		}
		u.clipped(gtx, inner, func(gtx C) {
			col := func(c color.NRGBA) op.CallOp {
				m := op.Record(gtx.Ops)
				paint.ColorOp{Color: c}.Add(gtx.Ops)
				return m.Stop()
			}
			txt, sel := col(u.th.text), col(u.th.accentSoft)
			gtx.Constraints.Min.Y = 0
			m := op.Record(gtx.Ops)
			semantic.LabelOp(hint).Add(gtx.Ops)
			d := e.Layout(gtx, u.sh, font.Font{Typeface: typeface}, body.size, txt, sel)
			call := m.Stop()
			defer op.Offset(image.Pt(0, (inner.Dy()-d.Size.Y)/2)).Push(gtx.Ops).Pop()
			call.Add(gtx.Ops)
		})
	})
}

// ---- tooltips ----

type tooltip struct {
	text   string
	anchor image.Rectangle
}

// tip shows a tooltip under r after the pointer rested on the control.
func (u *UI) tip(gtx C, id string, r image.Rectangle, str string) {
	b := u.clicks[id]
	if b == nil || b.hoverAt.IsZero() || b.Pressed() || str == "" {
		return
	}
	due := b.hoverAt.Add(600 * time.Millisecond)
	if gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	u.tooltip = &tooltip{str, r.Add(u.org)}
}

func (u *UI) drawTip(gtx C) {
	t := u.tooltip
	u.tooltip = nil
	if t == nil || u.pop != nil {
		return
	}
	call, size := u.layoutText(gtx, gtx.Dp(320), caption, grey(255, .95), t.text, textOpts{})
	pad := image.Pt(gtx.Dp(8), gtx.Dp(4))
	r := image.Rectangle{Max: size.Add(pad.Mul(2))}
	x := t.anchor.Min.X + (t.anchor.Dx()-r.Dx())/2
	x = min(max(x, gtx.Dp(6)), u.size.X-r.Dx()-gtx.Dp(6))
	r = r.Add(image.Pt(x, t.anchor.Max.Y+gtx.Dp(6)))
	fillRound(gtx.Ops, grey(0x30, .96), r, gtx.Dp(radiusS))
	defer op.Offset(r.Min.Add(pad)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// scaled draws f scaled by k around a point.
func scaled(ops *op.Ops, around image.Point, k float32) op.TransformStack {
	p := f32.Pt(float32(around.X), float32(around.Y))
	return op.Affine(f32.AffineId().Scale(p, f32.Pt(k, k))).Push(ops)
}
