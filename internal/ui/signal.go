package ui

import (
	"cmp"
	"fmt"
	"image"

	"gioui.org/text"

	"github.com/azvyae/flow/internal/core"
)

func (u *UI) openSignal(anchor image.Rectangle) {
	u.openPopover("signal", anchor, 360, u.drawSignal)
}

func (u *UI) drawSignal(gtx C, width int) int {
	x, y := gtx.Dp(14), gtx.Dp(10)
	w := width - 2*x
	u.label(gtx, rect(x, y, w, gtx.Dp(28)), title3, u.th.text, "Signal Path")
	y += gtx.Dp(34)
	p := u.state.SignalPath
	if p.Quality == "" {
		y += u.paragraph(gtx, rect(x, y, w, 0), body, u.th.text2, "Nothing is playing. Start a track to see how its audio reaches the device.", text.Start)
		return y + gtx.Dp(16)
	}
	icon, name, c := "warning-circle", "Not bit-perfect", u.th.caution
	why := "Flow cannot confirm that the samples reach the device unchanged."
	switch {
	case p.BitPerfect:
		icon, name, c = "check-circle-fill", "Bit-perfect", u.th.positive
		why = "The samples reach the device exactly as they are in the source."
	case len(p.Reasons) == 1:
		why = "The audio is changed in one place on the way."
	case len(p.Reasons) > 1:
		why = "The audio can change along the way for these reasons."
	}
	_, size := u.layoutText(gtx, w-gtx.Dp(48), callout, u.th.text2, why, textOpts{lines: -1})
	h := gtx.Dp(44) + size.Y
	fillRound(gtx.Ops, fade(c, .12), rect(x, y, w, h), gtx.Dp(radiusM))
	u.icon(gtx, rect(x+gtx.Dp(10), y+gtx.Dp(9), gtx.Dp(18), gtx.Dp(24)), icon, 18, c)
	u.label(gtx, rect(x+gtx.Dp(36), y+gtx.Dp(8), w-gtx.Dp(48), gtx.Dp(24)), headline, c, name)
	u.paragraph(gtx, rect(x+gtx.Dp(36), y+gtx.Dp(33), w-gtx.Dp(48), 0), callout, u.th.text2, why, text.Start)
	y += h + gtx.Dp(14)
	for _, step := range []struct{ stage, title, value, icon string }{
		{"source", "Source", describeFormat(p.Source), "music-note"},
		{"output", "Sent to device", describeOutput(p), "waveform"},
		{"device", cmp.Or(p.Device.Name, "Output device"), describeDevice(p.Device), deviceIcon(p.Device.Kind)},
	} {
		start := y
		u.label(gtx, rect(x+gtx.Dp(30), y, w-gtx.Dp(30), gtx.Dp(22)), headline, u.th.text, step.title)
		u.tip(gtx, "signal/"+step.stage, rect(x+gtx.Dp(30), y, w-gtx.Dp(30), gtx.Dp(22)), step.title)
		u.icon(gtx, rect(x, y, gtx.Dp(20), gtx.Dp(22)), step.icon, 16, u.th.text2)
		y += gtx.Dp(23)
		if step.value != "" {
			y += u.paragraph(gtx, rect(x+gtx.Dp(30), y, w-gtx.Dp(30), 0), callout, u.th.text2, step.value, text.Start) + gtx.Dp(2)
		}
		for _, reason := range p.Reasons {
			if reasonStage(reason) == step.stage {
				y += u.paragraph(gtx, rect(x+gtx.Dp(30), y, w-gtx.Dp(30), 0), callout, u.th.caution, reasonText(reason, p), text.Start) + gtx.Dp(3)
			}
		}
		y += gtx.Dp(10)
		if step.stage != "device" {
			fillRect(gtx.Ops, u.th.separatorStrong, rect(x+gtx.Dp(10), start+gtx.Dp(24), gtx.Dp(1), y-start-gtx.Dp(27)))
		}
	}
	d := p.Device
	if latest := u.selectedOutput(); latest.ID == d.ID && latest.Bluetooth != nil {
		d.Bluetooth = latest.Bluetooth
	}
	return u.bluetoothControls(gtx, "signal", x, y, w, d) + gtx.Dp(12)
}

