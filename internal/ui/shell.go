package ui

import (
	"image"
	"runtime"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"

	"github.com/azvyae/flow/internal/core"
)

// mac selects the Mac layout; tests fix it so that they click the same places.
var mac = runtime.GOOS == "darwin"

// views draw the content area, by route name. Files register their own.
var views = map[string]func(u *UI, gtx C, id string){}

// place is where in the app a route belongs, for the sidebar's selection.
func (r route) place() route {
	switch r.view {
	case "album":
		if source(r.id) == core.SourceSpotify {
			return route{"spotify/albums", ""}
		}
		return route{"albums", ""}
	case "artist":
		return route{"artists", ""}
	}
	return r
}

// source tells local and Spotify IDs apart.
func source(id string) core.Source {
	if len(id) >= 8 && id[:8] == "spotify:" {
		return core.SourceSpotify
	}
	return core.SourceLocal
}

func (u *UI) shell(gtx C) {
	w, h := u.size.X, u.size.Y
	target := 0.0
	if u.sidebar {
		target = 1
	}
	k := u.sideAnim.to(gtx, target, u.reduced)
	side := int(float64(gtx.Dp(sidebarWidth)) * k)
	if side > 0 {
		full := gtx.Dp(sidebarWidth)
		fillRect(gtx.Ops, u.th.sidebar, rect(0, 0, side, h))
		u.box(gtx, rect(side-full, 0, full, h), u.drawSidebar)
		fillRect(gtx.Ops, u.th.separator, rect(side-1, 0, 1, h))
	}
	top := gtx.Dp(toolbarHeight) + gtx.Dp(scrubHeight)
	u.box(gtx, rect(side, 0, w-side, top), func(gtx C) { u.drawToolbar(gtx, side) })

	target = 0
	if u.showQ {
		target = 1
	}
	q := int(float64(gtx.Dp(queueWidth)) * u.qAnim.to(gtx, target, u.reduced))
	y := top
	if u.notice != "" && !gtx.Now.Before(u.noticeUntil) {
		u.notice = ""
	}
	if u.notice != "" {
		gtx.Execute(op.InvalidateCmd{At: u.noticeUntil})
		y += u.drawNotice(gtx, rect(side, top, w-side-q, 0))
	}
	u.clipped(gtx, rect(side, y, w-side-q, h-y), func(gtx C) {
		u.drawPages(gtx)
	})
	if q > 0 {
		full := gtx.Dp(queueWidth)
		u.clipped(gtx, rect(w-q, top, q, h-top), func(gtx C) {
			if draw := views["queue"]; draw != nil {
				u.box(gtx, rect(0, 0, full, h-top), func(gtx C) { draw(u, gtx, "") })
			}
			fillRect(gtx.Ops, u.th.separator, rect(0, 0, 1, h-top))
		})
	}
}

// dragArea lets the window be moved by r; controls drawn later win.
func dragArea(gtx C, r image.Rectangle) {
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
}

// ---- sidebar ----

