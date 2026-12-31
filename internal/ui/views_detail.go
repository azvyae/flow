package ui

import (
	"cmp"
	"fmt"
	"image"
	"slices"
	"strconv"

	"gioui.org/op"
	"gioui.org/text"

	"github.com/azvyae/flow/internal/core"
)

func init() {
	views["album"] = (*UI).albumView
	views["artist"] = (*UI).artistView
	views["playlist"] = (*UI).playlistView
	views["artists"] = (*UI).artistsView
	views["recent"] = (*UI).recentView
}

type detailState struct {
	album      resource[albumDetail]
	artist     resource[core.Artist]
	playlist   resource[core.Playlist]
	pages      pager[core.Track]
	artists    pager[core.Artist]
	recent     resource[[]core.Album]
	rows       rowSelection
	artistRows rowSelection
	editing    bool
}

type albumDetail struct {
	core.Album
	rows []albumLine
}

type albumLine struct {
	disc  int
	index int
	track core.Track
}

func albumLines(tracks []core.Track) []albumLine {
	var rows []albumLine
	tracks = slices.Clone(tracks)
	discOf := func(t core.Track) int { return max(1, t.DiscNumber) }
	slices.SortStableFunc(tracks, func(a, b core.Track) int { return cmp.Compare(discOf(a), discOf(b)) })
	multi := len(tracks) > 0 && discOf(tracks[0]) != discOf(tracks[len(tracks)-1])
	prev, index := 0, 0
	for _, t := range tracks {
		disc := discOf(t)
		if multi && disc != prev {
			rows = append(rows, albumLine{disc: disc})
		}
		prev = disc
		rows = append(rows, albumLine{index: index, track: t})
		index++
	}
	return rows
}

func (u *UI) detailKey(id string) string {
	if source(id) == core.SourceSpotify {
		return fmt.Sprintf("%s/%d", id, u.spotifySession)
	}
	return fmt.Sprintf("%s/%d", id, u.revision)
}

func loadDetail[T any](u *UI, r *resource[T], k string, fetch func() (T, error)) {
	if r.key == k {
		return
	}
	*r = resource[T]{}
	load(u, r, k, fetch)
}

func detailStatus[T any](u *UI, gtx C, r *resource[T], noun string) bool {
	if r.err != nil {
		if u.empty(gtx, "warning", "Could not open this "+noun, r.err.Error(), "Try Again") {
			r.key = ""
			gtx.Execute(op.InvalidateCmd{})
		}
		return false
	}
	if !r.ready {
		pad := gtx.Dp(contentPad)
		u.label(gtx, rect(pad, pad, gtx.Constraints.Max.X-2*pad, gtx.Dp(24)), body, u.th.text2, "Loading "+noun+"…")
	}
	return r.ready
}

type detailHeader struct {
	id, title, art, glyph, meta, url string
	source                           core.Source
	size                             unitDp
	artists                          []core.ArtistRef
	format                           *core.AudioFormat
	enabled                          bool
	playlist                         *core.Playlist
}

func (h detailHeader) dimensions(gtx C, width int) (art, height int) {
	art = min(gtx.Dp(h.size), max(gtx.Dp(44), width-gtx.Dp(256)))
	if width < gtx.Dp(250) {
		art = 0
	}
	minText := gtx.Dp(120)
	if len(h.artists) > 0 || h.url != "" || h.format != nil {
		minText = gtx.Dp(188)
	}
	return art, max(art, minText) + 2*gtx.Dp(contentPad)
}

