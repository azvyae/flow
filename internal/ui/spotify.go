package ui

import (
	"cmp"
	"fmt"
	"image"
	"io"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/widget"

	"github.com/azvyae/flow/internal/core"
)

const (
	spotifyHome      = "https://open.spotify.com/"
	spotifyDashboard = "https://developer.spotify.com/dashboard"
	spotifyDownloads = "https://developer.spotify.com/documentation/soloist/reference/downloads-and-updates"
	spotifyRedirect  = "http://127.0.0.1:19836/callback"
	spotifyPageSize  = 20
)

func init() {
	views["spotify/setup"] = (*UI).spotifySetupView
	for i, name := range []string{"spotify/albums", "spotify/songs", "spotify/playlists"} {
		views[name] = func(u *UI, gtx C, _ string) { u.spotifyCollection(gtx, i) }
	}
}

func (u *UI) openExternal(url string) {
	if u.b.OpenURL != nil {
		u.run(func() error { return u.b.OpenURL(url) })
	}
}

func (u *UI) spotifyMark(gtx C, id string, r image.Rectangle, url string) {
	// The visible mark reserves half an icon height of clear space on each side.
	var width, height, originX, originY float32 = 823.46, 225.25, 0, 0
	scale := max(float32(gtx.Dp(70))/800, float32(gtx.Dp(21))/218.8)
	fits := func() bool {
		return float32(r.Dx()) >= (width+218.8)*scale && float32(r.Dy()) >= (height+218.8)*scale
	}
	iconOnly := !fits()
	if iconOnly {
		width, height, originX, originY = 218.8, 218.8, 11.75, 3.2
		scale = float32(gtx.Dp(21)) / width
		if !fits() {
			return
		}
	}
	if u.pressable(gtx, id, r, "Open Spotify", u.b.OpenURL != nil, func(gtx C, t touch) {
		u.wash(gtx, t, gtx.Dp(radiusS), false)
		colour := grey(0, 1)
		if u.th.dark {
			colour = grey(255, 1)
		}
		x := (float32(r.Dx())-width*scale)/2 - originX*scale
		y := (float32(r.Dy())-height*scale)/2 - originY*scale
		defer op.Affine(f32.AffineId().Offset(f32.Pt(x, y))).Push(gtx.Ops).Pop()
		paths := spotifyLogo
		if iconOnly {
			paths = paths[:1]
		}
		for _, path := range paths {
			fillPath(gtx.Ops, path, scale, colour)
		}
	}).clicked() {
		u.openExternal(cmp.Or(url, spotifyHome))
	}
	u.tip(gtx, id, r, "Open Spotify")
}

type spotifySetupState struct {
	client, path, device, apiKey widget.Editor
	saved                        core.SpotifyConfig
	initialized                  bool
	height                       int
	busy, feedback, failure      string
	cancelled                    bool
}

func spotifyAccount(s core.SpotifyStatus) string {
	if !s.LoggedIn {
		return "Connect Spotify"
	}
	if s.User != nil && s.User.DisplayName != "" {
		return "Signed in as " + s.User.DisplayName
	}
	return "Signed in to Spotify"
}

// The service words account and configuration errors for the reader. Soloist
// diagnostics can include process output, so keep those messages actionable.
func spotifyStatusMessage(status core.SpotifyStatus) string {
	msg := status.Error
	if !strings.HasPrefix(msg, "Soloist stopped (exit code") && !strings.HasPrefix(msg, "Soloist could not be started:") {
		return msg
	}
	detail := strings.ToLower(msg)
	switch {
	case strings.Contains(detail, "api key"), strings.Contains(detail, "api_key"):
		return "Soloist could not use its API key. Save a valid key in Spotify Setup, then retry Soloist."
	case strings.Contains(detail, "permission denied"), strings.Contains(detail, "cannot be run"):
		return "Flow could not run the selected Soloist file. Choose an executable build for this system."
	default:
		return "Soloist could not start. Check the selected build and API key, then retry Soloist."
	}
}

func (s *spotifySetupState) config() core.SpotifyConfig {
	return core.SpotifyConfig{
		ClientID: strings.TrimSpace(s.client.Text()), SoloistPath: strings.TrimSpace(s.path.Text()),
		DeviceName: cmp.Or(strings.TrimSpace(s.device.Text()), "Flow"),
	}
}