func (u *UI) drawSidebar(gtx C) {
	size := gtx.Constraints.Max
	top := gtx.Dp(12)
	dragArea(gtx, rect(0, 0, size.X, gtx.Dp(toolbarHeight)))
	if mac {
		top = gtx.Dp(52) // below the traffic lights
	}
	pad := gtx.Dp(12)
	field := rect(pad, top, size.X-2*pad, gtx.Dp(controlSize))
	u.searchKeys(gtx)
	old := u.search.Text()
	u.field(gtx, field, &u.search, "Search", "magnifying-glass")
	if u.focusSearch {
		u.focusSearch = false
		gtx.Execute(key.FocusCmd{Tag: &u.search})
	}
	if s := u.search.Text(); s != old || (s == "" && u.here().view == "search") || (s != "" && gtx.Focused(&u.search) && u.here().view != "search" && s != u.searched) {
		u.searched = s
		if s != "" && u.here().view != "search" {
			u.goTo("search", "")
		} else if s == "" && u.here().view == "search" {
			u.back()
		}
	}

	bottom := size.Y
	if !mac {
		bottom -= gtx.Dp(44)
		if u.sideRow(gtx, rect(gtx.Dp(8), bottom+gtx.Dp(6), size.X-gtx.Dp(16), gtx.Dp(30)), "settings", "gear-six", "Settings", false, false) {
			u.act("settings")
		}
	}
	start := field.Max.Y + gtx.Dp(12)
	area := rect(0, start, size.X, bottom-start)
	u.scroll(gtx, "sidebar", area, u.sideHeight, func(gtx C, off int) {
		y := -off
		row, here := gtx.Dp(30), u.here().place()
		inset := gtx.Dp(8)
		title := func(s string) {
			u.label(gtx, rect(gtx.Dp(16), y+gtx.Dp(4), size.X, gtx.Dp(24)), captionB, u.th.text3, s)
			y += gtx.Dp(28)
		}
		item := func(view, id, icon, name string) touch {
			t := u.sideTouch(gtx, rect(inset, y, size.X-2*inset, row), "side/"+view+id, icon, name, here == route{view, id}, false)
			if t.clicked() {
				u.goTo(view, id)
			}
			y += row
			return t
		}
		title("Library")
		item("recent", "", "clock-counter-clockwise", "Recently Added")
		item("albums", "", "squares-four", "Albums")
		item("artists", "", "microphone-stage", "Artists")
		item("songs", "", "music-note", "Songs")
		y += gtx.Dp(8)
		title("Playlists")
		for _, p := range u.lists {
			if item("playlist", p.ID, "playlist", p.Name).menu {
				u.playlistMenu(p)
			}
		}
		if u.sideRow(gtx, rect(inset, y, size.X-2*inset, row), "side/new", "plus", "New Playlist", false, true) {
			u.act("new-playlist")
		}
		y += row + gtx.Dp(8)
		u.spotifyMark(gtx, "side/spotify/brand", rect(gtx.Dp(6), y, gtx.Dp(104), gtx.Dp(46)), spotifyHome)
		y += gtx.Dp(46)
		if u.spotify.LoggedIn {
			item("spotify/albums", "", "squares-four", "Saved Albums")
			item("spotify/songs", "", "music-notes", "Liked Songs")
			item("spotify/playlists", "", "playlist", "Playlists")
		}
		item("spotify/setup", "", "plugs-connected", "Spotify Setup")
		u.sideHeight = y + off + gtx.Dp(8)
	})
}

func (u *UI) sideRow(gtx C, r image.Rectangle, id, icon, name string, sel, quiet bool) bool {
	return u.sideTouch(gtx, r, id, icon, name, sel, quiet).clicked()
}

func (u *UI) sideTouch(gtx C, r image.Rectangle, id, icon, name string, sel, quiet bool) touch {
	return u.pressable(gtx, id, r, name, true, func(gtx C, t touch) {
		size := gtx.Constraints.Max
		semantic.SelectedOp(sel).Add(gtx.Ops)
		if sel {
			fillRound(gtx.Ops, u.th.fill3, image.Rectangle{Max: size}, gtx.Dp(radiusS+1))
		} else if t.hover {
			fillRound(gtx.Ops, u.th.fill, image.Rectangle{Max: size}, gtx.Dp(radiusS+1))
		}
		c, ic, s := u.th.text, u.th.accentText, body
		if quiet {
			c, ic = u.th.text2, u.th.text2
		}
		if sel {
			s = bodyMedium
		}
		x := gtx.Dp(8)
		u.icon(gtx, rect(x, 0, gtx.Dp(18), size.Y), icon, 16, ic)
		x += gtx.Dp(26)
		u.label(gtx, rect(x, 0, size.X-x-gtx.Dp(6), size.Y), s, c, name)
	})
}