func (u *UI) drawDetailHeader(gtx C, w, y int, h detailHeader) {
	pad := gtx.Dp(contentPad)
	a, _ := h.dimensions(gtx, w)
	top := y + pad
	if a > 0 {
		u.cover(gtx, rect(pad, top, a, a), h.art, h.source, h.glyph)
	}
	x := pad + a + gtx.Dp(20)
	if a == 0 {
		x = pad
	} else if w < gtx.Dp(330) {
		x = pad + a + gtx.Dp(12)
	}
	width := w - pad - x
	block := gtx.Dp(104)
	if len(h.artists) > 0 {
		block += gtx.Dp(25)
	}
	if h.format != nil {
		block += gtx.Dp(24)
	}
	if h.source == core.SourceSpotify {
		block += gtx.Dp(46)
	}
	titleY := top + max(gtx.Dp(4), (a-block)/2)
	u.label(gtx, rect(x, titleY, width, gtx.Dp(36)), largeTitle, u.th.text, h.title)
	line := titleY + gtx.Dp(38)
	if len(h.artists) > 0 {
		u.artistLinks(gtx, h.id, rect(x, line, width, gtx.Dp(24)), h.artists)
		line += gtx.Dp(25)
	}
	u.label(gtx, rect(x, line, width, gtx.Dp(22)), body, u.th.text2, h.meta)
	line += gtx.Dp(24)
	if b := formatBadge(h.format); b.label != "" {
		label := join(" · ", b.label, b.detail)
		if h.format.Lossless {
			label = join(" · ", label, codecName(h.format.Codec))
		}
		bw := min(width, u.textWidth(gtx, captionB, label)+gtx.Dp(14))
		r := rect(x, line, bw, gtx.Dp(21))
		fillRound(gtx.Ops, u.th.fill2, r, gtx.Dp(radiusS))
		u.labelAligned(gtx, r, captionB, u.th.text, label, text.Middle)
		line += gtx.Dp(24)
	}
	if h.source == core.SourceSpotify {
		u.spotifyMark(gtx, h.id+"/spotify", rect(x, line, min(width, gtx.Dp(116)), gtx.Dp(46)), h.url)
		line += gtx.Dp(46)
	}
	y = line + gtx.Dp(10)
	u.detailActions(gtx, h, x, y, width)
}

func (u *UI) detailActions(gtx C, h detailHeader, x, y, w int) {
	bh, gap := gtx.Dp(32), gtx.Dp(8)
	playW := u.buttonWidth(gtx, "Play", "play-fill")
	shuffleW := u.buttonWidth(gtx, "Shuffle", "shuffle")
	moreW := 0
	if h.playlist != nil {
		moreW = bh + gap
	}
	if playW+shuffleW+gap+moreW > w {
		playW = min(playW, gtx.Dp(62))
		shuffleW = min(shuffleW, gtx.Dp(76))
	}
	if u.button(gtx, h.id+"/play", rect(x, y, playW, bh), "Play", "play-fill", buttonProminent, h.enabled) {
		u.playContext(h.id, "", false)
	}
	x += playW + gap
	if u.button(gtx, h.id+"/shuffle", rect(x, y, shuffleW, bh), "Shuffle", "shuffle", buttonNormal, h.enabled) {
		u.playContext(h.id, "", true)
	}
	if h.playlist != nil && u.iconButton(gtx, h.id+"/menu", rect(x+shuffleW+gap, y, bh, bh), "dots-three", 20, "Playlist Options", true, false) {
		u.playlistMenu(*h.playlist)
	}
}

func (u *UI) artistLinks(gtx C, id string, r image.Rectangle, as []core.ArtistRef) {
	x := r.Min.X
	cw := u.textWidth(gtx, title3, ", ")
	for i, a := range as {
		if i != 0 {
			u.label(gtx, rect(x, r.Min.Y, cw, r.Dy()), title3, u.th.text2, ", ")
			x += cw
		}
		w := min((r.Max.X-x-cw*(len(as)-i-1))/(len(as)-i), u.textWidth(gtx, title3, a.Name))
		if w <= 0 {
			break
		}
		link := u.pressable(gtx, fmt.Sprintf("%s/artist/%d", id, i), rect(x, r.Min.Y, w, r.Dy()), a.Name, a.ID != "", func(gtx C, t touch) {
			c := u.th.accentText
			if a.ID == "" {
				c = u.th.text2
			}
			u.label(gtx, image.Rectangle{Max: gtx.Constraints.Max}, title3, c, a.Name)
		})
		if link.clicked() {
			u.goTo("artist", a.ID)
		}
		x += w
	}
}

