package ui

import (
	"cmp"
	"fmt"
	"image"
	"math"
	"slices"

	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"

	"github.com/azvyae/flow/internal/audio/eq"
	"github.com/azvyae/flow/internal/core"
)

// soundState is what the controls show while the settings catch up: a drag
// changes the sound many times a second, and saving takes a moment.
type soundState struct {
	ahead     bool // the values here are newer than the settings
	saving    bool
	eq        core.Equalizer
	crossfade int
}

func (u *UI) soundNow() (core.Equalizer, int) {
	if u.sound.ahead || u.sound.saving {
		return u.sound.eq, u.sound.crossfade
	}
	return u.settings.Equalizer, u.settings.CrossfadeSeconds
}

// setSound applies new values. While one change is being saved, only the
// newest of those that follow is kept.
func (u *UI) setSound(e core.Equalizer, crossfade int) {
	u.sound.eq, u.sound.crossfade, u.sound.ahead = e, crossfade, true
	u.saveSound()
}

func (u *UI) saveSound() {
	if u.sound.saving || !u.sound.ahead {
		return
	}
	u.sound.saving, u.sound.ahead = true, false
	e, crossfade := u.sound.eq, u.sound.crossfade
	u.run(func() error {
		next := u.b.Settings.Get()
		next.Equalizer, next.CrossfadeSeconds = e, crossfade
		current, err := u.b.Settings.Update(next)
		u.post(func() {
			u.settings = current
			u.sound.saving = false
			u.saveSound()
		})
		return err
	})
}

func (u *UI) settingsSound(gtx C) {
	w := gtx.Constraints.Max.X
	e, crossfade := u.soundNow()

	help := "For local music, and for Spotify too."
	if u.b.Info.OS != "linux" {
		help = "For local music. On this system, Spotify’s player cannot be changed."
	} else if u.settings.Exclusive {
		help = "For local music. In Exclusive Mode, Spotify plays unchanged."
	}
	if on, changed := u.toggle(gtx, "sound/eq", image.Pt(w-gtx.Dp(36), gtx.Dp(9)), "Equalizer", e.On, true); changed {
		e.On = on
		u.setSound(e, crossfade)
	}
	pw := gtx.Dp(168)
	pr := rect(w-gtx.Dp(36)-gtx.Dp(14)-pw, gtx.Dp(6), pw, gtx.Dp(28))
	if u.button(gtx, "sound/preset", pr, cmp.Or(e.Preset, "Custom"), "caret-down", buttonNormal, e.On) {
		var items []menuItem
		for _, p := range eq.Presets() {
			items = append(items, menuItem{label: p.Name, checked: p.Name == e.Preset, do: func() {
				e, crossfade := u.soundNow()
				e.Preset, e.Gains = p.Name, p.Gains
				u.setSound(e, crossfade)
			}})
		}
		u.menuAt("sound/presets", pr, items)
	}
	y := u.settingRow(gtx, 0, w, pw+gtx.Dp(50), "Equalizer", help)

	h := gtx.Constraints.Max.Y - y - gtx.Dp(76)
	if next, changed := u.eqCurve(gtx, rect(0, y+gtx.Dp(6), w, h), e); changed {
		u.setSound(next, crossfade)
	}
	y += h + gtx.Dp(12)
	fillRect(gtx.Ops, u.th.separator, rect(0, y, w, gtx.Dp(1)))
	y += gtx.Dp(6)

	sw, vw := gtx.Dp(180), gtx.Dp(38)
	v, active, done := u.slider(gtx, "sound/crossfade", rect(w-vw-sw, y+gtx.Dp(7), sw, gtx.Dp(24)), float64(crossfade)/core.MaxCrossfade, true)
	if seconds := int(math.Round(v * core.MaxCrossfade)); (active || done) && seconds != crossfade {
		crossfade = seconds
		u.setSound(e, crossfade)
	}
	value := "Off"
	if crossfade > 0 {
		value = fmt.Sprintf("%d s", crossfade)
	}
	u.labelAligned(gtx, rect(w-vw, y+gtx.Dp(7), vw, gtx.Dp(24)), body, u.th.text2, value, text.End)
	u.label(gtx, rect(0, y+gtx.Dp(7), w-vw-sw-gtx.Dp(16), gtx.Dp(23)), headline, u.th.text, "Crossfade")
	u.paragraph(gtx, rect(0, y+gtx.Dp(31), w-vw-sw-gtx.Dp(16), 0), callout, u.th.text2,
		"Blends local songs into each other. Spotify does not let other apps mix its songs.", text.Start)
}

func bandName(hz float64) string {
	if hz >= 1000 {
		return khz(int(hz)) + " kHz"
	}
	return fmt.Sprintf("%.0f Hz", hz)
}