// ---- toolbar ----

func (u *UI) drawToolbar(gtx C, side int) {
	size := gtx.Constraints.Max
	st := u.state
	barH := gtx.Dp(toolbarHeight)
	dragArea(gtx, rect(0, 0, size.X, barH))
	btn, gap := gtx.Dp(controlSize), gtx.Dp(2)
	cy := (barH - btn) / 2
	x := gtx.Dp(12)
	if mac && side < gtx.Dp(80) {
		x += gtx.Dp(78) - side
	}
	at := func(w int) image.Rectangle {
		r := rect(x, cy, w, btn)
		x += w + gap
		return r
	}
	tip := "Hide Sidebar"
	if !u.sidebar {
		tip = "Show Sidebar"
	}
	if u.iconButton(gtx, "tb/side", at(btn), "sidebar-simple", 18, tip, true, false) {
		u.act("toggle-sidebar")
	}
	if u.iconButton(gtx, "tb/back", at(btn), "caret-left", 16, "Back", u.at > 0, false) {
		u.back()
	}
	if u.iconButton(gtx, "tb/fwd", at(btn), "caret-right", 16, "Forward", u.at < len(u.nav)-1, false) {
		u.forward()
	}
	x += gtx.Dp(10)

	transport := func(id, icon, tip string, enabled bool, action string, w int, size float32) {
		r := rect(x, (barH-w)/2, w, w)
		x += w + gap
		t := u.pressable(gtx, id, r, tip, enabled, func(gtx C, t touch) {
			u.wash(gtx, t, w/2, false)
			c := u.th.text
			if !enabled {
				c = u.th.disabled
			}
			u.icon(gtx, image.Rectangle{Max: gtx.Constraints.Max}, icon, 18+4*boolTo(size > 18), c)
		})
		u.tip(gtx, id, r, tip)
		if t.clicked() {
			u.act(action)
		}
	}
	transport("tb/prev", "skip-back-fill", "Previous", st.CanPrevious, "previous", btn, 18)
	if st.Status == core.StatusPlaying || st.Status == core.StatusBuffering {
		transport("tb/play", "pause-fill", "Pause", st.Track != nil, "toggle-play", gtx.Dp(34), 22)
	} else {
		transport("tb/play", "play-fill", "Play", st.Track != nil, "toggle-play", gtx.Dp(34), 22)
	}
	transport("tb/next", "skip-forward-fill", "Next", st.CanNext, "next", btn, 18)
	x += gtx.Dp(8)

	// The right side, from the edge inwards.
	right := size.X - gtx.Dp(12)
	if !mac {
		right = u.windowButtons(gtx, right, barH)
	}
	from := func(w int) image.Rectangle {
		right -= w
		r := rect(right, cy, w, btn)
		right -= gap
		return r
	}
	tip = "Show Queue"
	if u.showQ {
		tip = "Hide Queue"
	}
	if u.iconButton(gtx, "tb/queue", from(btn), "queue", 18, tip, true, u.showQ) {
		u.act("toggle-queue")
	}
	r := from(btn)
	if u.iconButton(gtx, "tb/out", r, deviceIcon(u.device().Kind), 18, "Output Device", true, u.popped("output")) {
		u.openOutput(r)
	}
	right -= gtx.Dp(8)
	wide := size.X > gtx.Dp(860)
	vol := st.Volume
	if st.Muted {
		vol = 0
	}
	if wide {
		vr := from(gtx.Dp(84))
		if v, active, _ := u.slider(gtx, "tb/volume", vr, vol, true); active {
			u.setVolume(v)
		}
		right -= gtx.Dp(4)
	}
	name := "speaker-high"
	switch {
	case st.Muted:
		name = "speaker-x"
	case vol == 0:
		name = "speaker-none"
	case vol < .5:
		name = "speaker-low"
	}
	r = from(btn)
	if wide {
		tip = "Mute"
		if st.Muted {
			tip = "Unmute"
		}
		if u.iconButton(gtx, "tb/mute", r, name, 18, tip, true, false) {
			u.act("toggle-mute")
		}
	} else if u.iconButton(gtx, "tb/mute", r, name, 18, "Volume", true, u.popped("volume")) {
		u.openPopover("volume", r, 220, func(gtx C, w int) int {
			h := gtx.Dp(48)
			if v, active, _ := u.slider(gtx, "pop/volume", rect(gtx.Dp(16), 0, w-gtx.Dp(32), h), u.shownVolume(), true); active {
				u.setVolume(v)
			}
			return h
		})
	}
	right -= gtx.Dp(8)
	icon, rt := "repeat", map[core.RepeatMode]string{core.RepeatAll: "Repeat: All", core.RepeatOne: "Repeat: One"}[st.Repeat]
	if st.Repeat == core.RepeatOne {
		icon = "repeat-once"
	}
	if rt == "" {
		rt = "Repeat"
	}
	if u.iconButton(gtx, "tb/repeat", from(btn), icon, 16, rt, true, st.Repeat != core.RepeatOff && st.Repeat != "") {
		u.act("cycle-repeat")
	}
	if u.iconButton(gtx, "tb/shuffle", from(btn), "shuffle", 16, "Shuffle", true, st.Shuffle) {
		u.act("toggle-shuffle")
	}
	right -= gtx.Dp(8)

	if b := playbackBadge(st.SignalPath); b.label != "" {
		detail := b.detail
		if !wide {
			detail = ""
		}
		w := gtx.Dp(8+16+6) + u.textWidth(gtx, captionB, b.label) + gtx.Dp(10)
		if detail != "" {
			w += gtx.Dp(6) + u.textWidth(gtx, caption, detail)
		}
		perfect := st.SignalPath.BitPerfect
		w += gtx.Dp(20)
		compact := st.Track != nil && st.Track.Source == core.SourceSpotify && right-x-w < gtx.Dp(132)
		if compact {
			w = btn
		}
		r := from(w)
		if t := u.pressable(gtx, "tb/badge", r, join(", ", b.label, b.detail, "signal path"), true, func(gtx C, t touch) {
			size := gtx.Constraints.Max
			u.wash(gtx, t, size.Y/2, u.popped("signal"))
			if compact {
				u.icon(gtx, image.Rectangle{Max: size}, "wave-sine", 16, u.th.text)
				return
			}
			strokeRound(gtx.Ops, u.th.separatorStrong, image.Rectangle{Max: size}.Inset(1), size.Y/2, float32(gtx.Metric.PxPerDp))
			x := gtx.Dp(9)
			icon := "wave-sine"
			if b.kind == "bluetooth" {
				icon = "bluetooth"
			}
			u.icon(gtx, rect(x, 0, gtx.Dp(14), size.Y), icon, 14, u.th.text)
			x += gtx.Dp(19)
			x += u.label(gtx, rect(x, 0, size.X, size.Y), captionB, u.th.text, b.label)
			if detail != "" {
				x += gtx.Dp(6)
				x += u.label(gtx, rect(x, 0, size.X, size.Y), caption, u.th.text2, detail)
			}
			if perfect {
				u.icon(gtx, rect(x+gtx.Dp(5), 0, gtx.Dp(14), size.Y), "check-circle", 14, u.th.positive)
			} else {
				u.icon(gtx, rect(x+gtx.Dp(5), 0, gtx.Dp(14), size.Y), "info", 14, u.th.text3)
			}
		}); t.clicked() {
			u.openSignal(r)
		}
		u.tip(gtx, "tb/badge", r, "Signal Path")
		right -= gtx.Dp(8)
	}

	tr := st.Track
	if tr != nil && tr.Source == core.SourceSpotify && right-x >= gtx.Dp(44) {
		mark := gtx.Dp(44)
		if right-x > gtx.Dp(268) {
			mark = gtx.Dp(104)
		}
		lr := rect(right-mark, (barH-gtx.Dp(46))/2, mark, gtx.Dp(46))
		right -= mark + gtx.Dp(4)
		u.spotifyMark(gtx, "tb/spotify", lr, tr.ExternalURL)
	}
	if tr == nil {
		u.label(gtx, rect(x, 0, right-x, barH), body, u.th.text3, "Not Playing")
	} else if right-x > gtx.Dp(52) {
		sub := join(" — ", artists(tr.Artists), tr.Album.Title)
		tw := max(u.textWidth(gtx, headline, tr.Title), u.textWidth(gtx, callout, sub)) + gtx.Dp(58)
		r := rect(x, (barH-gtx.Dp(42))/2, min(right-x, tw), gtx.Dp(42))
		if u.pressable(gtx, "tb/now", r, "Now playing: "+tr.Title+" by "+artists(tr.Artists)+". Show album", tr.Album.ID != "", func(gtx C, t touch) {
			size := gtx.Constraints.Max
			u.wash(gtx, t, gtx.Dp(radiusM), false)
			x := gtx.Dp(6)
			if tr.Source != core.SourceSpotify || size.X > gtx.Dp(140) {
				a := gtx.Dp(36)
				u.cover(gtx, rect(gtx.Dp(3), (size.Y-a)/2, a, a), tr.ArtworkURL, tr.Source, "music-note")
				x = a + gtx.Dp(11)
			}
			u.label(gtx, rect(x, gtx.Dp(3), size.X-x-gtx.Dp(6), size.Y/2-gtx.Dp(2)), headline, u.th.text, tr.Title)
			u.label(gtx, rect(x, size.Y/2, size.X-x-gtx.Dp(6), size.Y/2-gtx.Dp(3)), callout, u.th.text2, sub)
		}).clicked() {
			u.goTo("album", tr.Album.ID)
		}
		if tr.Source == core.SourceSpotify {
			u.tip(gtx, "tb/now", r, join(" · ", tr.Title, sub))
		}
	}
	u.drawScrubber(gtx, rect(0, barH, size.X, gtx.Dp(scrubHeight)))
}

