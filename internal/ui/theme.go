// Package ui is Flow's interface, drawn with Gio after Apple's Human
// Interface Guidelines. All drawing and all state in UI belong to the window
// goroutine; work that may block goes through UI.run.
package ui

import (
	"image/color"
	"runtime"

	"gioui.org/font"
	"gioui.org/text"
	"gioui.org/unit"
)

func rgba(r, g, b uint8, a float64) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: uint8(a*255 + 0.5)}
}
func grey(v uint8, a float64) color.NRGBA { return rgba(v, v, v, a) }

func fade(c color.NRGBA, k float64) color.NRGBA {
	c.A = uint8(float64(c.A)*min(1, max(0, k)) + 0.5)
	return c
}

// palette names colours by their job. Text tiers meet 4.5:1 on every surface.
type palette struct {
	dark                                         bool
	bg, sidebar, raised, scrim                   color.NRGBA
	text, text2, text3, disabled                 color.NRGBA
	separator, separatorStrong                   color.NRGBA
	fill, fill2, fill3, stripe                   color.NRGBA
	control, controlBorder, track, trackFill     color.NRGBA
	thumb, accent, accentText, onAccent          color.NRGBA
	accentSoft, focus, positive, caution, danger color.NRGBA
	dangerSoft, shadow, edge                     color.NRGBA
}

var light = palette{
	bg: grey(255, 1), sidebar: rgba(0xf2, 0xf2, 0xf0, 1), raised: grey(255, 1), scrim: grey(0, .2),
	text: grey(0, .88), text2: grey(0, .62), text3: grey(0, .55), disabled: grey(0, .3),
	separator: grey(0, .1), separatorStrong: grey(0, .18),
	fill: grey(0, .05), fill2: grey(0, .08), fill3: grey(0, .13), stripe: grey(0, .025),
	control: grey(255, 1), controlBorder: grey(0, .14), track: grey(0, .14), trackFill: grey(0, .62),
	thumb: grey(255, 1), accent: rgba(0, 0x6a, 0xe0, 1), accentText: rgba(0, 0x5b, 0xc2, 1), onAccent: grey(255, 1),
	accentSoft: rgba(0, 0x6a, 0xe0, .12), focus: rgba(0, 0x7a, 0xff, .6),
	positive: rgba(0x0f, 0x76, 0x6e, 1), caution: rgba(0x8a, 0x5a, 0, 1), danger: rgba(0xb3, 0x26, 0x1e, 1),
	dangerSoft: rgba(0xb3, 0x26, 0x1e, .1), shadow: grey(0, .16), edge: grey(0, .14),
}

var dark = palette{
	dark: true,
	bg:   grey(0x1e, 1), sidebar: grey(0x26, 1), raised: rgba(0x2c, 0x2c, 0x2e, 1), scrim: grey(0, .48),
	text: grey(255, .92), text2: grey(255, .66), text3: grey(255, .55), disabled: grey(255, .3),
	separator: grey(255, .1), separatorStrong: grey(255, .2),
	fill: grey(255, .06), fill2: grey(255, .1), fill3: grey(255, .16), stripe: grey(255, .03),
	control: grey(255, .08), controlBorder: grey(255, .12), track: grey(255, .18), trackFill: grey(255, .7),
	thumb: grey(0xe6, 1), accent: rgba(0x0a, 0x6c, 0xdf, 1), accentText: rgba(0x6a, 0xae, 0xff, 1), onAccent: grey(255, 1),
	accentSoft: rgba(0x40, 0x9c, 0xff, .2), focus: rgba(0x40, 0x9c, 0xff, .75),
	positive: rgba(0x5f, 0xcf, 0xc0, 1), caution: rgba(0xe5, 0xb4, 0x54, 1), danger: rgba(0xff, 0x8a, 0x80, 1),
	dangerSoft: rgba(0xff, 0x8a, 0x80, .14), shadow: grey(0, .5), edge: grey(255, .16),
}

// Layout constants in dp, on a 4 dp grid.
const (
	sidebarWidth  unit.Dp = 232
	toolbarHeight unit.Dp = 52
	scrubHeight   unit.Dp = 22
	queueWidth    unit.Dp = 320
	contentPad    unit.Dp = 24
	controlSize   unit.Dp = 28
	rowHeight     unit.Dp = 32
	rowTall       unit.Dp = 48

	radiusS unit.Dp = 6
	radiusM unit.Dp = 8
	radiusL unit.Dp = 12
)

// style is one of the macOS text styles (HIG, Typography).
type style struct {
	size   unit.Sp
	weight font.Weight
}

// Windows and Linux set body text one pixel larger than the Mac does.
var bump = func() unit.Sp {
	if runtime.GOOS == "darwin" {
		return 0
	}
	return 1
}()

var (
	largeTitle = style{26, font.Bold}
	title1     = style{22, font.Bold}
	title2     = style{17, font.SemiBold}
	title3     = style{15, font.SemiBold}
	headline   = style{13 + bump, font.SemiBold}
	body       = style{13 + bump, font.Normal}
	bodyMedium = style{13 + bump, font.Medium}
	callout    = style{12 + bump, font.Normal}
	caption    = style{11 + bump, font.Normal}
	captionB   = style{11 + bump, font.SemiBold}
)

// typeface is the system's own interface font, first match wins.
var typeface = func() font.Typeface {
	switch runtime.GOOS {
	case "darwin":
		return ".AppleSystemUIFont, SF Pro Text, SF Pro, .SF NS, Helvetica Neue, sans-serif"
	case "windows":
		return "Segoe UI Variable Text, Segoe UI Variable, Segoe UI, sans-serif"
	}
	return "Adwaita Sans, Ubuntu Sans, Ubuntu, Noto Sans, Cantarell, sans-serif"
}()

func newShaper() *text.Shaper { return text.NewShaper() }
