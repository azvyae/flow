package main

import (
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// What sits behind the page. The interface reads it from the "backdrop" flag.
const (
	backdropGlass = "glass" // macOS: Liquid Glass, or the sidebar material before macOS 26
	backdropMica  = "mica"  // Windows 11 22H2 and later
	backdropSolid = "solid" // Linux and older Windows: a plain colour
)

// backdropKind says which backdrop this system gets.
func backdropKind() string {
	switch {
	case runtime.GOOS == "darwin":
		return backdropGlass
	case micaAvailable():
		return backdropMica
	default:
		return backdropSolid
	}
}

// windowBackground is the colour shown before the page paints. It matches the
// window background of the interface in each appearance, so start-up never
// flashes white.
func windowBackground(dark bool) application.RGBA {
	if dark {
		return application.NewRGB(0x1c, 0x1c, 0x1e)
	}
	return application.NewRGB(0xff, 0xff, 0xff)
}

// windowOptions describes the one main window. The native title bar is hidden
// everywhere; the interface draws the toolbar and marks its drag regions with
// the CSS property `--wails-draggable: drag`.
func windowOptions(state *windowState) application.WebviewWindowOptions {
	options := application.WebviewWindowOptions{
		Name:      "main",
		Title:     appName,
		Width:     state.Width,
		Height:    state.Height,
		MinWidth:  minWidth,
		MinHeight: minHeight,
		URL:       "/",

		// Windows and Linux: no native frame at all. The Wails runtime turns
		// the outer few pixels into resize borders, and Windows keeps the
		// shadow, rounded corners and snapping of a normal window. macOS keeps
		// its frame for the traffic lights (Mac.TitleBar below).
		Frameless: runtime.GOOS != "darwin",

		BackgroundColour: windowBackground(systemPrefersDark()),

		Mac: application.MacWindow{
			// Full-size content under a transparent title bar; the empty
			// toolbar is what insets the traffic lights.
			TitleBar: application.MacTitleBarHiddenInset,
			// Liquid Glass on macOS 26 and later. Wails falls back to an
			// NSVisualEffectView in the Material below on older systems.
			// The page only shows through when the binary is built with
			// -tags private_mac_apis (build/darwin/Taskfile.yml does).
			Backdrop: application.MacBackdropLiquidGlass,
			LiquidGlass: application.MacLiquidGlass{
				Style:    application.LiquidGlassStyleAutomatic,
				Material: application.NSVisualEffectMaterialSidebar,
			},
		},

		Windows: application.WindowsWindow{
			BackdropType: application.Mica,
			// Follows the system, including while Swara runs.
			Theme: application.SystemDefault,
		},
	}

	switch backdropKind() {
	case backdropGlass:
		// The material is the background: a solid colour would cover it.
		options.BackgroundColour = application.NewRGBA(0, 0, 0, 0)
	case backdropMica:
		// Translucent is what makes Wails apply BackdropType. It is left
		// solid on older Windows, where the fallback is a blur of the
		// desktop instead of Mica.
		options.BackgroundType = application.BackgroundTypeTranslucent
	}

	if state.HasPosition {
		options.InitialPosition = application.WindowXY
		options.X, options.Y = state.X, state.Y
	}
	if state.Maximised {
		options.StartState = application.WindowStateMaximised
	}
	return options
}