func boolTo(b bool) (v unitDp) {
	if b {
		v = 1
	}
	return
}

// position is where playback is now, without asking anyone.
func (u *UI) position(now time.Time) int64 {
	st := &u.state
	pos := st.PositionMs
	if st.Status == core.StatusPlaying && st.PositionAt > 0 {
		pos += max(0, now.UnixMilli()-st.PositionAt)
	}
	if st.DurationMs > 0 {
		pos = min(pos, st.DurationMs)
	}
	return max(0, pos)
}

func (u *UI) drawScrubber(gtx C, r image.Rectangle) {
	st := &u.state
	pad, tw := gtx.Dp(16), gtx.Dp(46)
	now := time.Now()
	pos := u.position(now)
	if u.seeking >= 0 {
		pos = u.seeking
	}
	track := rect(r.Min.X+pad+tw, r.Min.Y, r.Dx()-2*(pad+tw), r.Dy())
	if st.Track == nil || st.DurationMs <= 0 {
		fillRound(gtx.Ops, u.th.track, rect(track.Min.X, r.Min.Y+(r.Dy()-gtx.Dp(4))/2, track.Dx(), gtx.Dp(4)), gtx.Dp(2))
		return
	}
	if st.CanSeek {
		v, active, done := u.slider(gtx, "tb/seek", track, float64(pos)/float64(st.DurationMs), false)
		if active {
			u.seeking = int64(v * float64(st.DurationMs))
			pos = u.seeking
		} else if done {
			ms := int64(v * float64(st.DurationMs))
			u.seeking = -1
			// Show the new place at once; the player confirms it.
			st.PositionMs, st.PositionAt = ms, now.UnixMilli()
			u.run(func() error { return u.b.Player.SeekTo(ms) })
		}
	} else {
		h := gtx.Dp(4)
		y := r.Min.Y + (r.Dy()-h)/2
		fillRound(gtx.Ops, u.th.track, rect(track.Min.X, y, track.Dx(), h), h)
		fillRound(gtx.Ops, u.th.trackFill, rect(track.Min.X, y, int(float64(track.Dx())*float64(pos)/float64(st.DurationMs)), h), h)
	}
	u.label(gtx, rect(r.Min.X+pad, r.Min.Y, tw, r.Dy()), caption, u.th.text2, clock(pos))
	u.labelAligned(gtx, rect(r.Max.X-pad-tw, r.Min.Y, tw, r.Dy()), caption, u.th.text2, "−"+clock(st.DurationMs-pos/1000*1000), text.End)
	if st.Status == core.StatusPlaying {
		// Draw again when the clock shows a new second or the bar has moved a
		// pixel, and no more than four times a second.
		next := time.Duration(1000-pos%1000) * time.Millisecond
		if px := time.Duration(st.DurationMs/int64(max(1, track.Dx()))) * time.Millisecond; px < next {
			next = max(px, 250*time.Millisecond)
		}
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(next)})
	}
}

