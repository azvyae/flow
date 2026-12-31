package main

import (
	"log/slog"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/azvyae/swara/internal/core"
)

// The macOS menu bar, laid out as the Human Interface Guidelines ask:
// Swara, File, Edit, View, Controls, Window, Help.
//
// Standard items (Hide, Quit, Cut, Minimize and so on) are given a Wails role,
// which makes them act on the responder chain like in any Mac app. Every other
// item emits the "menu" event with one of menuActions, and the interface does
// the work. Windows and Linux have no menu bar.

// menuActions are the values the "menu" event carries.
var menuActions = []string{
	"settings", "about", "add-folder", "new-playlist", "search",
	"toggle-sidebar", "toggle-queue",
	"toggle-play", "next", "previous", "volume-up", "volume-down", "toggle-mute",
	"toggle-shuffle", "cycle-repeat",
	"go-back", "go-forward",
}

// menuStateEvent is sent by the interface when it shows or hides the sidebar
// or the queue, so that the View menu can say "Show" or "Hide" correctly.
const menuStateEvent = "menu:state"

// menuState is the data of menuStateEvent.
type menuState struct {
	Sidebar bool `json:"sidebar"` // the sidebar is visible
	Queue   bool `json:"queue"`   // the queue is visible
}

const (
	helpURL    = "https://github.com/azvyae/swara#readme"
	spotifyURL = "https://github.com/azvyae/swara/blob/main/docs/spotify.md"
	issuesURL  = "https://github.com/azvyae/swara/issues"
)

type menuBar struct {
	menu *application.Menu
	emit func(action string)
	// bound lists the action of every item that emits one, for the tests.
	bound []string

	sidebar, queue, fullScreen  *application.MenuItem
	play, mute, shuffle, repeat *application.MenuItem

	mu           sync.Mutex
	sidebarShown bool
	queueShown   bool
}

// newMenuBar builds the menu bar. emit sends one of menuActions to the
// interface; openURL opens a help page in the browser.
func newMenuBar(emit func(action string), openURL func(string) error) *menuBar {
	b := &menuBar{menu: application.NewMenu(), emit: emit, sidebarShown: true}

	// The system shows the bundle name as this menu's title, whatever is
	// given here.
	app := b.menu.AddSubmenu(appName)
	b.action(app, "About "+appName, "", "about")
	app.AddSeparator()
	b.action(app, "Settings…", "Cmd+,", "settings")
	app.AddSeparator()
	add(app, application.NewServicesMenu())
	app.AddSeparator()
	add(app, role("Hide "+appName, "Cmd+h", application.Hide))
	add(app, role("Hide Others", "Option+Cmd+h", application.HideOthers))
	add(app, role("Show All", "", application.ShowAll))
	app.AddSeparator()
	add(app, role("Quit "+appName, "Cmd+q", application.Quit))

	file := b.menu.AddSubmenu("File")
	b.action(file, "New Playlist", "Cmd+n", "new-playlist")
	b.action(file, "Add Folder to Library…", "Cmd+o", "add-folder")
	file.AddSeparator()
	add(file, role("Close Window", "Cmd+w", application.CloseWindow))

	// The system adds Start Dictation and Emoji & Symbols to a menu named Edit.
	edit := b.menu.AddSubmenu("Edit")
	add(edit, role("Undo", "Cmd+z", application.Undo))
	add(edit, role("Redo", "Shift+Cmd+z", application.Redo))
	edit.AddSeparator()
	add(edit, role("Cut", "Cmd+x", application.Cut))
	add(edit, role("Copy", "Cmd+c", application.Copy))
	add(edit, role("Paste", "Cmd+v", application.Paste))
	add(edit, role("Delete", "", application.Delete))
	add(edit, role("Select All", "Cmd+a", application.SelectAll))
	edit.AddSeparator()
	// Find searches the library, it is not the text finder: no role.
	b.action(edit, "Find", "Cmd+f", "search")

	view := b.menu.AddSubmenu("View")
	b.action(view, "Back", "Cmd+[", "go-back")
	b.action(view, "Forward", "Cmd+]", "go-forward")
	view.AddSeparator()
	b.sidebar = view.Add(sidebarLabel(b.sidebarShown)).SetAccelerator("Ctrl+Cmd+s").
		OnClick(func(*application.Context) { b.togglePanel(&b.sidebarShown, "toggle-sidebar") })
	b.queue = view.Add(queueLabel(b.queueShown)).SetAccelerator("Option+Cmd+u").
		OnClick(func(*application.Context) { b.togglePanel(&b.queueShown, "toggle-queue") })
	b.bound = append(b.bound, "toggle-sidebar", "toggle-queue")
	view.AddSeparator()
	b.fullScreen = role(fullScreenLabel(false), "Ctrl+Cmd+f", application.ToggleFullscreen)
	add(view, b.fullScreen)

	controls := b.menu.AddSubmenu("Controls")
	// Space reaches the menu only when nothing in the page used it, so typing
	// a space in the search field still types a space.
	b.play = b.action(controls, playLabel(false), "space", "toggle-play")
	controls.AddSeparator()
	b.action(controls, "Next", "Cmd+right", "next")
	b.action(controls, "Previous", "Cmd+left", "previous")
	controls.AddSeparator()
	b.action(controls, "Increase Volume", "Cmd+up", "volume-up")
	b.action(controls, "Decrease Volume", "Cmd+down", "volume-down")
	b.mute = b.action(controls, muteLabel(false), "", "toggle-mute")
	controls.AddSeparator()
	b.shuffle = b.action(controls, "Shuffle", "Cmd+s", "toggle-shuffle")
	b.repeat = b.action(controls, repeatLabel(core.RepeatOff), "Cmd+r", "cycle-repeat")

	// The Window role makes AppKit list the open windows in this menu.
	window := application.NewSubMenuItem("Window").SetRole(application.WindowMenu)
	add(b.menu, window)
	add(window.GetSubmenu(), role("Minimize", "Cmd+m", application.Minimise))
	add(window.GetSubmenu(), role("Zoom", "", application.Zoom))
	window.GetSubmenu().AddSeparator()
	add(window.GetSubmenu(), role("Bring All to Front", "", application.BringAllToFront))

	// The system puts its search field at the top of a menu named Help.
	help := b.menu.AddSubmenu("Help")
	link(help, appName+" Help", helpURL, openURL)
	help.AddSeparator()
	link(help, "Connecting Spotify", spotifyURL, openURL)
	link(help, "Report an Issue", issuesURL, openURL)

	return b
}