func (u *UI) spotifyWork(busy, success, failure string, work func() error, after func()) {
	s := &u.spotifySetup
	if s.busy != "" {
		return
	}
	s.busy, s.feedback, s.failure, s.cancelled = busy, "", "", false
	u.run(func() error {
		err := work()
		u.post(func() {
			s.busy = ""
			switch {
			case s.cancelled:
				s.feedback = "Sign-in cancelled."
			case err != nil:
				s.failure = cmp.Or(failure, err.Error())
			default:
				s.feedback = success
				if after != nil {
					after()
				}
			}
		})
		return nil
	})
}

func (u *UI) spotifyDisconnect() {
	u.spotifyWork("Disconnecting…", "Disconnected from Spotify.", "", u.b.Spotify.Logout, nil)
}

func (u *UI) clearSpotifyKey() {
	s := &u.spotifySetup
	if s.apiKey.Len() > 0 {
		s.apiKey = widget.Editor{Mask: '•'}
	}
}

func (u *UI) spotifySetupView(gtx C, _ string) {
	s, st := &u.spotifySetup, u.spotify
	if !s.initialized {
		s.saved = core.SpotifyConfig{ClientID: st.ClientID, SoloistPath: st.SoloistPath, DeviceName: cmp.Or(st.DeviceName, "Flow")}
		s.client.SetText(s.saved.ClientID)
		s.path.SetText(s.saved.SoloistPath)
		s.device.SetText(s.saved.DeviceName)
		s.apiKey.Mask = '•'
		s.initialized = true
	}
	size := gtx.Constraints.Max
	x, top := gtx.Dp(24), gtx.Dp(64)
	u.label(gtx, rect(x, gtx.Dp(10), size.X-2*x-gtx.Dp(106), gtx.Dp(46)), largeTitle, u.th.text, "Spotify Setup")
	u.spotifyMark(gtx, "setup/mark", rect(size.X-x-gtx.Dp(102), gtx.Dp(8), gtx.Dp(102), gtx.Dp(48)), spotifyHome)
	if message := cmp.Or(s.failure, s.busy, s.feedback); message != "" {
		c := u.th.text2
		if s.failure != "" {
			c = u.th.danger
		}
		top += u.paragraph(gtx, rect(x, top, size.X-2*x, 0), callout, c, message, text.Start) + gtx.Dp(9)
	}
	if message := spotifyStatusMessage(st); message != "" {
		top += u.paragraph(gtx, rect(x, top, size.X-2*x, 0), callout, u.th.caution, message, text.Start) + gtx.Dp(9)
	}
	if s.busy == "Waiting for sign-in in your browser…" && !s.cancelled {
		u.settingsButton(gtx, x, top, "setup/cancel-login", "Cancel Sign-In", "", true, func() {
			s.cancelled = true
			u.run(u.b.Spotify.Logout)
		})
		top += gtx.Dp(36)
	}
	u.scroll(gtx, "spotify/setup", rect(0, top, size.X, size.Y-top), s.height, func(gtx C, off int) {
		w := min(gtx.Dp(624), size.X-2*x)
		u.box(gtx, rect(x, -off, w, max(s.height, size.Y)), func(gtx C) {
			h := u.drawSpotifySetup(gtx, w)
			if h != s.height {
				s.height = h
				gtx.Execute(op.InvalidateCmd{})
			}
		})
	})
}