// setVolume applies a volume at once on screen and sends only the newest
// value on, however fast the pointer moves.
func (u *UI) setVolume(v float64) {
	u.state.Volume, u.state.Muted = v, false
	u.volume.send(v, func(v float64) {
		u.run(func() error { return u.b.Player.SetVolume(v) })
	})
}

func (u *UI) shownVolume() float64 {
	if u.state.Muted {
		return 0
	}
	return u.state.Volume
}

// device is the output that plays now, or the chosen or default one.
func (u *UI) device() core.OutputDevice {
	if d := u.state.SignalPath.Device; d.ID != "" {
		return d
	}
	var def core.OutputDevice
	for _, d := range u.devices {
		if d.ID == u.settings.OutputDeviceID && d.ID != "" {
			return d
		}
		if d.IsDefault {
			def = d
		}
	}
	return def
}

func deviceIcon(kind string) string {
	switch kind {
	case "builtin":
		return "laptop"
	case "headphones", "bluetooth":
		return "headphones"
	case "usb":
		return "usb"
	case "hdmi":
		return "monitor"
	case "network":
		return "broadcast"
	}
	return "speaker-hifi"
}

// windowButtons draws minimise, maximise and close from the right edge and
// returns where the rest of the bar ends.
func (u *UI) windowButtons(gtx C, right, barH int) int {
	d, gap := gtx.Dp(24), gtx.Dp(8)
	for _, b := range []struct {
		id, tip string
		do      func()
	}{{"close", "Close", u.host.Close}, {"max", "Maximise", u.host.ToggleMaximise}, {"min", "Minimise", u.host.Minimise}} {
		right -= d
		r := rect(right, (barH-d)/2, d, d)
		if u.pressable(gtx, "win/"+b.id, r, b.tip, true, func(gtx C, t touch) {
			fillRound(gtx.Ops, u.th.fill2, image.Rectangle{Max: gtx.Constraints.Max}, d/2)
			u.wash(gtx, t, d/2, false)
			c := u.th.text
			if !u.focused {
				c = u.th.text3
			}
			drawWindowGlyph(gtx.Ops, b.id, d, float32(gtx.Dp(1))*1.3, c, u.maxed)
		}).clicked() {
			b.do()
		}
		right -= gap
	}
	return right - gtx.Dp(6)
}

