# Moving Flow from Wails to Gio: contract for the agents

Flow (formerly Swara) drops Wails and WebKit. The interface is drawn with Gio v0.10.3 (`gioui.org`). App name **Flow**, full title "Flow: Audio Player for Spotify and Local Files", ID `dev.azvya.flow`, module `github.com/azvyae/flow`, repository `github.com/azvyae/flow`, binary `flow`, artefacts `Flow-…`, version 0.2.0. Never put "Spotify" in the app name itself (Spotify's design guidelines); "for Spotify" is allowed.

Everything in `internal/` except `internal/ui` stays as it is and must keep working. The old `frontend/` is the visual and behavioural reference and is deleted at the very end by the orchestrator. Keep following `AGENTS.md` (`scripts/capped` for heavy commands, no git writes, own paths only, no `go mod tidy`, no sudo, no sound, no windows on the user's desktop). `docs/SPEC.md` section 3 (Spotify rules) still binds.

## Behaviour that changed

- **Closing the window minimises to the tray by default.** Music goes on. Settings > General has "Keep playing in the tray when the window closes" (`core.Settings.CloseToTray`, default true). When off, or when the system has no tray, closing quits.
- In the tray the native window is destroyed, not hidden, so its memory is freed. Showing it creates a new `app.Window` on the same `*ui.UI`, which keeps its state.
- Tray: icon, title "Flow", menu: current track (disabled line), Play/Pause, Next, Previous, separator, Show Flow, Quit Flow. A click on the icon shows the window.
- Target: under 100 MB in total with the window open, under 60 MB in the tray.

## `internal/ui` (orchestrator)

```go
type Backend struct {
	Player *app.PlayerService; Library *app.LibraryService; Spotify *app.SpotifyService
	Settings *app.SettingsService; Output *app.OutputService
	Info core.AppInfo
	OpenURL func(string) error
	Artwork func(ctx context.Context, key string, px int) (path string, err error) // local artwork file
}
type Host interface {          // the shell implements it; safe from any goroutine
	Close(); Minimise(); ToggleMaximise(); Quit()
}
func New(b Backend, h Host) *UI
func (u *UI) Emit(name string, value any) // the services' event sink; any goroutine
func (u *UI) Action(name string)          // menu and tray commands, any goroutine; names as in menu.go
func (u *UI) Attach(w *app.Window)        // w gets Invalidate calls; nil when the window is gone
func (u *UI) Frame(gtx layout.Context)    // window goroutine
func (u *UI) SetWindow(focused, maximised bool)
```

The UI draws its own title bar buttons on Linux and Windows (window undecorated) and marks drag areas with `system.ActionInputOp(system.ActionMove)`. On macOS the native traffic lights stay, over full-size content if Gio can do it.