func (u *UI) drawSpotifySetup(gtx C, w int) int {
	s, st := &u.spotifySetup, u.spotify
	y := gtx.Dp(4)
	para := func(str string) {
		y += u.paragraph(gtx, rect(0, y, w, 0), body, u.th.text2, str, text.Start) + gtx.Dp(9)
	}
	section := func(title string) {
		y += gtx.Dp(10)
		fillRect(gtx.Ops, u.th.separator, rect(0, y, w, gtx.Dp(1)))
		y += gtx.Dp(9)
		u.label(gtx, rect(0, y, w, gtx.Dp(28)), title2, u.th.text, title)
		y += gtx.Dp(33)
	}
	field := func(label, hint string, e *widget.Editor, width int) {
		u.label(gtx, rect(0, y, w, gtx.Dp(21)), headline, u.th.text, label)
		y += gtx.Dp(23)
		u.field(gtx, rect(0, y, width, gtx.Dp(30)), e, cmp.Or(hint, label), "")
	}
	link := func(id, label, url string) {
		u.settingsButton(gtx, 0, y, id, label, "arrow-square-out", true, func() { u.openExternal(url) })
		y += gtx.Dp(38)
	}
	action := func(id, label string, enabled bool, work func()) {
		u.settingsButton(gtx, 0, y, id, label, "", enabled && s.busy == "", work)
		y += gtx.Dp(36)
	}

	para("Spotify playback requires Spotify Premium and your own copy of Spotify Soloist.")
	section("Configuration")
	para("Create an app in the Spotify Developer Dashboard and register this redirect URI.")
	copyWidth := u.buttonWidth(gtx, "Copy", "")
	u.label(gtx, rect(0, y, w-copyWidth-gtx.Dp(8), gtx.Dp(28)), bodyMedium, u.th.text, spotifyRedirect)
	if u.button(gtx, "setup/copy", rect(w-copyWidth, y, copyWidth, gtx.Dp(28)), "Copy", "", buttonNormal, true) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(spotifyRedirect))})
		s.feedback = "Redirect URI copied."
	}
	y += gtx.Dp(35)
	link("setup/dashboard", "Open Developer Dashboard", spotifyDashboard)
	field("Client ID", "", &s.client, w)
	y += gtx.Dp(38)
	pickWidth := u.buttonWidth(gtx, "Choose…", "")
	field("Soloist executable", "Search PATH automatically", &s.path, w-pickWidth-gtx.Dp(8))
	if u.button(gtx, "setup/pick", rect(w-pickWidth, y, pickWidth, gtx.Dp(30)), "Choose…", "", buttonNormal, s.busy == "") {
		var path string
		u.spotifyWork("Choosing Soloist…", "", "", func() error {
			var err error
			path, err = u.b.Spotify.PickSoloist()
			return err
		}, func() {
			if path != "" {
				s.path.SetText(path)
			}
		})
	}
	y += gtx.Dp(38)
	para("Download and extract Soloist for your system. Builds expire 90 days after they are built.")
	link("setup/download", "Soloist Downloads", spotifyDownloads)
	field("Spotify Connect device name", "Flow", &s.device, w)
	y += gtx.Dp(38)
	cfg := s.config()
	dirty := cfg != s.saved
	action("setup/save", "Save Settings", dirty, func() {
		u.spotifyWork("Saving settings…", "Spotify settings saved.", "Flow could not save Spotify settings. Check that its settings folder is writable.", func() error {
			_, err := u.b.Spotify.Configure(cfg)
			return err
		}, func() { s.saved = cfg })
	})

	section("Soloist API Key")
	para("Generate a private API key in the Spotify Developer Dashboard. Soloist stores the key in its own data directory.")
	link("setup/key-dashboard", "Open Soloist API Keys", spotifyDashboard+"/soloist")
	saveWidth := u.buttonWidth(gtx, "Save API Key", "")
	field("API key", "", &s.apiKey, w-saveWidth-gtx.Dp(8))
	if u.button(gtx, "setup/save-key", rect(w-saveWidth, y, saveWidth, gtx.Dp(30)), "Save API Key", "", buttonNormal, s.busy == "" && st.SoloistFound && !dirty && strings.TrimSpace(s.apiKey.Text()) != "") {
		secret := strings.TrimSpace(s.apiKey.Text())
		s.apiKey = widget.Editor{Mask: '•'}
		u.spotifyWork("Saving API key…", "API key saved in Soloist.", "Soloist could not save the API key. Check the selected build and the key, then try again.", func() error {
			return u.b.Spotify.SetupSoloistAPIKey(secret)
		}, nil)
	}
	y += gtx.Dp(38)

	section("Spotify Account")
	if st.LoggedIn {
		para(spotifyAccount(st) + ".")
		if !u.spotifyCanPlay() {
			para("Spotify playback requires Spotify Premium.")
		}
		action("setup/disconnect", "Disconnect", true, u.spotifyDisconnect)
		link("setup/access", "Manage Spotify App Access", "https://www.spotify.com/account/apps/")
		para("Disconnect removes Flow’s sign-in token. Soloist keeps its Spotify Connect session. To revoke access, remove the app from your Spotify account.")
	} else {
		para("Sign in to browse Spotify. Spotify may ask you to approve access again after six months.")
		para("Spotify receives your searches and playback requests. Flow keeps your sign-in token in the system keychain.")
		link("setup/privacy-spotify", "Spotify Privacy Policy", "https://www.spotify.com/legal/privacy-policy/")
		link("setup/privacy-flow", "Flow Privacy Policy", flowRepo+"/blob/main/PRIVACY.md")
		action("setup/sign-in", "Sign In", st.Configured && !dirty, func() {
			u.spotifyWork("Waiting for sign-in in your browser…", "Signed in to Spotify.", "", u.b.Spotify.Login, nil)
		})
	}

	section("Soloist Player")
	soloist := "Soloist was not found."
	if st.SoloistRunning {
		soloist = "Soloist is running."
	} else if st.SoloistFound {
		soloist = "Soloist is stopped."
	}
	if st.SoloistVersion != "" {
		soloist += " Version " + st.SoloistVersion + "."
	}
	if st.SoloistExpiresAt > 0 {
		expiry := time.UnixMilli(st.SoloistExpiresAt)
		when := "expires"
		if !gtx.Now.Before(expiry) {
			when = "expired"
		}
		soloist += " This build " + when + " on " + expiry.Format("January 2, 2006") + "."
	}
	para(soloist)
	device := "“" + cmp.Or(st.DeviceName, "Flow") + "”"
	if st.DeviceActive {
		para(device + " is the active Spotify Connect device.")
	} else if st.DeviceLoggedIn {
		para(device + " is paired with Spotify Connect.")
	} else {
		para("Once Soloist is running, open Spotify on a device on the same network and select " + device + " in the device picker.")
	}
	action("setup/retry", "Retry Soloist", st.LoggedIn && !dirty, func() {
		u.spotifyWork("Retrying Soloist…", "Requested a Soloist restart.", "", func() error {
			u.b.Spotify.RetrySoloist()
			return nil
		}, nil)
	})
	return y + gtx.Dp(8)
}

