package ui

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/op"

	"github.com/azvyae/flow/internal/core"
)

func init() { views["search"] = (*UI).searchView }

type searchState struct {
	query          string
	start          time.Time
	serial         int
	active         int
	move           int
	enter          bool
	local, spotify resource[core.SearchResults]
}

func (u *UI) searchKeys(gtx C) {
	if u.here().view != "search" || u.pop != nil || u.dialog != nil || !gtx.Focused(&u.search) {
		return
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &u.search, Name: key.NameUpArrow},
			key.Filter{Focus: &u.search, Name: key.NameDownArrow},
			key.Filter{Focus: &u.search, Name: key.NameReturn},
			key.Filter{Focus: &u.search, Name: key.NameEnter},
		)
		if !ok {
			return
		}
		e := ev.(key.Event)
		if e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameUpArrow:
			u.results.move--
		case key.NameDownArrow:
			u.results.move++
		default:
			u.results.enter = true
		}
	}
}

type searchRow struct {
	group, title, detail, art, glyph string
	track                            *core.Track
	album                            *core.Album
	playlist                         *core.Playlist
	src                              core.Source
	open                             func()
}

func (u *UI) searchView(gtx C, _ string) {
	s := &u.results
	q := strings.TrimSpace(u.search.Text())
	if s.query != q {
		s.query, s.start, s.active = q, gtx.Now, -1
		s.serial++
		s.local, s.spotify = resource[core.SearchResults]{}, resource[core.SearchResults]{}
		if sc := u.scrolls["search"]; sc != nil {
			sc.off = 0
		}
	}
	if q == "" {
		u.empty(gtx, "magnifying-glass", "Search your music", "Type a title, an artist or an album.", "")
		return
	}
	until := s.start.Add(200 * time.Millisecond)
	if gtx.Now.Before(until) {
		gtx.Execute(op.InvalidateCmd{At: until})
	} else {
		loadDetail(u, &s.local, fmt.Sprint(s.serial, "/", u.revision), func() (core.SearchResults, error) { return u.b.Library.Search(q, 8) })
		if u.spotify.LoggedIn {
			loadDetail(u, &s.spotify, u.detailKey(fmt.Sprint("spotify:search:", s.serial)), func() (core.SearchResults, error) { return u.b.Spotify.Search(q, 8) })
		} else {
			s.spotify = resource[core.SearchResults]{}
		}
	}
	pad, size := gtx.Dp(contentPad), gtx.Constraints.Max
	head := u.heading(gtx, pad, 0, size.X-2*pad, "Results for “"+q+"”", "") - gtx.Dp(20)
	row := gtx.Dp(rowTall)
	local := u.searchRows(s.local.val)
	var remote []searchRow
	if u.spotify.LoggedIn {
		remote = u.searchRows(s.spotify.val)
	}
	n := len(local) + len(remote)
	moved := s.move != 0
	if moved && n > 0 {
		s.active = min(n-1, max(0, s.active+s.move))
	}
	s.move = 0
	activate := s.enter
	s.enter = false
	sectionH := func(rows []searchRow, spotify bool) int {
		h := gtx.Dp(38)
		if spotify {
			h += gtx.Dp(48)
		}
		if len(rows) == 0 {
			return h + row
		}
		for _, r := range rows {
			h += row
			if r.group != "" {
				h += gtx.Dp(26)
			}
		}
		return h
	}
	lh, rh := sectionH(local, false), sectionH(remote, true)
	sectionGap := gtx.Dp(20)
	if !u.spotify.LoggedIn {
		rh = 0
		sectionGap = 0
	}
	viewport := size.Y - head
	if s.active >= 0 && s.active < n {
		rows, i, y := local, s.active, gtx.Dp(38)
		if i >= len(local) {
			rows, i, y = remote, i-len(local), lh+sectionGap+gtx.Dp(86)
		}
		if activate {
			rows[i].open()
			return
		}
		// Reveal on keyboard movement without pinning the user's scroll position.
		if moved {
			for j := 0; j <= i; j++ {
				if rows[j].group != "" {
					y += gtx.Dp(26)
				}
				if j < i {
					y += row
				}
			}
			u.revealRow("search", y, row, viewport)
		}
	}
	u.scroll(gtx, "search", rect(0, head, size.X, viewport), lh+sectionGap+rh+pad, func(gtx C, off int) {
		u.drawSearchSection(gtx, q, "Library", -off, local, 0, &s.local)
		if u.spotify.LoggedIn {
			y := lh + sectionGap - off
			fillRect(gtx.Ops, u.th.separator, rect(pad, y-gtx.Dp(8), size.X-2*pad, 1))
			u.drawSearchSection(gtx, q, "Spotify", y, remote, len(local), &s.spotify)
		}
	})
}