func drawWindowGlyph(ops *op.Ops, id string, d int, width float32, c colorNRGBA, maxed bool) {
	k := d * 9 / 24
	r := rect((d-k)/2, (d-k)/2, k, k)
	line := func(a, b image.Point) {
		var p clip.Path
		p.Begin(ops)
		p.MoveTo(pt(a))
		p.LineTo(pt(b))
		paint.FillShape(ops, c, clip.Stroke{Path: p.End(), Width: width}.Op())
	}
	switch id {
	case "close":
		line(r.Min, r.Max)
		line(image.Pt(r.Min.X, r.Max.Y), image.Pt(r.Max.X, r.Min.Y))
	case "min":
		line(image.Pt(r.Min.X, d/2), image.Pt(r.Max.X, d/2))
	case "max":
		if maxed {
			o := k / 4
			strokeRound(ops, c, rect(r.Min.X, r.Min.Y+o, k-o, k-o), 1, width)
			line(image.Pt(r.Min.X+o, r.Min.Y), image.Pt(r.Max.X, r.Min.Y))
			line(image.Pt(r.Max.X, r.Min.Y), image.Pt(r.Max.X, r.Max.Y-o))
			return
		}
		strokeRound(ops, c, r, 1, width)
	}
}

// ---- notice ----

// drawNotice shows the last error over the content and returns its height.
func (u *UI) drawNotice(gtx C, r image.Rectangle) int {
	m, pad := gtx.Dp(12), gtx.Dp(12)
	inner := r.Dx() - 2*m
	textW := inner - gtx.Dp(76)
	call, size := u.layoutText(gtx, textW, body, u.th.text, u.notice, textOpts{lines: 3})
	h := size.Y + 2*gtx.Dp(8)
	u.box(gtx, rect(r.Min.X+m, r.Min.Y, inner, h), func(gtx C) {
		all := image.Rectangle{Max: gtx.Constraints.Max}
		semantic.LabelOp("Error: " + u.notice).Add(gtx.Ops)
		fillRound(gtx.Ops, u.th.dangerSoft, all, gtx.Dp(radiusM))
		u.icon(gtx, rect(pad, 0, gtx.Dp(18), h), "warning-circle", 17, u.th.danger)
		func() {
			defer op.Offset(image.Pt(gtx.Dp(38), (h-size.Y)/2)).Push(gtx.Ops).Pop()
			call.Add(gtx.Ops)
		}()
		b := gtx.Dp(24)
		if u.iconButton(gtx, "notice/x", rect(inner-b-gtx.Dp(6), (h-b)/2, b, b), "x", 13, "Dismiss", true, false) {
			u.notice = ""
		}
	})
	return h + gtx.Dp(8)
}