// eqCurve draws one handle per band on a curve. A handle moves up and down
// and rests at 0 dB when it is close.
func (u *UI) eqCurve(gtx C, r image.Rectangle, e core.Equalizer) (core.Equalizer, bool) {
	changed := false
	u.box(gtx, r, func(gtx C) {
		w, h := r.Dx(), r.Dy()
		left, foot, head := gtx.Dp(40), gtx.Dp(22), gtx.Dp(20)
		plot := image.Rect(left, head, w, h-foot)
		column := plot.Dx() / len(e.Gains)
		yOf := func(gain float64) int {
			return plot.Min.Y + int(math.Round((core.MaxEqualizerGain-gain)/(2*core.MaxEqualizerGain)*float64(plot.Dy())))
		}
		for _, db := range []float64{core.MaxEqualizerGain, 0, -core.MaxEqualizerGain} {
			c := u.th.separator
			if db == 0 {
				c = u.th.separatorStrong
			}
			fillRect(gtx.Ops, c, rect(left, yOf(db), plot.Dx(), max(1, gtx.Dp(1))))
			u.labelAligned(gtx, rect(0, yOf(db)-gtx.Dp(9), left-gtx.Dp(10), gtx.Dp(18)), caption, u.th.text3, signed(db), text.End)
		}
		for i := range e.Gains {
			id := fmt.Sprintf("sound/band/%d", i)
			s := u.drags[id]
			if s == nil {
				s = &dragger{}
				u.drags[id] = s
			}
			hit := rect(left+i*column, 0, column, h)
			u.box(gtx, hit, func(gtx C) {
				if !e.On {
					gtx = gtx.Disabled()
				}
				for {
					ev, ok := s.Update(gtx.Metric, gtx.Source, gesture.Vertical)
					if !ok {
						break
					}
					if ev.Kind != pointer.Press && ev.Kind != pointer.Drag {
						continue
					}
					gain := core.MaxEqualizerGain - (float64(ev.Position.Y)-float64(plot.Min.Y))/float64(plot.Dy())*2*core.MaxEqualizerGain
					gain = math.Round(min(core.MaxEqualizerGain, max(-core.MaxEqualizerGain, gain))*2) / 2
					if math.Abs(gain) < .75 {
						gain = 0
					}
					if gain != e.Gains[i] {
						e.Gains[i], changed = gain, true
					}
				}
				s.hover.Update(gtx.Source)
				defer clip.Rect{Max: hit.Size()}.Push(gtx.Ops).Pop()
				semantic.LabelOp(fmt.Sprintf("%s, %s dB", bandName(core.EqualizerBands[i]), signed(e.Gains[i]))).Add(gtx.Ops)
				s.Add(gtx.Ops)
				s.hover.Add(gtx.Ops)
			})
		}
		if changed {
			e.Preset = ""
			if i := slices.IndexFunc(eq.Presets(), func(p eq.Preset) bool { return p.Gains == e.Gains }); i >= 0 {
				e.Preset = eq.Presets()[i].Name
			}
		}

		line, wash := u.th.accent, u.th.accentSoft
		if !e.On {
			line, wash = u.th.disabled, fade(u.th.disabled, .12)
		}
		at := func(i int) f32.Point {
			return f32.Pt(float32(left+i*column+column/2), float32(yOf(e.Gains[i])))
		}
		trace := func(p *clip.Path) {
			for i := 1; i < len(e.Gains); i++ {
				a, b := at(i-1), at(i)
				mid := (a.X + b.X) / 2
				p.CubeTo(f32.Pt(mid, a.Y), f32.Pt(mid, b.Y), b)
			}
		}
		last := len(e.Gains) - 1
		var area, stroke clip.Path
		area.Begin(gtx.Ops)
		area.MoveTo(f32.Pt(at(0).X, float32(yOf(0))))
		area.LineTo(at(0))
		trace(&area)
		area.LineTo(f32.Pt(at(last).X, float32(yOf(0))))
		area.Close()
		paint.FillShape(gtx.Ops, wash, clip.Outline{Path: area.End()}.Op())
		stroke.Begin(gtx.Ops)
		stroke.MoveTo(at(0))
		trace(&stroke)
		paint.FillShape(gtx.Ops, line, clip.Stroke{Path: stroke.End(), Width: float32(gtx.Dp(2))}.Op())
		for i := range e.Gains {
			p, d := at(i), gtx.Dp(14)
			s := u.drags[fmt.Sprintf("sound/band/%d", i)]
			moving := s.Dragging() || s.Pressed()
			if moving {
				d = gtx.Dp(17)
			}
			o := rect(int(p.X)-d/2, int(p.Y)-d/2, d, d)
			fillRound(gtx.Ops, fade(u.th.shadow, 1.2), o.Inset(-1).Add(image.Pt(0, 1)), d)
			fillRound(gtx.Ops, u.th.thumb, o, d)
			strokeRound(gtx.Ops, line, o, d, float32(gtx.Dp(2)))
			x := left + i*column
			u.labelAligned(gtx, rect(x, h-gtx.Dp(18), column, gtx.Dp(18)), caption, u.th.text2, bandName(core.EqualizerBands[i]), text.Middle)
			if e.On && (e.Gains[i] != 0 || moving) {
				y := o.Min.Y - gtx.Dp(19)
				if e.Gains[i] < 0 {
					y = o.Max.Y + gtx.Dp(2)
				}
				u.labelAligned(gtx, rect(x, y, column, gtx.Dp(17)), captionB, u.th.text, signed(e.Gains[i]), text.Middle)
			}
		}
	})
	return e, changed
}

// signed writes a gain with a real minus sign.
func signed(db float64) string {
	switch {
	case db > 0:
		return fmt.Sprintf("+%g", db)
	case db < 0:
		return fmt.Sprintf("−%g", -db)
	}
	return "0"
}
