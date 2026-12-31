package ui

import (
	"cmp"
	"fmt"
	"image"

	"gioui.org/io/semantic"
	"gioui.org/text"

	"github.com/azvyae/flow/internal/core"
)

func (u *UI) writeOutput(work func() error) {
	if u.outputBusy {
		return
	}
	u.outputBusy = true
	u.run(func() error {
		err := work()
		u.post(func() { u.outputBusy = false })
		return err
	})
}

func (u *UI) openOutput(anchor image.Rectangle) {
	u.openPopover("output", anchor, 340, u.drawOutput)
}

func (u *UI) drawOutput(gtx C, width int) int {
	x := gtx.Dp(14)
	w, y := width-2*x, gtx.Dp(10)
	u.label(gtx, rect(x, y, w, gtx.Dp(26)), title3, u.th.text, "Output")
	y += gtx.Dp(30)
	name := "Follows the system setting"
	for _, d := range u.devices {
		if d.IsDefault {
			name = d.Name
			break
		}
	}
	row := gtx.Dp(46)
	choose := func(id, name, detail, icon string) {
		if u.outputChoice(gtx, "output/device/"+id, rect(x, y, w, row), name, detail, icon, u.settings.OutputDeviceID == id) {
			u.writeOutput(func() error { return u.b.Output.SetDevice(id) })
		}
		y += row
	}
	choose("", "System Default", name, "speaker-hifi")
	for _, d := range u.devices {
		if d.ID != "" {
			icon := deviceIcon(d.Kind)
			if d.Kind == "bluetooth" {
				icon = "bluetooth"
			}
			if d.Kind == "virtual" {
				icon = "waveform"
			}
			choose(d.ID, d.Name, cmp.Or(describeDevice(d), "Unknown device"), icon)
		}
	}
	y = u.bluetoothControls(gtx, "output", x, y, w, u.selectedOutput())
	y += gtx.Dp(8)
	fillRect(gtx.Ops, u.th.separator, rect(x, y, w, gtx.Dp(1)))
	y += gtx.Dp(8)
	u.label(gtx, rect(x, y, w-gtx.Dp(48), gtx.Dp(24)), headline, u.th.text, "Exclusive Mode")
	if on, changed := u.toggle(gtx, "output/exclusive", image.Pt(x+w-gtx.Dp(38), y+gtx.Dp(3)), "Exclusive Mode", u.settings.Exclusive, !u.outputBusy); changed {
		u.changeSettings(func(s *core.Settings) { s.Exclusive = on })
	}
	y += gtx.Dp(26)
	y += u.paragraph(gtx, rect(x, y, w, 0), callout, u.th.text2, exclusiveHelp, text.Start)
	y += gtx.Dp(12)
	if u.button(gtx, "output/sound", rect(x, y, w, gtx.Dp(28)), "Equalizer and Crossfade…", "sliders-horizontal", buttonNormal, true) {
		u.openSettings("sound")
	}
	return y + gtx.Dp(42)
}

// selectedOutput follows the preference even while playback is switching devices.
func (u *UI) selectedOutput() core.OutputDevice {
	for _, d := range u.devices {
		if (u.settings.OutputDeviceID != "" && d.ID == u.settings.OutputDeviceID) || (u.settings.OutputDeviceID == "" && d.IsDefault) {
			return d
		}
	}
	return core.OutputDevice{}
}

func (u *UI) outputChoice(gtx C, id string, r image.Rectangle, name, detail, icon string, selected bool) bool {
	t := u.pressable(gtx, id, r, join(", ", name, detail), !u.outputBusy, func(gtx C, t touch) {
		semantic.SelectedOp(selected).Add(gtx.Ops)
		u.wash(gtx, t, gtx.Dp(radiusS), false)
		x := gtx.Dp(10)
		if icon != "" {
			u.icon(gtx, rect(x, 0, gtx.Dp(18), r.Dy()), icon, 17, u.th.text2)
			x += gtx.Dp(28)
		}
		w := r.Dx() - x - gtx.Dp(32)
		if detail == "" {
			u.label(gtx, rect(x, 0, w, r.Dy()), body, u.th.text, name)
		} else {
			u.label(gtx, rect(x, gtx.Dp(2), w, r.Dy()/2), headline, u.th.text, name)
			u.label(gtx, rect(x, r.Dy()/2, w, r.Dy()/2), callout, u.th.text2, detail)
		}
		if selected {
			u.icon(gtx, rect(r.Dx()-gtx.Dp(27), 0, gtx.Dp(17), r.Dy()), "check", 14, u.th.accentText)
		}
	})
	if u.textWidth(gtx, headline, name) > r.Dx()-gtx.Dp(74) || u.textWidth(gtx, callout, detail) > r.Dx()-gtx.Dp(74) {
		u.tip(gtx, id, r, join(" · ", name, detail))
	}
	return t.clicked()
}

func (u *UI) bluetoothControls(gtx C, id string, x, y, w int, d core.OutputDevice) int {
	bt := d.Bluetooth
	if d.Kind != "bluetooth" {
		return y
	}
	y += gtx.Dp(8)
	fillRect(gtx.Ops, u.th.separator, rect(x, y, w, gtx.Dp(1)))
	y += gtx.Dp(8)
	head := func(label string) {
		u.label(gtx, rect(x, y, w, gtx.Dp(26)), title3, u.th.text, label)
		y += gtx.Dp(26)
	}
	head("Bluetooth Codec")
	if bt != nil && bt.CanSwitch && len(bt.Available) > 0 {
		for _, c := range bt.Available {
			rate := ""
			h := gtx.Dp(30)
			if c.BitrateKbps > 0 {
				rate = fmt.Sprintf("Up to %d kbps", c.BitrateKbps)
				h = gtx.Dp(42)
			}
			if u.outputChoice(gtx, id+"/codec/"+c.ID, rect(x, y, w, h), c.Label, rate, "", bt.Codec == c.ID) {
				u.writeOutput(func() error { return u.b.Output.SetBluetoothCodec(d.ID, c.ID) })
			}
			y += h
		}
	} else {
		name := "Unknown"
		if bt != nil {
			name = cmp.Or(bt.CodecLabel, name)
		}
		u.label(gtx, rect(x, y, w, gtx.Dp(22)), headline, u.th.text, name)
		y += gtx.Dp(24)
		y += u.paragraph(gtx, rect(x, y, w, 0), callout, u.th.text2, "This system chooses the Bluetooth codec itself.", text.Start)
	}
	if bt != nil && bt.Codec == "ldac" && bt.CanSetLdacQuality {
		y += gtx.Dp(4)
		head("LDAC Quality")
		for _, q := range []struct{ id, name string }{
			{"auto", "Automatic"}, {"hq", "Best sound (990 kbps)"},
			{"sq", "Balanced (660 kbps)"}, {"mq", "Best connection (330 kbps)"},
		} {
			if u.outputChoice(gtx, id+"/ldac/"+q.id, rect(x, y, w, gtx.Dp(28)), q.name, "", "", q.id == bt.LdacQuality) {
				u.writeOutput(func() error { return u.b.Output.SetLdacQuality(d.ID, q.id) })
			}
			y += gtx.Dp(28)
		}
	} else if bt != nil && bt.Codec == "ldac" {
		y += gtx.Dp(6)
		y += u.paragraph(gtx, rect(x, y, w, 0), callout, u.th.text2, "This system chooses the LDAC quality itself.", text.Start)
	}
	return y
}
