package ui

import (
	"context"
	"image"
	"log/slog"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"

	flow "github.com/azvyae/flow/internal/app"
	"github.com/azvyae/flow/internal/core"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// Backend is everything the interface calls.
type Backend struct {
	Player   *flow.PlayerService
	Library  *flow.LibraryService
	Spotify  *flow.SpotifyService
	Settings *flow.SettingsService
	Output   *flow.OutputService
	Info     core.AppInfo
	OpenURL  func(string) error
	// IsDefault and MakeDefault ask for and set Flow as the system's audio
	// player. Both may take a moment.
	IsDefault   func() (bool, error)
	MakeDefault func() error
	// Artwork returns the file of a local cover, resized to about px.
	Artwork func(ctx context.Context, key string, px int) (string, error)
}

// Host is the window as the interface sees it. Any goroutine may call it.
type Host interface {
	Close()
	Minimise()
	ToggleMaximise()
	Quit()
}

// UI is the whole interface. It outlives its window: in the tray it only
// keeps its state. Everything without a lock belongs to the window goroutine.
type UI struct {
	b    Backend
	host Host

	mu            sync.Mutex
	win           *app.Window
	posted        []func()
	soloistSeen   string // the downloaded Soloist last tried
	pendingEvents map[string]*any

	sh         *text.Shaper
	th         *palette
	systemDark bool
	reduced    bool // reduce motion

	// What the services last said.
	state    core.PlaybackState
	queue    core.Queue
	scan     core.ScanStatus
	stats    core.LibraryStats
	spotify  core.SpotifyStatus
	devices  []core.OutputDevice
	settings core.Settings
	folders  []core.Folder
	lists    []core.Playlist // local playlists
	revision int             // grows with every library change: part of cache keys

	nav         []route
	at          int
	search      widget.Editor
	editors     map[*widget.Editor]struct{} // drawn in this window
	sidebar     bool
	focusSearch bool
	showQ       bool
	sideAnim    spring
	qAnim       spring
	notice      string
	noticeUntil time.Time
	maxed       bool
	focused     bool

	clicks  map[string]*press
	scrolls map[string]*scroller
	springs map[string]*spring
	drags   map[string]*dragger
	frame   int
	org     image.Point // of the box being drawn, in window pixels
	size    image.Point
	pointer image.Point

	pop                   *popover
	lastPop, oldPop       *popover // drawn last, and on its way out
	lastDialog, oldDialog *dialog
	page                  pageMotion
	dialog                *dialog
	art                   *artwork
	tooltip               *tooltip
	sideHeight            int
	searched              string
	isDefault             int   // 0 unknown, 1 no, 2 yes
	seeking               int64 // while the pointer drags the scrubber, else -1
	volume                throttle

	settingsTab    string
	outputBusy     bool
	sound          soundState
	folderBusy     bool
	spotifySetup   spotifySetupState
	spotifyPages   [3]spotifyCollectionState
	spotifySession int

	details   detailState
	results   searchState
	queueRows rowSelection

	songs struct {
		list pager[core.Track]
		sort string
		desc bool
		sel  string
	}
	albums struct {
		list pager[core.Album]
		sort string
	}
}

// route is one place in the app; id is empty for the lists.
type route struct{ view, id string }

// New makes the interface and starts loading what every screen needs.
func New(b Backend, h Host) *UI {
	u := &UI{
		b: b, host: h, sidebar: true, focused: true,
		nav:     []route{{view: "albums"}},
		editors: map[*widget.Editor]struct{}{},
		clicks:  map[string]*press{},
		scrolls: map[string]*scroller{},
		springs: map[string]*spring{},
		drags:   map[string]*dragger{},
	}
	u.seeking = -1
	u.volume.u = u
	u.sideAnim, u.qAnim = sheetSpring(), sheetSpring()
	u.search.SingleLine = true
	u.art = newArtwork(u)
	u.settings = b.Settings.Get()
	u.state = b.Player.State()
	u.queue = b.Player.Queue()
	u.spotify = b.Spotify.Status()
	u.scan = b.Library.ScanStatus()
	u.applyTheme()
	u.refreshLibrary()
	u.run(func() error {
		list, err := b.Output.Devices()
		if err == nil {
			u.post(func() { u.devices = list })
		}
		return err
	})
	return u
}

func (u *UI) applyTheme() {
	u.th = &light
	if u.settings.Appearance == "dark" || (u.settings.Appearance != "light" && u.systemDark) {
		u.th = &dark
	}
}

// SetSystemDark follows the system's appearance. Any goroutine.
func (u *UI) SetSystemDark(on bool) {
	u.post(func() { u.systemDark = on; u.applyTheme() })
}

// SetReduceMotion turns animation off. Any goroutine.
func (u *UI) SetReduceMotion(on bool) { u.post(func() { u.reduced = on }) }

// SetWindow tells the interface how its window is. Any goroutine.
func (u *UI) SetWindow(focused, maximised bool) {
	u.post(func() { u.focused, u.maxed = focused, maximised })
}

// Attach gives the interface a new window, or nil when it went away. What
// only a visible window needs is dropped with it.
func (u *UI) Attach(w *app.Window) {
	u.mu.Lock()
	u.win = w
	u.mu.Unlock()
	if w == nil {
		u.post(func() {
			u.art.clear()
			u.sh = nil
			u.clearSpotifyKey()
			u.pop, u.lastPop, u.oldPop = nil, nil, nil
			u.lastDialog, u.oldDialog = nil, nil
			clear(u.clicks)
			clear(u.springs)
			clear(u.drags)
			// A text field holds on to the fonts it was drawn with.
			for e := range u.editors {
				renew(e)
			}
			clear(u.editors)
		})
		u.drain() // no window goroutine is left to race with
	}
}

// renew replaces a field by a fresh one with the same text and settings.
func renew(e *widget.Editor) {
	n := widget.Editor{SingleLine: e.SingleLine, Submit: e.Submit, Mask: e.Mask, ReadOnly: e.ReadOnly}
	n.SetText(e.Text())
	*e = n
}

// post runs f on the window goroutine before the next frame.
func (u *UI) post(f func()) {
	u.mu.Lock()
	u.posted = append(u.posted, f)
	w := u.win
	u.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (u *UI) drain() {
	u.mu.Lock()
	fs := u.posted
	u.posted = nil
	clear(u.pendingEvents)
	u.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

// run does work that may block, and shows its error in the notice bar.
func (u *UI) run(f func() error) {
	go func() {
		if err := f(); err != nil {
			slog.Warn("interface", "error", err)
			u.post(func() { u.notify(err.Error()) })
		}
	}()
}

// noticeTime is how long an error stays: long enough to read twice, short
// enough that it is gone when the problem is.
const noticeTime = 12 * time.Second

func (u *UI) notify(message string) {
	u.notice, u.noticeUntil = message, time.Now().Add(noticeTime)
}

func (u *UI) refreshLibrary() {
	u.revision++
	u.run(func() error {
		folders, err := u.b.Library.Folders()
		if err != nil {
			return err
		}
		stats, err := u.b.Library.Stats()
		if err != nil {
			return err
		}
		lists, err := u.b.Library.Playlists()
		if err != nil {
			return err
		}
		u.post(func() { u.folders, u.stats, u.lists = folders, stats, lists })
		return nil
	})
}

// Emit is the services' event sink. Any goroutine. Without a window only the
// newest value of each kind is kept.
func (u *UI) Emit(name string, value any) {
	u.mu.Lock()
	w := u.win
	if w == nil {
		if pending := u.pendingEvents[name]; pending != nil {
			*pending = value
			u.mu.Unlock()
			return
		}
		if u.pendingEvents == nil {
			u.pendingEvents = make(map[string]*any)
		}
		u.pendingEvents[name] = &value
	}
	u.posted = append(u.posted, func() { u.applyEvent(value) })
	u.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (u *UI) applyEvent(value any) {
	switch v := value.(type) {
	case core.PlaybackState:
		if v.Error != "" && v.Error != u.state.Error {
			u.notify(v.Error)
		} else if v.Error == "" && u.notice != "" && u.notice == u.state.Error {
			u.notice = "" // it works again
		}
		if v.Status == core.StatusPlaying && u.state.Status != core.StatusPlaying && v.Error == "" {
			u.notice = "" // whatever it was about, music plays
		}
		u.state = v
	case core.Queue:
		u.queue = v
	case core.ScanStatus:
		u.scan = v
	case core.LibraryStats:
		u.stats = v
		u.refreshLibrary()
	case core.SpotifyStatus:
		if v.LoggedIn != u.spotify.LoggedIn || v.ClientID != u.spotify.ClientID {
			u.spotifySession++
			for i := range u.spotifyPages {
				u.spotifyPages[i] = spotifyCollectionState{}
			}
		}
		u.spotify = v
	case []core.OutputDevice:
		u.devices = v
	case core.Settings:
		u.settings = v
		u.applyTheme()
	}
}

// ---- navigation ----

func (u *UI) here() route { return u.nav[u.at] }

func (u *UI) goTo(view, id string) {
	u.pop = nil
	if u.here() == (route{view, id}) {
		return
	}
	u.nav = append(u.nav[:u.at+1], route{view, id})
	u.at++
	if len(u.nav) > 100 {
		u.nav, u.at = u.nav[1:], u.at-1
	}
}

func (u *UI) back() {
	if u.at > 0 {
		u.at--
	}
}

func (u *UI) forward() {
	if u.at < len(u.nav)-1 {
		u.at++
	}
}

// Action runs a menu, tray or keyboard command. Any goroutine.
func (u *UI) Action(name string) { u.post(func() { u.act(name) }) }

func (u *UI) act(name string) {
	p := u.b.Player
	st := u.state
	switch name {
	case "settings", "about":
		u.openSettings(map[string]string{"about": "about"}[name])
	case "add-folder":
		u.run(func() error { _, err := u.b.Library.AddFolder(); return err })
	case "new-playlist":
		u.newPlaylist(nil)
	case "search":
		u.sidebar = true
		u.focusSearch = true
	case "toggle-sidebar":
		u.sidebar = !u.sidebar
	case "toggle-queue":
		u.showQ = !u.showQ
	case "toggle-play":
		if st.Track != nil {
			u.run(p.TogglePlay)
		}
	case "next":
		u.run(p.Next)
	case "previous":
		u.run(p.Previous)
	case "volume-up", "volume-down":
		v := st.Volume + 0.05
		if name == "volume-down" {
			v = st.Volume - 0.05
		}
		u.setVolume(min(1, max(0, v)))
	case "toggle-mute":
		u.run(func() error { return p.SetMuted(!st.Muted) })
	case "toggle-shuffle":
		u.run(func() error { return p.SetShuffle(!st.Shuffle) })
	case "cycle-repeat":
		next := map[core.RepeatMode]core.RepeatMode{core.RepeatOff: core.RepeatAll, core.RepeatAll: core.RepeatOne}[st.Repeat]
		if next == "" {
			next = core.RepeatOff
		}
		u.run(func() error { return p.SetRepeat(next) })
	case "go-back":
		u.back()
	case "go-forward":
		u.forward()
	}
}

// shortcuts are the window's own keys. On macOS the menu bar has them.
var shortcuts = []struct {
	name   key.Name
	mods   key.Modifiers
	action string
}{
	{key.NameSpace, 0, "toggle-play"},
	{"F", key.ModShortcut, "search"},
	{",", key.ModShortcut, "settings"},
	{"O", key.ModShortcut, "add-folder"},
	{"N", key.ModShortcut, "new-playlist"},
	{"S", key.ModShortcut, "toggle-shuffle"},
	{"R", key.ModShortcut, "cycle-repeat"},
	{key.NameLeftArrow, key.ModShortcut, "previous"},
	{key.NameRightArrow, key.ModShortcut, "next"},
	{key.NameUpArrow, key.ModShortcut, "volume-up"},
	{key.NameDownArrow, key.ModShortcut, "volume-down"},
	{"[", key.ModShortcut, "go-back"},
	{"]", key.ModShortcut, "go-forward"},
}

func (u *UI) keys(gtx C) {
	filters := []event.Filter{key.Filter{Name: key.NameEscape}}
	for _, s := range shortcuts {
		filters = append(filters, key.Filter{Name: s.name, Required: s.mods})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		if e.Name == key.NameEscape {
			switch {
			case u.pop != nil:
				u.pop = nil
			case u.dialog != nil:
				u.dialog = nil
			case u.search.Text() != "":
				u.search.SetText("")
			}
			continue
		}
		if u.dialog != nil {
			continue
		}
		for _, s := range shortcuts {
			if s.name == e.Name && s.mods == e.Modifiers {
				u.act(s.action)
				break
			}
		}
	}
}

// ---- frame ----

// Frame draws the window.
func (u *UI) Frame(gtx C) {
	if u.sh == nil {
		u.sh = newShaper()
	}
	u.drain()
	u.frame++
	u.size, u.org = gtx.Constraints.Max, image.Point{}
	u.keys(gtx)
	if u.here().view != "spotify/setup" {
		u.clearSpotifyKey()
	}

	area := clip.Rect{Max: u.size}.Push(gtx.Ops)
	event.Op(gtx.Ops, &u.pointer) // the pointer's place, for menus and tips
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &u.pointer, Kinds: pointer.Move | pointer.Press | pointer.Drag})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			u.pointer = e.Position.Round()
		}
	}
	paint.Fill(gtx.Ops, u.th.bg)
	u.shell(gtx)
	u.overlays(gtx)
	u.drawTip(gtx)
	area.Pop()

	if u.frame%240 == 0 { // forget controls that are long gone
		for id, c := range u.clicks {
			if u.frame-c.seen > 240 {
				delete(u.clicks, id)
			}
		}
	}
	u.art.trim()
	// The window ignores Invalidate while it draws, so look for what arrived
	// meanwhile.
	u.mu.Lock()
	late := len(u.posted) > 0
	u.mu.Unlock()
	if late {
		gtx.Execute(op.InvalidateCmd{})
	}
}

