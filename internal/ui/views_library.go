package ui

import (
	"fmt"
	"image"

	"gioui.org/io/semantic"
	"gioui.org/text"

	"github.com/azvyae/flow/internal/core"
)

func init() {
	views["songs"] = (*UI).songsView
	views["albums"] = func(u *UI, gtx C, _ string) { u.albumsView(gtx) }
}

const pageSize = 200

// pager holds the pages of a long list that were scrolled to.
type pager[T any] struct {
	key     string
	total   int
	pages   map[int][]T
	loading map[int]*int
	failed  map[int]error
	err     error
	ready   bool
}

// at returns item i, or false while its page loads.
func (p *pager[T]) at(u *UI, i int, fetch func(offset, limit int) ([]T, int, error)) (T, bool) {
	n := i / pageSize
	if page, ok := p.pages[n]; ok {
		if i%pageSize < len(page) {
			return page[i%pageSize], true
		}
		var zero T
		return zero, false
	}
	p.want(u, n, fetch)
	var zero T
	return zero, false
}

func (p *pager[T]) want(u *UI, n int, fetch func(offset, limit int) ([]T, int, error)) {
	if p.loading[n] != nil || p.pages[n] != nil || p.failed[n] != nil {
		return
	}
	request := new(int)
	p.loading[n] = request
	go func() {
		items, total, err := fetch(n*pageSize, pageSize)
		u.post(func() {
			if p.loading[n] != request {
				return
			}
			delete(p.loading, n)
			p.err, p.ready = err, true
			if err != nil {
				if p.failed != nil {
					p.failed[n] = err
				}
			} else {
				if items == nil {
					items = []T{}
				}
				p.pages[n], p.total = items, total
			}
		})
	}()
}

// reset starts over when the key changed. The old total stays so that the
// list does not jump.
func (p *pager[T]) reset(key string) {
	if p.key != key {
		p.key, p.err = key, nil
		clear(p.failed)
		p.pages, p.loading = map[int][]T{}, map[int]*int{}
	}
}

// ---- songs ----

type column struct {
	id, label string
	x, w      int
	end       bool
}

func (u *UI) songsView(gtx C, _ string) {
	size := gtx.Constraints.Max
	if u.firstRun(gtx) {
		return
	}
	s := &u.songs
	if s.sort == "" {
		s.sort = "title"
	}
	s.list.reset(fmt.Sprint(u.revision, s.sort, s.desc))
	fetch := bind(s.sort, s.desc, u)
	s.list.want(u, 0, fetch)
	pad := gtx.Dp(contentPad)
	head := u.heading(gtx, pad, 0, size.X-2*pad, "Songs", count(max(s.list.total, 0), "song"))

	w := size.X - 2*pad
	timeW, fmtW := gtx.Dp(64), gtx.Dp(110)
	flex := w - timeW - fmtW
	cols := []column{
		{"title", "Title", pad, flex * 42 / 100, false},
		{"artist", "Artist", pad + flex*42/100, flex * 29 / 100, false},
		{"album", "Album", pad + flex*71/100, flex * 29 / 100, false},
		{"duration", "Time", pad + flex, timeW - gtx.Dp(16), true},
		{"format", "Format", pad + flex + timeW, fmtW, false},
	}
	hh := gtx.Dp(28)
	for _, c := range cols {
		t := u.pressable(gtx, "songs/sort/"+c.id, rect(c.x, head, c.w, hh), "Sort by "+c.label, true, func(gtx C, t touch) {
			st, col := caption, u.th.text2
			if s.sort == c.id {
				st, col = captionB, u.th.text
			}
			sz := gtx.Constraints.Max
			if c.end {
				u.labelAligned(gtx, image.Rectangle{Max: sz}, st, col, c.label, text.End)
				return
			}
			x := u.label(gtx, image.Rectangle{Max: sz}, st, col, c.label)
			if s.sort == c.id {
				icon := "caret-up"
				if s.desc {
					icon = "caret-down"
				}
				u.icon(gtx, rect(x+gtx.Dp(4), 0, gtx.Dp(10), sz.Y), icon, 10, col)
			}
		})
		if t.clicked() {
			if s.sort == c.id {
				s.desc = !s.desc
			} else {
				s.sort, s.desc = c.id, false
			}
		}
	}
	top := head + hh
	fillRect(gtx.Ops, u.th.separator, rect(pad, top-1, w, 1))
	row := gtx.Dp(rowHeight)
	context := "local:songs:" + s.sort + ":asc"
	if s.desc {
		context = "local:songs:" + s.sort + ":desc"
	}
	u.scroll(gtx, "songs", rect(0, top, size.X, size.Y-top), s.list.total*row+gtx.Dp(16), func(gtx C, off int) {
		for i := off / row; i < s.list.total && i*row-off < size.Y-top; i++ {
			y := i*row - off
			tr, ok := s.list.at(u, i, fetch)
			r := rect(pad-gtx.Dp(8), y, w+gtx.Dp(16), row)
			if !ok {
				fillRound(gtx.Ops, u.th.fill, rect(pad, y+row/2-gtx.Dp(4), flex/4, gtx.Dp(8)), gtx.Dp(4))
				continue
			}
			t := u.songRow(gtx, fmt.Sprint("songs/", i), r, i, s.sel == tr.ID, tr, func(gtx C, c colorNRGBA) {
				dx := gtx.Dp(8) - pad
				cell := func(c0 column, st style, col colorNRGBA, str string) {
					a := text.Start
					cw := c0.w - gtx.Dp(12)
					if c0.end {
						a, cw = text.End, c0.w
					}
					u.labelAligned(gtx, rect(c0.x+dx, 0, cw, row), st, col, str, a)
				}
				c2 := u.th.text2
				if s.sel == tr.ID {
					c2 = c
				}
				cell(cols[0], body, c, tr.Title)
				cell(cols[1], body, c2, artists(tr.Artists))
				cell(cols[2], body, c2, tr.Album.Title)
				cell(cols[3], callout, c2, clock(tr.DurationMs))
				cell(cols[4], callout, c2, shortFormat(tr.Format))
			})
			switch {
			case t.menu:
				s.sel = tr.ID
				u.trackMenu([]core.Track{tr}, "")
			case t.clicks == 2:
				u.run(func() error { return u.b.Player.Play(core.PlayRequest{ContextID: context, TrackID: tr.ID}) })
			case t.clicks == 1:
				s.sel = tr.ID
			}
		}
	})
}