type spotifyCollectionState struct {
	offset, retry int
	page          resource[spotifyCollectionPage]
}

type spotifyCollectionPage struct {
	rows  []spotifyCollectionRow
	total int
}

type spotifyCollectionRow struct {
	id, title, detail, art, url string
	track                       *core.Track
	album                       *core.Album
}

func (u *UI) spotifyCollection(gtx C, kind int) {
	page := &u.spotifyPages[kind]
	title := [...]string{"Saved Albums", "Liked Songs", "Playlists"}[kind]
	url := spotifyHome + "collection/" + [...]string{"albums", "tracks", "playlists"}[kind]
	size := gtx.Constraints.Max
	pad := gtx.Dp(24)
	w := size.X - 2*pad
	u.label(gtx, rect(pad, gtx.Dp(10), w-gtx.Dp(108), gtx.Dp(44)), largeTitle, u.th.text, title)
	u.spotifyMark(gtx, "collection/mark", rect(size.X-pad-gtx.Dp(102), gtx.Dp(8), gtx.Dp(102), gtx.Dp(48)), url)
	if !u.spotify.LoggedIn {
		if u.empty(gtx, "plugs-connected", "Connect Spotify", "Sign in to see your Spotify collection.", "Open Spotify Setup") {
			u.goTo("spotify/setup", "")
		}
		return
	}
	offset := page.offset
	k := fmt.Sprintf("%d/%d/%d", u.spotifySession, offset, page.retry)
	if k != page.page.key {
		page.page.ready = false
		load(u, &page.page, k, func() (spotifyCollectionPage, error) { return u.fetchSpotifyCollection(kind, offset) })
	}
	if !page.page.ready {
		u.label(gtx, rect(pad, gtx.Dp(62), w, gtx.Dp(28)), body, u.th.text2, "Loading "+title+"…")
		return
	}
	if err := page.page.err; err != nil {
		if u.empty(gtx, "warning", "Could not load "+title, err.Error(), "Try Again") {
			page.retry++
		}
		return
	}
	data := page.page.val
	top := gtx.Dp(64)
	if kind == 1 && len(data.rows) > 0 {
		w := u.buttonWidth(gtx, "Play", "play-fill")
		if u.button(gtx, "collection/play", rect(pad, top, w, gtx.Dp(30)), "Play", "play-fill", buttonProminent, u.spotifyCanPlay()) {
			u.playSpotifyTrack("")
		}
		top += gtx.Dp(40)
	}
	y := size.Y - gtx.Dp(40)
	footer := gtx.Dp(49)
	linkY := y
	if w < gtx.Dp(470) && (offset > 0 || data.total > spotifyPageSize) {
		y -= gtx.Dp(34)
		footer += gtx.Dp(34)
	}
	if offset > 0 || data.total > spotifyPageSize {
		x := u.settingsButton(gtx, pad, y, "collection/prev", "Previous Page", "", offset > 0, func() { page.offset -= spotifyPageSize })
		pageLabel := fmt.Sprintf("Page %d", offset/spotifyPageSize+1)
		tw := u.textWidth(gtx, body, pageLabel) + gtx.Dp(12)
		u.label(gtx, rect(x, y, tw, gtx.Dp(28)), body, u.th.text2, pageLabel)
		u.settingsButton(gtx, x+tw, y, "collection/next", "Next Page", "", offset+spotifyPageSize < data.total, func() { page.offset += spotifyPageSize })
	}
	if u.button(gtx, "collection/open", rect(size.X-pad-gtx.Dp(116), linkY, gtx.Dp(116), gtx.Dp(28)), "Open Spotify", "", buttonPlain, true) {
		u.openExternal(url)
	}
	if len(data.rows) == 0 {
		u.label(gtx, rect(pad, top, w, gtx.Dp(28)), body, u.th.text2, "No items on this page")
		return
	}
	area := rect(pad, top, w, size.Y-top-footer)
	rowHeight := gtx.Dp(56)
	scrollID := "collection/" + title
	if s := u.scrolls[scrollID]; s != nil && offset != page.offset {
		s.off = 0
	}
	if kind == 0 {
		u.spotifyAlbumGrid(gtx, area, scrollID, data.rows)
		return
	}
	u.scroll(gtx, scrollID, area, len(data.rows)*rowHeight, func(gtx C, off int) {
		for i, row := range data.rows {
			yy := i*rowHeight - off
			if yy+rowHeight > 0 && yy < area.Dy() {
				u.spotifyCollectionRow(gtx, rect(0, yy, w-gtx.Dp(12), rowHeight), i, row)
			}
		}
	})
}