// box draws f in a rectangle of the current box, with exact constraints.
func (u *UI) box(gtx C, r image.Rectangle, f func(gtx C)) {
	if r.Dx() <= 0 || r.Dy() <= 0 {
		return
	}
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	old := u.org
	u.org = u.org.Add(r.Min)
	gtx.Constraints = layout.Exact(r.Size())
	f(gtx)
	u.org = old
}

// clipped is box with everything outside cut off.
func (u *UI) clipped(gtx C, r image.Rectangle, f func(gtx C)) {
	u.box(gtx, r, func(gtx C) {
		defer clip.Rect{Max: r.Size()}.Push(gtx.Ops).Pop()
		f(gtx)
	})
}

// resource is a value loaded in the background for one key. While a new key
// loads, the old value stays on screen.
type resource[T any] struct {
	key     string
	val     T
	err     error
	ready   bool
	started time.Time
}

// load fetches a value when the key changed; stale answers are dropped.
func load[T any](u *UI, r *resource[T], key string, f func() (T, error)) {
	if r.key == key {
		return
	}
	r.key, r.started = key, time.Now()
	started := r.started
	go func() {
		v, err := f()
		u.post(func() {
			if r.key != key || r.started != started {
				return
			}
			r.err, r.ready = err, true
			if err == nil {
				r.val = v
			}
		})
	}()
}