// ---- common pieces ----

// empty is the centred message of a view without content. It returns true
// when its button was pressed.
func (u *UI) empty(gtx C, icon, title, detail, action string) bool {
	size := gtx.Constraints.Max
	w := min(gtx.Dp(340), size.X-gtx.Dp(32))
	x, y := (size.X-w)/2, max(gtx.Dp(24), size.Y*2/5-gtx.Dp(90))
	u.icon(gtx, rect(x, y, w, gtx.Dp(48)), icon, 44, u.th.text3)
	y += gtx.Dp(62)
	y += u.paragraph(gtx, rect(x, y, w, 0), title2, u.th.text, title, text.Middle) + gtx.Dp(6)
	y += u.paragraph(gtx, rect(x, y, w, 0), body, u.th.text2, detail, text.Middle) + gtx.Dp(18)
	if action == "" {
		return false
	}
	bw := u.buttonWidth(gtx, action, "")
	return u.button(gtx, "empty/"+action, rect((size.X-bw)/2, y, bw, gtx.Dp(32)), action, "", buttonProminent, true)
}

// heading draws a view's large title and count, and returns their height.
func (u *UI) heading(gtx C, x, y, w int, title, detail string) int {
	u.label(gtx, rect(x, y+gtx.Dp(18), w, gtx.Dp(34)), largeTitle, u.th.text, title)
	if detail != "" {
		u.label(gtx, rect(x, y+gtx.Dp(52), w, gtx.Dp(20)), body, u.th.text2, detail)
	}
	return gtx.Dp(84)
}