func (u *UI) fetchSpotifyCollection(kind, offset int) (spotifyCollectionPage, error) {
	var out spotifyCollectionPage
	s := u.b.Spotify
	switch kind {
	case 0:
		p, err := s.SavedAlbums(offset, spotifyPageSize)
		out.total = p.Total
		for _, a := range p.Items {
			out.rows = append(out.rows, spotifyCollectionRow{id: a.ID, title: a.Title, detail: artists(a.Artists), art: a.ArtworkURL, url: a.ExternalURL, album: &a})
		}
		return out, err
	case 1:
		p, err := s.SavedTracks(offset, spotifyPageSize)
		out.total = p.Total
		for _, t := range p.Items {
			out.rows = append(out.rows, spotifyCollectionRow{id: t.ID, title: t.Title, detail: join(" · ", artists(t.Artists), t.Album.Title), art: t.ArtworkURL, url: t.ExternalURL, track: &t})
		}
		return out, err
	default:
		p, err := s.Playlists(offset, spotifyPageSize)
		out.total = p.Total
		for _, p := range p.Items {
			out.rows = append(out.rows, spotifyCollectionRow{id: p.ID, title: p.Name, detail: join(" · ", p.Owner, count(p.TrackCount, "track")), art: p.ArtworkURL, url: p.ExternalURL})
		}
		return out, err
	}
}

func (u *UI) spotifyCanPlay() bool {
	if u.spotify.User == nil {
		return true
	}
	return u.spotify.User.Product == "" || u.spotify.User.Product == "premium"
}

func (u *UI) playSpotifyTrack(id string) {
	u.run(func() error { return u.b.Player.Play(core.PlayRequest{ContextID: "spotify:collection", TrackID: id}) })
}