func bind(sort string, desc bool, u *UI) func(offset, limit int) ([]core.Track, int, error) {
	return func(offset, limit int) ([]core.Track, int, error) {
		p, err := u.b.Library.Tracks(core.ListQuery{Offset: offset, Limit: limit, Sort: sort, Desc: desc})
		return p.Items, p.Total, err
	}
}

// songRow is the common row of track lists: stripes, selection, hover, and
// the playing track in the accent colour. draw gets the title's colour.
func (u *UI) songRow(gtx C, id string, r image.Rectangle, i int, sel bool, tr core.Track, draw func(gtx C, c colorNRGBA)) touch {
	label := join(", ", tr.Title, artists(tr.Artists))
	return u.pressable(gtx, id, r, label, true, func(gtx C, t touch) {
		all := image.Rectangle{Max: gtx.Constraints.Max}
		semantic.SelectedOp(sel).Add(gtx.Ops)
		c := u.th.text
		if u.state.Track != nil && u.state.Track.ID == tr.ID {
			c = u.th.accentText
		}
		if !tr.Playable {
			c = u.th.disabled
		}
		switch {
		case sel:
			fillRound(gtx.Ops, u.th.accent, all, gtx.Dp(radiusS))
			c = u.th.onAccent
		case t.hover:
			fillRound(gtx.Ops, u.th.fill, all, gtx.Dp(radiusS))
		case i%2 == 1:
			fillRound(gtx.Ops, u.th.stripe, all, gtx.Dp(radiusS))
		}
		draw(gtx, c)
	})
}

// firstRun takes the place of a library view while there is no music.
func (u *UI) firstRun(gtx C) bool {
	if u.stats.Tracks > 0 {
		return false
	}
	if u.scan.Running {
		u.empty(gtx, "folder", "Reading your music", fmt.Sprintf("%s of %s files", thousands(u.scan.Done), thousands(u.scan.Total)), "")
		return true
	}
	if len(u.folders) > 0 {
		u.empty(gtx, "music-notes", "No music found", "The folders in your library have no files Flow can play.", "")
		return true
	}
	if u.empty(gtx, "music-notes", "Add your music", "Choose the folder that holds your music. Flow reads it and never changes your files.", "Add Folder…") {
		u.act("add-folder")
	}
	return true
}