func (u *UI) albumView(gtx C, id string) {
	r := &u.details.album
	loadDetail(u, r, u.detailKey(id), func() (albumDetail, error) {
		fetch := u.b.Library.Album
		if source(id) == core.SourceSpotify {
			fetch = u.b.Spotify.Album
		}
		a, err := fetch(id)
		return albumDetail{a, albumLines(a.Tracks)}, err
	})
	if !detailStatus(u, gtx, r, "album") {
		return
	}
	a := r.val
	title := a.Title
	if title == "" {
		title = "Unknown Album"
	}
	year, duration := "", ""
	if a.Year > 0 {
		year = strconv.Itoa(a.Year)
	}
	if a.DurationMs > 0 {
		duration = total(a.DurationMs)
	}
	h := detailHeader{id: id, title: title, art: a.ArtworkURL, glyph: "vinyl-record", meta: join(" · ", year, count(a.TrackCount, "song"), duration),
		url: a.ExternalURL, source: a.Source, size: 208, artists: a.Artists, format: a.Format, enabled: a.TrackCount > 0}
	size := gtx.Constraints.Max
	_, head := h.dimensions(gtx, size.X)
	row, pad := gtx.Dp(rowHeight), gtx.Dp(contentPad)
	u.scroll(gtx, id, image.Rectangle{Max: size}, head+len(a.rows)*row+pad, func(gtx C, off int) {
		if off < head {
			u.drawDetailHeader(gtx, size.X, -off, h)
		}
		for i := max(0, (off-head)/row); i < len(a.rows) && head+i*row-off < size.Y; i++ {
			line := a.rows[i]
			y := head + i*row - off
			if line.disc > 0 {
				u.label(gtx, rect(pad, y, size.X-2*pad, row), headline, u.th.text2, fmt.Sprint("Disc ", line.disc))
				continue
			}
			tr := line.track
			play := func() { u.playContext(id, tr.ID, false) }
			number := tr.TrackNumber
			if number == 0 {
				number = line.index + 1
			}
			t := u.detailTrackRow(gtx, fmt.Sprint(id, "/track/", i), rect(pad-gtx.Dp(8), y, size.X-2*pad+gtx.Dp(16), row), line.index, false, tr, trackCells{number: number, artist: artists(tr.Artists) != artists(a.Artists)})
			if t.menu {
				u.trackActions([]core.Track{tr}, id, play, true, menuItem{})
			} else if t.clicks == 2 && tr.Playable {
				play()
			}
		}
	})
}

func (u *UI) artistView(gtx C, id string) {
	r := &u.details.artist
	loadDetail(u, r, u.detailKey(id), func() (core.Artist, error) {
		if source(id) == core.SourceSpotify {
			return u.b.Spotify.Artist(id)
		}
		return u.b.Library.Artist(id)
	})
	if !detailStatus(u, gtx, r, "artist") {
		return
	}
	a := r.val
	meta := count(a.AlbumCount, "album")
	if a.Source == core.SourceLocal {
		meta += " · " + count(a.TrackCount, "song")
	}
	h := detailHeader{id: id, title: a.Name, art: a.ArtworkURL, glyph: "user", meta: meta, url: a.ExternalURL,
		source: a.Source, size: 96, enabled: a.TrackCount > 0 || a.Source == core.SourceSpotify}
	size := gtx.Constraints.Max
	_, head := h.dimensions(gtx, size.X)
	section := gtx.Dp(36)
	cols, _, _, row, pad, _ := gridMetrics(gtx, size.X)
	grid := (len(a.Albums) + cols - 1) / cols * row
	u.scroll(gtx, id, image.Rectangle{Max: size}, head+section+grid+pad, func(gtx C, off int) {
		if off < head {
			u.drawDetailHeader(gtx, size.X, -off, h)
		}
		if off < head+section {
			u.label(gtx, rect(pad, head-off, size.X-2*pad, section), title2, u.th.text, "Albums")
		}
		u.drawAlbums(gtx, id+"/albums", size.X, head+section-off, size.Y, len(a.Albums), func(i int) (core.Album, bool) { return a.Albums[i], true })
	})
}