func (u *UI) drawSearchSection(gtx C, q, name string, y int, rows []searchRow, base int, r *resource[core.SearchResults]) {
	pad, size := gtx.Dp(contentPad), gtx.Constraints.Max
	w, row := size.X-2*pad, gtx.Dp(rowTall)
	u.label(gtx, rect(pad, y, w, gtx.Dp(36)), title2, u.th.text, name)
	y += gtx.Dp(38)
	if name == "Spotify" {
		u.spotifyMark(gtx, "search/spotify", rect(pad, y, gtx.Dp(112), gtx.Dp(46)), "https://open.spotify.com/search/"+url.PathEscape(q))
		y += gtx.Dp(48)
	}
	if len(rows) == 0 {
		msg := "Searching the library…"
		if name == "Spotify" {
			msg = "Searching Spotify…"
		}
		if r.ready {
			msg = "Nothing in your library matches “" + q + "”."
			if name == "Spotify" {
				msg = "Nothing on Spotify matches “" + q + "”."
			}
		}
		if r.err != nil {
			msg = r.err.Error()
			bw := u.buttonWidth(gtx, "Try Again", "")
			if u.button(gtx, "search/retry/"+name, rect(pad+w-bw, y, bw, gtx.Dp(28)), "Try Again", "", buttonNormal, true) {
				r.key = ""
				gtx.Execute(op.InvalidateCmd{})
			}
			w -= bw + gtx.Dp(8)
		}
		u.label(gtx, rect(pad, y, w, gtx.Dp(30)), body, u.th.text2, msg)
		return
	}
	for i, result := range rows {
		if result.group != "" {
			u.label(gtx, rect(pad, y, w, gtx.Dp(26)), captionB, u.th.text3, result.group)
			y += gtx.Dp(26)
		}
		if y+row > 0 && y < size.Y {
			id := fmt.Sprint("search/", name, "/", i)
			r := rect(pad-gtx.Dp(8), y, w+gtx.Dp(16), row)
			if result.track != nil {
				tr := *result.track
				t := u.detailTrackRow(gtx, id, r, i, u.results.active == base+i, tr, trackCells{art: true, artist: true, album: true})
				if t.clicked() || t.menu {
					u.results.active = base + i
				}
				if t.menu {
					u.trackActions([]core.Track{tr}, "", result.open, true, menuItem{})
				} else if t.clicks == 2 {
					result.open()
				}
			} else {
				t := u.entityRow(gtx, id, r, result.title, result.detail, result.art, result.src, result.glyph, u.results.active == base+i)
				switch {
				case t.menu && result.album != nil:
					u.albumMenu(*result.album)
				case t.menu && result.playlist != nil:
					u.playlistMenu(*result.playlist)
				case t.clicked():
					result.open()
				}
			}
		}
		y += row
	}
}

func (u *UI) searchRows(data core.SearchResults) []searchRow {
	var rows []searchRow
	group := func(i int, name string) string {
		if i == 0 {
			return name
		}
		return ""
	}
	for i, tr := range data.Tracks {
		rows = append(rows, searchRow{group: group(i, "Songs"), track: &tr, open: func() {
			if !tr.Playable {
				return
			}
			if tr.Source == core.SourceSpotify {
				u.play(core.PlayRequest{ContextID: tr.ID})
				return
			}
			shuffle := false
			u.play(core.PlayRequest{TrackIDs: trackIDs(data.Tracks), StartIndex: i, Shuffle: &shuffle})
		}})
	}
	for i, a := range data.Albums {
		rows = append(rows, searchRow{group: group(i, "Albums"), title: a.Title, detail: artists(a.Artists), art: a.ArtworkURL, glyph: "vinyl-record", album: &a, src: a.Source, open: func() { u.goTo("album", a.ID) }})
	}
	for i, a := range data.Artists {
		detail := ""
		if a.Source == core.SourceLocal {
			detail = count(a.AlbumCount, "album")
		}
		rows = append(rows, searchRow{group: group(i, "Artists"), title: a.Name, detail: detail, art: a.ArtworkURL, glyph: "user", src: a.Source, open: func() { u.goTo("artist", a.ID) }})
	}
	for i, p := range data.Playlists {
		rows = append(rows, searchRow{group: group(i, "Playlists"), title: p.Name, detail: count(p.TrackCount, "song"), art: p.ArtworkURL, glyph: "playlist", playlist: &p, src: p.Source, open: func() { u.goTo("playlist", p.ID) }})
	}
	return rows
}