func (u *UI) spotifyCollectionRow(gtx C, r image.Rectangle, index int, row spotifyCollectionRow) {
	id := fmt.Sprintf("collection/item/%d/%s", index, row.id)
	name, sub := row.title, row.detail
	glyph := "playlist"
	if row.track != nil {
		glyph = "music-note"
		if row.track.Explicit {
			name += ", explicit"
		}
	}
	item := rect(r.Min.X, r.Min.Y, r.Dx()-gtx.Dp(42), r.Dy())
	canOpen := row.track == nil || (row.track.Playable && u.spotifyCanPlay())
	t := u.pressable(gtx, id, item, join(", ", name, sub), canOpen, func(gtx C, t touch) {
		u.wash(gtx, t, gtx.Dp(radiusM), false)
		u.cover(gtx, rect(gtx.Dp(4), gtx.Dp(6), gtx.Dp(44), gtx.Dp(44)), row.art, core.SourceSpotify, glyph)
		textWidth := item.Dx() - gtx.Dp(60)
		if row.track != nil {
			u.labelAligned(gtx, rect(item.Dx()-gtx.Dp(50), 0, gtx.Dp(44), item.Dy()), callout, u.th.text2, clock(row.track.DurationMs), text.End)
			textWidth -= gtx.Dp(54)
		}
		title := rect(gtx.Dp(59), gtx.Dp(7), textWidth, gtx.Dp(22))
		c := u.th.text
		if row.track != nil {
			if now := u.state.Track; now != nil && now.ID == row.id {
				c = u.th.accentText
			}
			if row.track.Explicit {
				title.Max.X -= gtx.Dp(22)
				badgeX := title.Min.X + min(u.textWidth(gtx, headline, row.title), title.Dx()) + gtx.Dp(5)
				badge := rect(badgeX, title.Min.Y+gtx.Dp(3), gtx.Dp(16), gtx.Dp(16))
				fillRound(gtx.Ops, u.th.fill2, badge, gtx.Dp(3))
				u.labelAligned(gtx, badge, captionB, u.th.text2, "E", text.Middle)
			}
		}
		u.label(gtx, title, headline, c, row.title)
		u.label(gtx, rect(gtx.Dp(59), gtx.Dp(29), textWidth, gtx.Dp(20)), callout, u.th.text2, sub)
	})
	u.tip(gtx, id, item, join(" · ", row.title, sub))
	if row.track == nil && t.clicked() {
		u.goTo("playlist", row.id)
	} else if row.track != nil {
		if t.menu {
			var play func()
			if canOpen {
				play = func() { u.playSpotifyTrack(row.id) }
			}
			u.trackActions([]core.Track{*row.track}, "spotify:collection", play, true, menuItem{})
		} else if t.clicked() {
			u.playSpotifyTrack(row.id)
		}
	}
	u.spotifyItemLink(gtx, id, rect(r.Max.X-gtx.Dp(36), r.Min.Y+gtx.Dp(12), gtx.Dp(32), gtx.Dp(32)), row.url)
	fillRect(gtx.Ops, u.th.separator, rect(r.Min.X, r.Max.Y-gtx.Dp(1), r.Dx(), gtx.Dp(1)))
}

func (u *UI) spotifyItemLink(gtx C, id string, r image.Rectangle, url string) {
	if url != "" && u.iconButton(gtx, id+"/spotify", r, "arrow-square-out", 15, "Open Spotify", true, false) {
		u.openExternal(url)
	}
}

func (u *UI) spotifyAlbumGrid(gtx C, area image.Rectangle, id string, rows []spotifyCollectionRow) {
	gap := gtx.Dp(16)
	cols := max(1, (area.Dx()+gap)/(gtx.Dp(176)+gap))
	cell := (area.Dx()+gap)/cols - gap
	art := min(cell, gtx.Dp(206))
	height := art + gtx.Dp(58)
	u.scroll(gtx, id, area, ((len(rows)+cols-1)/cols)*height, func(gtx C, off int) {
		for i, a := range rows {
			y := (i/cols)*height - off
			if y+height <= 0 || y >= area.Dy() {
				continue
			}
			x := (i % cols) * (cell + gap)
			itemID := fmt.Sprintf("collection/album/%d/%s", i, a.id)
			cover := rect(x, y, art, art)
			t := u.pressable(gtx, itemID+"/art", cover, a.title, true, func(gtx C, _ touch) {
				u.cover(gtx, rect(0, 0, art, art), a.art, core.SourceSpotify, "vinyl-record")
			})
			if t.menu && a.album != nil {
				u.albumMenu(*a.album)
			} else if t.clicked() {
				u.goTo("album", a.id)
			}
			r := rect(x, y+art, art-gtx.Dp(28), gtx.Dp(42))
			if u.pressable(gtx, itemID, r, join(", ", a.title, a.detail), true, func(gtx C, t touch) {
				c := u.th.text
				if t.hover {
					c = u.th.accentText
				}
				u.label(gtx, rect(0, gtx.Dp(3), r.Dx(), gtx.Dp(20)), headline, c, a.title)
				u.label(gtx, rect(0, gtx.Dp(23), r.Dx(), gtx.Dp(18)), callout, u.th.text2, a.detail)
			}).clicked() {
				u.goTo("album", a.id)
			}
			u.tip(gtx, itemID, r, join(" · ", a.title, a.detail))
			u.spotifyItemLink(gtx, itemID, rect(x+art-gtx.Dp(27), y+art+gtx.Dp(3), gtx.Dp(27), gtx.Dp(27)), a.url)
		}
	})
}