func (u *UI) recentView(gtx C, _ string) {
	if u.firstRun(gtx) {
		return
	}
	r := &u.details.recent
	loadDetail(u, r, fmt.Sprint(u.revision), func() ([]core.Album, error) { return u.b.Library.RecentlyAdded(60) })
	if r.err != nil {
		if u.empty(gtx, "warning", "Could not load recent albums", r.err.Error(), "Try Again") {
			r.key = ""
			gtx.Execute(op.InvalidateCmd{})
		}
		return
	}
	pad, size := gtx.Dp(contentPad), gtx.Constraints.Max
	head := u.heading(gtx, pad, 0, size.X-2*pad, "Recently Added", "The latest albums in your library")
	u.albumGrid(gtx, "recent", rect(0, head, size.X, size.Y-head), len(r.val), func(i int) (core.Album, bool) { return r.val[i], true })
}

func (u *UI) artistsView(gtx C, _ string) {
	if u.firstRun(gtx) {
		return
	}
	p := &u.details.artists
	p.reset(fmt.Sprint(u.revision))
	if p.failed == nil {
		p.failed = map[int]error{}
	}
	fetch := func(offset, limit int) ([]core.Artist, int, error) {
		page, err := u.b.Library.Artists(core.ListQuery{Offset: offset, Limit: limit, Sort: "title"})
		return page.Items, page.Total, err
	}
	p.want(u, 0, fetch)
	if p.err != nil {
		if u.empty(gtx, "warning", "Could not load artists", p.err.Error(), "Try Again") {
			clear(p.failed)
			p.err = nil
			gtx.Execute(op.InvalidateCmd{})
		}
		return
	}
	size, pad, row := gtx.Constraints.Max, gtx.Dp(contentPad), gtx.Dp(52)
	head := u.heading(gtx, pad, 0, size.X-2*pad, "Artists", count(u.stats.Artists, "artist"))
	sel := &u.details.artistRows
	sel.reset("artists", p.total)
	if u.dialog == nil && u.pop == nil {
		sel.keys(gtx, p.total, false, func(i int) {
			if a, ok := p.at(u, i, fetch); ok {
				u.goTo("artist", a.ID)
			}
		}, nil, func(i int) { u.revealRow("artists", i*row, row, size.Y-head) })
	}
	sel.focusArea(gtx)
	u.scroll(gtx, "artists", rect(0, head, size.X, size.Y-head), p.total*row+pad, func(gtx C, off int) {
		for i := off / row; i < p.total && i*row-off < size.Y-head; i++ {
			a, ok := p.at(u, i, fetch)
			if !ok {
				continue
			}
			r := rect(pad-gtx.Dp(8), i*row-off, size.X-2*pad+gtx.Dp(16), row)
			if u.entityRow(gtx, "artists/"+a.ID, r, a.Name, join(" · ", count(a.AlbumCount, "album"), count(a.TrackCount, "song")), a.ArtworkURL, a.Source, "user", sel.index == i).clicked() {
				sel.index = i
				u.goTo("artist", a.ID)
			}
		}
	})
}

func (u *UI) entityRow(gtx C, id string, r image.Rectangle, title, subtitle, art string, src core.Source, glyph string, selected bool) touch {
	return u.pressable(gtx, id, r, join(", ", title, subtitle), true, func(gtx C, t touch) {
		u.wash(gtx, t, gtx.Dp(radiusS), selected)
		size := gtx.Constraints.Max
		a, pad := gtx.Dp(36), gtx.Dp(8)
		u.cover(gtx, rect(pad, (size.Y-a)/2, a, a), art, src, glyph)
		x := a + 2*pad + gtx.Dp(4)
		u.label(gtx, rect(x, size.Y/2-gtx.Dp(20), size.X-x-pad, gtx.Dp(21)), headline, u.th.text, title)
		u.label(gtx, rect(x, size.Y/2, size.X-x-pad, gtx.Dp(19)), callout, u.th.text2, subtitle)
	})
}

type trackCells struct {
	number                     int
	artist, art, album, handle bool
}