func formatChannels(channels int) string {
	switch channels {
	case 0:
		return ""
	case 1:
		return "Mono"
	case 2:
		return "Stereo"
	default:
		return fmt.Sprintf("%d channels", channels)
	}
}

func describeFormat(f *core.AudioFormat) string {
	if f == nil {
		return "Unknown format"
	}
	codec := codecName(f.Codec)
	if f.Codec == "spotify" {
		codec = join(" · ", join(" ", "Spotify", tierNames[f.Tier]), tierRates[f.Tier])
	}
	rate := ""
	if f.BitrateKbps > 0 {
		rate = thousands(f.BitrateKbps) + " kbps"
	}
	return cmp.Or(join(" · ", codec, resolution(f.SampleRate, f.BitDepth), formatChannels(f.Channels), rate), "Unknown format")
}

func describeOutput(p core.SignalPath) string {
	if viaSpotifyApp(p) {
		return "Handled by the Spotify app"
	}
	out := p.Output
	if out.SampleRate <= 0 && out.BitDepth <= 0 {
		return "Unknown format"
	}
	mode := "Shared"
	if out.Exclusive {
		mode = "Exclusive"
	}
	return join(" · ", resolution(out.SampleRate, out.BitDepth), formatChannels(out.Channels), mode)
}

func describeDevice(d core.OutputDevice) string {
	kind := map[string]string{
		"builtin": "Built-in", "headphones": "Headphones", "usb": "USB",
		"hdmi": "HDMI", "bluetooth": "Bluetooth", "network": "Network", "virtual": "Virtual",
	}[d.Kind]
	var rate int
	for _, hz := range d.SampleRates {
		rate = max(rate, hz)
	}
	limit := resolution(rate, d.MaxBitDepth)
	if limit != "" {
		limit = "up to " + limit
	}
	return join(" · ", kind, limit)
}

func reasonText(reason string, p core.SignalPath) string {
	switch reason {
	case "resampled":
		if p.Source != nil && p.Source.SampleRate > 0 && p.Output.SampleRate > 0 && p.Source.SampleRate != p.Output.SampleRate {
			return fmt.Sprintf("Converted from %s kHz to %s kHz, a rate this device accepts.", khz(p.Source.SampleRate), khz(p.Output.SampleRate))
		}
		return "The sample rate is converted to one this device accepts."
	case "volume":
		return "The volume in Flow is below 100%, so the samples are scaled."
	case "shared":
		return "The device is shared with other apps, so the system mixer may change the audio."
	case "normalization":
		return "Loudness normalization changes the level of the audio."
	case "bluetooth":
		if bt := p.Device.Bluetooth; bt != nil && bt.CodecLabel != "" {
			return "Bluetooth compresses the audio again with " + bt.CodecLabel + "."
		}
		return "Bluetooth compresses the audio again."
	case "lossy_source":
		if p.Source != nil && p.Source.Codec != "" && p.Source.Codec != "spotify" {
			return "The source uses " + codecName(p.Source.Codec) + ", a lossy format that removes some audio detail."
		}
		if p.Source != nil && p.Source.Tier == "high" {
			return "Spotify currently limits Soloist to 160 kbps. For better sound, choose the Spotify app as the player in Spotify Setup."
		}
		return "The source is a lossy stream. Some audio detail was removed before it reached Flow."
	default:
		if viaSpotifyApp(p) {
			return "Quality and output are chosen in the Spotify app, under Settings > Audio quality. Flow cannot see them."
		}
		return "The system does not report how it handles the audio."
	}
}

func reasonStage(reason string) string {
	switch reason {
	case "lossy_source":
		return "source"
	case "resampled", "volume", "normalization":
		return "output"
	default:
		return "device"
	}
}