// follow keeps the titles and check marks in step with the window, the player
// and the interface.
func (b *menuBar) follow(app *application.App, window *application.WebviewWindow) {
	window.OnWindowEvent(events.Common.WindowFullscreen, func(*application.WindowEvent) {
		b.fullScreen.SetLabel(fullScreenLabel(true))
	})
	window.OnWindowEvent(events.Common.WindowUnFullscreen, func(*application.WindowEvent) {
		b.fullScreen.SetLabel(fullScreenLabel(false))
	})

	// The player coordinator emits this event for the interface; the menu
	// listens on the Go side, so nothing has to call the menu directly.
	app.Event.On(core.EventPlayerState, func(e *application.CustomEvent) {
		switch state := e.Data.(type) {
		case core.PlaybackState:
			b.showPlayback(state)
		case *core.PlaybackState:
			if state != nil {
				b.showPlayback(*state)
			}
		}
	})

	app.Event.On(menuStateEvent, func(e *application.CustomEvent) {
		if state, ok := e.Data.(menuState); ok {
			b.showPanels(state)
		}
	})
}

func (b *menuBar) showPlayback(state core.PlaybackState) {
	playing := state.Status == core.StatusPlaying || state.Status == core.StatusBuffering
	b.play.SetLabel(playLabel(playing))
	b.mute.SetLabel(muteLabel(state.Muted))
	b.shuffle.SetChecked(state.Shuffle)
	b.repeat.SetLabel(repeatLabel(state.Repeat))
	b.repeat.SetChecked(state.Repeat == core.RepeatAll || state.Repeat == core.RepeatOne)
}

func (b *menuBar) showPanels(state menuState) {
	b.mu.Lock()
	b.sidebarShown, b.queueShown = state.Sidebar, state.Queue
	b.mu.Unlock()
	b.sidebar.SetLabel(sidebarLabel(state.Sidebar))
	b.queue.SetLabel(queueLabel(state.Queue))
}

// togglePanel flips the title at once, in case the interface never reports
// its state, and asks the interface to do the toggling.
func (b *menuBar) togglePanel(shown *bool, action string) {
	b.mu.Lock()
	*shown = !*shown
	sidebar, queue := b.sidebarShown, b.queueShown
	b.mu.Unlock()
	b.sidebar.SetLabel(sidebarLabel(sidebar))
	b.queue.SetLabel(queueLabel(queue))
	b.emit(action)
}

// action adds an item that sends one of menuActions to the interface.
func (b *menuBar) action(menu *application.Menu, label, shortcut, action string) *application.MenuItem {
	item := menu.Add(label).OnClick(func(*application.Context) { b.emit(action) })
	if shortcut != "" {
		item.SetAccelerator(shortcut)
	}
	b.bound = append(b.bound, action)
	return item
}

// role makes a standard item. On macOS its role decides what it does.
func role(label, shortcut string, r application.Role) *application.MenuItem {
	item := application.NewMenuItem(label).SetRole(r)
	if shortcut != "" {
		item.SetAccelerator(shortcut)
	}
	return item
}

// link adds an item that opens a web page.
func link(menu *application.Menu, label, address string, openURL func(string) error) {
	menu.Add(label).OnClick(func(*application.Context) {
		if err := openURL(address); err != nil {
			slog.Warn("open help page", "url", address, "error", err)
		}
	})
}

// add appends an item made elsewhere to a menu.
func add(menu *application.Menu, item *application.MenuItem) {
	menu.Append(application.NewMenuFromItems(item))
}

func sidebarLabel(shown bool) string {
	if shown {
		return "Hide Sidebar"
	}
	return "Show Sidebar"
}

func queueLabel(shown bool) string {
	if shown {
		return "Hide Queue"
	}
	return "Show Queue"
}

func fullScreenLabel(full bool) string {
	if full {
		return "Exit Full Screen"
	}
	return "Enter Full Screen"
}

func playLabel(playing bool) string {
	if playing {
		return "Pause"
	}
	return "Play"
}

func muteLabel(muted bool) string {
	if muted {
		return "Unmute"
	}
	return "Mute"
}

func repeatLabel(mode core.RepeatMode) string {
	if mode == core.RepeatOne {
		return "Repeat One"
	}
	return "Repeat"
}