// The supplied black and white Spotify logos share these exact path strings.
var spotifyLogo = [][]segment{
	parsePath(`m125.52,3.31C65.14.91,14.26,47.91,11.86,108.29c-2.4,60.38,44.61,111.26,104.98,113.66,60.38,2.4,111.26-44.6,113.66-104.98C232.89,56.59,185.89,5.7,125.52,3.31Zm46.18,160.28c-1.36,2.4-4.01,3.6-6.59,3.24-.79-.11-1.58-.37-2.32-.79-14.46-8.23-30.22-13.59-46.84-15.93-16.62-2.34-33.25-1.53-49.42,2.4-3.51.85-7.04-1.3-7.89-4.81-.85-3.51,1.3-7.04,4.81-7.89,17.78-4.32,36.06-5.21,54.32-2.64,18.26,2.57,35.58,8.46,51.49,17.51,3.13,1.79,4.23,5.77,2.45,8.91Zm14.38-28.72c-2.23,4.12-7.39,5.66-11.51,3.43-16.92-9.15-35.24-15.16-54.45-17.86-19.21-2.7-38.47-1.97-57.26,2.16-1.02.22-2.03.26-3.01.12-3.41-.48-6.33-3.02-7.11-6.59-1.01-4.58,1.89-9.11,6.47-10.12,20.77-4.57,42.06-5.38,63.28-2.4,21.21,2.98,41.46,9.62,60.16,19.74,4.13,2.23,5.66,7.38,3.43,11.51Zm15.94-32.38c-2.1,4.04-6.47,6.13-10.73,5.53-1.15-.16-2.28-.52-3.37-1.08-19.7-10.25-40.92-17.02-63.07-20.13-22.15-3.11-44.42-2.45-66.18,1.97-5.66,1.15-11.17-2.51-12.32-8.16-1.15-5.66,2.51-11.17,8.16-12.32,24.1-4.89,48.74-5.62,73.25-2.18,24.51,3.44,47.99,10.94,69.81,22.29,5.12,2.66,7.11,8.97,4.45,14.09Z`),
	parsePath(`m318.54,169.81c-18.87,0-35.07-6.53-41.84-13.95-.64-.73-.73-1.13-.73-2.02v-22.09c0-1.05.89-1.45,1.61-.56,8.14,10.16,25.48,18.46,39.67,18.46,11.29,0,18.87-3.06,18.87-13.06,0-5.97-2.82-9.84-18.22-14.19l-8.87-2.5c-20.56-5.8-33.06-12.66-33.06-32.33,0-17.41,16.12-32.73,43.05-32.73,13.22,0,26.36,4.11,33.94,9.76.64.48.89.97.89,1.85v20.08c0,1.37-1.13,1.77-2.18.89-6.13-5.08-17.98-11.93-32.01-11.93s-20.64,6.29-20.64,12.09c0,6.13,4.27,7.82,19.51,12.34l7.58,2.26c23.46,7.01,33.06,16.85,33.06,33.14,0,20.96-17.41,34.51-40.63,34.51Zm164.39-42.09c0-12.82,8.87-22.33,21.37-22.33s21.28,9.51,21.28,22.33-8.87,22.33-21.28,22.33-21.37-9.51-21.37-22.33Zm21.28,42.09c26.04,0,44.18-18.62,44.18-42.09s-18.14-42.09-44.18-42.09-44.1,18.46-44.1,42.09,17.98,42.09,44.1,42.09Zm157.22-89.01v6.77h-13.71c-.73,0-1.13.4-1.13,1.13v16.12c0,.73.4,1.13,1.13,1.13h13.71v60.79c0,.73.4,1.13,1.13,1.13h20.64c.73,0,1.13-.4,1.13-1.13v-60.79h17.66l25.64,55.71-13.79,30.31c-.4.89.08,1.29.89,1.29h22.01c.73,0,1.05-.16,1.37-.89l45.55-103.52c.32-.73-.08-1.29-.89-1.29h-20.64c-.73,0-1.05.16-1.37.89l-20.8,49.99-20.88-49.99c-.32-.73-.64-.89-1.37-.89h-33.38v-5.32c0-8.71,5.89-12.74,13.46-12.74,4.51,0,9.43,2.34,12.9,4.43.81.48,1.37-.08,1.05-.81l-7.26-17.33c-.24-.56-.56-.89-1.13-1.21-3.55-1.85-9.35-3.47-15-3.47-17.09,0-26.93,13.06-26.93,29.67Zm-243,88.52c20.64,0,35.47-17.82,35.47-41.76s-15-41.44-35.64-41.44c-15.32,0-24.19,9.35-29.35,18.7v-16.12c0-.73-.4-1.13-1.13-1.13h-20.24c-.73,0-1.13.4-1.13,1.13v103.44c0,.73.4,1.13,1.13,1.13h20.24c.73,0,1.13-.4,1.13-1.13v-41.36c5.16,9.35,13.87,18.54,29.51,18.54Zm172.21-.32c6.77,0,13.3-1.77,17.17-4.03.56-.32.64-.64.64-1.21v-15.32c0-.81-.4-1.05-1.13-.64-2.34,1.29-5.4,2.34-9.59,2.34-6.61,0-10.8-3.87-10.8-12.42v-31.77h20.16c.73,0,1.13-.4,1.13-1.13v-16.12c0-.73-.4-1.13-1.13-1.13h-20.16v-21.04c0-.89-.56-1.37-1.37-.73l-36.04,28.38c-.48.4-.64.81-.64,1.45v9.19c0,.73.4,1.13,1.13,1.13h14.03v35.15c0,19.03,10.96,27.9,26.61,27.9Zm23.3-105.29c0,7.26,5.64,12.74,13.38,12.74s13.54-5.48,13.54-12.74-5.64-12.74-13.54-12.74-13.38,5.48-13.38,12.74Zm3.14,104.17h20.64c.73,0,1.13-.4,1.13-1.13v-78.04c0-.73-.4-1.13-1.13-1.13h-20.64c-.73,0-1.13.4-1.13,1.13v78.04c0,.73.4,1.13,1.13,1.13Zm-228.65-40.47c3.71-12.42,12.25-21.93,23.86-21.93s18.7,8.38,18.7,22.09-7.66,22.25-18.7,22.25-20.16-10.64-23.86-22.41Z`),
	parsePath(`m810.1,92.31c-1.06-1.83-2.53-3.26-4.41-4.3-1.88-1.03-3.98-1.55-6.32-1.55s-4.44.52-6.32,1.55c-1.88,1.04-3.35,2.47-4.41,4.3-1.06,1.83-1.59,3.9-1.59,6.21s.53,4.34,1.59,6.17c1.06,1.83,2.53,3.26,4.41,4.3,1.88,1.04,3.98,1.55,6.32,1.55s4.44-.52,6.32-1.55,3.35-2.47,4.41-4.3c1.06-1.83,1.59-3.88,1.59-6.17s-.53-4.38-1.59-6.21Zm-1.93,11.36c-.86,1.52-2.06,2.7-3.59,3.56-1.53.85-3.27,1.28-5.2,1.28s-3.72-.43-5.25-1.28c-1.53-.85-2.72-2.04-3.57-3.56-.85-1.51-1.27-3.23-1.27-5.15s.42-3.63,1.27-5.13c.85-1.5,2.04-2.68,3.57-3.53,1.53-.85,3.28-1.28,5.25-1.28s3.67.43,5.2,1.28c1.53.85,2.73,2.04,3.59,3.56.86,1.52,1.29,3.23,1.29,5.15s-.43,3.59-1.29,5.11Z`),
	parsePath(`m803.56,98.29c.82-.6,1.23-1.4,1.23-2.39s-.4-1.83-1.2-2.43c-.8-.6-1.96-.9-3.48-.9h-5.36v11.2h2.59v-4.45h1.41l3.41,4.45h3.18l-3.73-4.72c.79-.15,1.46-.4,1.96-.77Zm-3.86-.99h-2.36v-2.74h2.45c.73,0,1.29.11,1.68.34.39.23.59.58.59,1.06,0,.45-.21.79-.61,1.01-.41.23-.99.34-1.75.34Z`),
}