func (u *UI) detailTrackRow(gtx C, id string, r image.Rectangle, i int, sel bool, tr core.Track, cells trackCells) touch {
	return u.songRow(gtx, id, r, i, sel, tr, func(gtx C, c colorNRGBA) {
		size := gtx.Constraints.Max
		x, pad := gtx.Dp(8), gtx.Dp(8)
		sub := u.th.text2
		if sel {
			sub = c
		}
		if cells.handle {
			u.icon(gtx, rect(x, 0, gtx.Dp(20), size.Y), "dots-six-vertical", 15, sub)
			x += gtx.Dp(26)
		}
		if cells.number > 0 {
			u.labelAligned(gtx, rect(x, 0, gtx.Dp(19), size.Y), callout, sub, strconv.Itoa(cells.number), text.End)
			x += gtx.Dp(34)
		}
		if cells.art {
			a := gtx.Dp(32)
			u.cover(gtx, rect(x, (size.Y-a)/2, a, a), tr.ArtworkURL, tr.Source, "music-note")
			x += a + gtx.Dp(10)
		}
		right := size.X - pad
		timeW := gtx.Dp(44)
		u.labelAligned(gtx, rect(right-timeW, 0, timeW, size.Y), callout, sub, clock(tr.DurationMs), text.End)
		right -= timeW + gtx.Dp(12)
		if cells.album && right-x > gtx.Dp(270) {
			aw := (right - x) / 3
			u.label(gtx, rect(right-aw, 0, aw, size.Y), callout, sub, tr.Album.Title)
			right -= aw + gtx.Dp(12)
		}
		title := tr.Title
		if title == "" {
			title = "Unavailable Track"
		}
		if cells.artist && cells.art && len(tr.Artists) > 0 {
			u.label(gtx, rect(x, size.Y/2-gtx.Dp(21), right-x, gtx.Dp(22)), bodyMedium, c, title)
			u.label(gtx, rect(x, size.Y/2, right-x, gtx.Dp(19)), callout, sub, artists(tr.Artists))
		} else {
			if cells.artist && right-x > gtx.Dp(220) {
				aw := (right - x) / 3
				u.label(gtx, rect(right-aw, 0, aw, size.Y), callout, sub, artists(tr.Artists))
				right -= aw + gtx.Dp(12)
			}
			u.label(gtx, rect(x, 0, right-x, size.Y), body, c, title)
		}
	})
}