// ---- albums ----

func (u *UI) albumsView(gtx C) {
	size := gtx.Constraints.Max
	if u.firstRun(gtx) {
		return
	}
	a := &u.albums
	if a.sort == "" {
		a.sort = "artist"
	}
	a.list.reset(fmt.Sprint(u.revision, a.sort))
	sort := a.sort
	fetch := func(offset, limit int) ([]core.Album, int, error) {
		p, err := u.b.Library.Albums(core.ListQuery{Offset: offset, Limit: limit, Sort: sort, Desc: sort == "added"})
		return p.Items, p.Total, err
	}
	a.list.want(u, 0, fetch)
	pad := gtx.Dp(contentPad)
	head := u.heading(gtx, pad, 0, size.X-2*pad, "Albums", count(a.list.total, "album"))
	names := map[string]string{"artist": "Artist", "title": "Title", "year": "Year", "added": "Date Added"}
	label := "Sort by " + names[a.sort]
	bw := u.buttonWidth(gtx, label, "sort-ascending")
	br := rect(size.X-pad-bw, head-gtx.Dp(44), bw, gtx.Dp(28))
	if u.button(gtx, "albums/sort", br, label, "sort-ascending", buttonNormal, true) {
		var items []menuItem
		for _, k := range []string{"artist", "title", "year", "added"} {
			items = append(items, menuItem{label: names[k], checked: a.sort == k, do: func() { a.sort = k }})
		}
		u.menuAt("albums/menu", br, items)
	}
	u.albumGrid(gtx, "albums", rect(0, head, size.X, size.Y-head), a.list.total, func(i int) (core.Album, bool) {
		return a.list.at(u, i, fetch)
	})
}

// gridHeight and gridCell place n covers in as many columns as fit.
func gridMetrics(gtx C, width int) (cols, cell, art, row, pad, gap int) {
	pad, gap = gtx.Dp(contentPad), gtx.Dp(20)
	inner := width - 2*pad
	cols = max(1, (inner+gap)/(gtx.Dp(160)+gap))
	art = (inner - (cols-1)*gap) / cols
	return cols, art + gap, art, art + gtx.Dp(58), pad, gap
}

// albumGrid is a scrolling grid of albums.
func (u *UI) albumGrid(gtx C, id string, r image.Rectangle, n int, at func(i int) (core.Album, bool)) {
	cols, _, _, row, _, _ := gridMetrics(gtx, r.Dx())
	rows := (n + cols - 1) / cols
	u.scroll(gtx, id, r, rows*row+gtx.Dp(24), func(gtx C, off int) {
		u.drawAlbums(gtx, id, r.Dx(), -off, r.Dy(), n, at)
	})
}

// drawAlbums draws the grid rows that are visible when the grid starts at y
// and the box is height tall. It returns the height of the whole grid.
func (u *UI) drawAlbums(gtx C, id string, width, y, height, n int, at func(i int) (core.Album, bool)) int {
	cols, cell, art, row, pad, _ := gridMetrics(gtx, width)
	rows := (n + cols - 1) / cols
	for line := max(0, -y/row); line < rows && y+line*row < height; line++ {
		for c := 0; c < cols && line*cols+c < n; c++ {
			i := line*cols + c
			box := rect(pad+c*cell, y+line*row, art, row-gtx.Dp(14))
			al, ok := at(i)
			if !ok {
				fillRound(gtx.Ops, u.th.fill, rect(box.Min.X, box.Min.Y, art, art), gtx.Dp(radiusM))
				continue
			}
			title := al.Title
			if title == "" {
				title = "Unknown Album"
			}
			sub := artists(al.Artists)
			t := u.pressable(gtx, fmt.Sprint(id, "/", al.ID), box, join(", ", title, sub), true, func(gtx C, t touch) {
				u.cover(gtx, rect(0, 0, art, art), al.ArtworkURL, al.Source, "vinyl-record")
				c := u.th.text
				if t.hover {
					c = u.th.accentText
				}
				u.label(gtx, rect(0, art+gtx.Dp(5), art, gtx.Dp(19)), bodyMedium, c, title)
				u.label(gtx, rect(0, art+gtx.Dp(23), art, gtx.Dp(18)), callout, u.th.text2, sub)
			})
			if t.menu {
				u.albumMenu(al)
			} else if t.clicked() {
				u.goTo("album", al.ID)
			}
		}
	}
	return rows * row
}