func (u *UI) playlistView(gtx C, id string) {
	d := &u.details
	remote := source(id) == core.SourceSpotify
	k := u.detailKey(id)
	loadDetail(u, &d.playlist, k, func() (core.Playlist, error) {
		if remote {
			return u.b.Spotify.Playlist(id, 0, pageSize)
		}
		return u.b.Library.Playlist(id)
	})
	if !detailStatus(u, gtx, &d.playlist, "playlist") {
		if d.rows.id == id {
			d.rows.keys(gtx, 0, false, nil, nil, nil)
			d.rows.focusArea(gtx)
		}
		return
	}
	p := d.playlist.val
	n := len(p.Tracks)
	at := func(i int) (core.Track, bool) { return p.Tracks[i], true }
	if remote && n > 0 {
		if d.pages.key != k {
			d.pages = pager[core.Track]{}
			d.pages.reset(k)
			d.pages.failed = map[int]error{}
			d.pages.total = max(n, p.TrackCount)
			d.pages.pages[0] = p.Tracks
		}
		n = d.pages.total
		at = func(i int) (core.Track, bool) {
			return d.pages.at(u, i, func(offset, limit int) ([]core.Track, int, error) {
				page, err := u.b.Spotify.Playlist(id, offset, limit)
				return page.Tracks, page.TrackCount, err
			})
		}
	}
	meta := count(max(n, p.TrackCount), "song")
	if p.DurationMs > 0 {
		meta += " · " + total(p.DurationMs)
	}
	h := detailHeader{id: id, title: p.Name, art: p.ArtworkURL, glyph: "playlist", meta: meta, url: p.ExternalURL, source: p.Source, size: 144, enabled: max(n, p.TrackCount) > 0, playlist: &p}
	size := gtx.Constraints.Max
	_, head := h.dimensions(gtx, size.X)
	pad, row := gtx.Dp(contentPad), gtx.Dp(rowTall)
	d.rows.reset(id, n)
	editable := !remote && p.Editable
	play := func(i int, tr core.Track) {
		if !tr.Playable {
			return
		}
		if remote {
			u.playContext(id, tr.ID, false)
			return
		}
		shuffle := false
		u.play(core.PlayRequest{ContextID: id, StartIndex: i, Shuffle: &shuffle})
	}
	change := func(from, to int) {
		if d.editing || d.playlist.key != k || u.detailKey(id) != k || !editable || from < 0 || from >= len(p.Tracks) || to >= len(p.Tracks) || to == from {
			return
		}
		d.editing = true
		u.run(func() error {
			var err error
			if to < 0 {
				err = u.b.Library.RemoveFromPlaylist(id, []int{from})
			} else {
				err = u.b.Library.MovePlaylistTrack(id, from, to)
			}
			u.post(func() {
				d.editing = false
				if err == nil && d.rows.id == id {
					d.rows.index = to
					if d.playlist.key == k {
						d.playlist.key = ""
					}
				}
			})
			return err
		})
	}
	if u.dialog == nil && u.pop == nil {
		d.rows.keys(gtx, n, editable, func(i int) {
			if tr, ok := at(i); ok {
				play(i, tr)
			}
		}, change, func(i int) {
			u.revealRow(id, head+i*row, row, size.Y)
		})
	}
	d.rows.focusArea(gtx)
	blank := 0
	if n == 0 {
		blank = gtx.Dp(90)
	}
	u.scroll(gtx, id, image.Rectangle{Max: size}, head+n*row+blank+pad, func(gtx C, off int) {
		if off < head {
			u.drawDetailHeader(gtx, size.X, -off, h)
		}
		if n == 0 {
			detail := "Right-click a song and choose Add to Playlist to put it here."
			if remote {
				detail = "No tracks are available to browse."
			}
			u.label(gtx, rect(pad, head-off, size.X-2*pad, gtx.Dp(30)), title3, u.th.text, "This playlist is empty")
			u.paragraph(gtx, rect(pad, head+gtx.Dp(32)-off, size.X-2*pad, 0), body, u.th.text2, detail, text.Start)
			return
		}
		left := pad - gtx.Dp(8)
		w := size.X - 2*left
		for i := max(0, (off-head)/row); i < n && head+i*row-off < size.Y; i++ {
			tr, ok := at(i)
			y := head + i*row - off
			if !ok {
				page := i / pageSize
				if err := d.pages.failed[page]; err != nil {
					bw := u.buttonWidth(gtx, "Try Again", "")
					u.label(gtx, rect(pad, y, w-bw-gtx.Dp(16), row), callout, u.th.text2, err.Error())
					if u.button(gtx, fmt.Sprint(id, "/retry/", i), rect(size.X-pad-bw, y+gtx.Dp(10), bw, gtx.Dp(28)), "Try Again", "", buttonNormal, true) {
						delete(d.pages.failed, page)
						gtx.Execute(op.InvalidateCmd{})
					}
				} else {
					u.label(gtx, rect(pad, y, w, row), callout, u.th.text2, "Loading…")
				}
				continue
			}
			t := u.detailTrackRow(gtx, fmt.Sprint(id, "/row/", i), rect(left, y, w, row), i, d.rows.index == i, tr, trackCells{art: true, artist: true, album: true, handle: editable})
			if t.menu || t.clicked() {
				d.rows.selectRow(gtx, i)
			}
			if t.menu {
				extra := menuItem{}
				if editable {
					extra = menuItem{label: "Remove from Playlist", danger: true, do: func() { change(i, -1) }}
				}
				u.trackActions([]core.Track{tr}, id, func() { play(i, tr) }, true, extra)
			} else if t.clicks == 2 {
				play(i, tr)
			}
		}
		if editable && !d.editing {
			d.rows.dragRows(gtx, u, rect(left+gtx.Dp(4), head-off, gtx.Dp(28), n*row), row, n, change)
		}
	})
}

func (u *UI) revealRow(id string, y, row, viewport int) {
	if s := u.scrolls[id]; s != nil {
		if y < int(s.off) {
			s.off = float64(y)
		} else if y+row > int(s.off)+viewport {
			s.off = float64(y + row - viewport)
		}
	}
}
