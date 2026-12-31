package ui

import (
	"image"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op/clip"
	"gioui.org/text"

	"github.com/azvyae/flow/internal/core"
)

func init() { views["queue"] = (*UI).queueView }

// rowSelection owns keyboard focus and the single drag gesture for a list.
type rowSelection struct {
	id       string
	index    int
	drag     gesture.Drag
	from, to int
}

func (s *rowSelection) reset(id string, n int) {
	if s.id != id {
		*s = rowSelection{id: id, index: -1, from: -1, to: -1}
	}
	s.index = min(s.index, n-1)
}

func (s *rowSelection) focusArea(gtx C) {
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, s)
}

func (s *rowSelection) selectRow(gtx C, i int) {
	s.index = i
	gtx.Execute(key.FocusCmd{Tag: s})
}

func (s *rowSelection) keys(gtx C, n int, editable bool, play func(int), change func(int, int), reveal func(int)) {
	filter := func(name key.Name, optional key.Modifiers) key.Filter {
		return key.Filter{Focus: s, Name: name, Optional: optional}
	}
	for {
		ev, ok := gtx.Event(key.FocusFilter{Target: s}, filter(key.NameUpArrow, key.ModAlt), filter(key.NameDownArrow, key.ModAlt),
			filter(key.NameReturn, 0), filter(key.NameEnter, 0), filter(key.NameDeleteBackward, 0), filter(key.NameDeleteForward, 0))
		if !ok {
			return
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press || n == 0 {
			continue
		}
		switch e.Name {
		case key.NameUpArrow, key.NameDownArrow:
			step := 1
			if e.Name == key.NameUpArrow {
				step = -1
			}
			i := min(n-1, max(0, s.index+step))
			if e.Modifiers == key.ModAlt {
				if editable && s.index >= 0 && i != s.index {
					change(s.index, i)
					reveal(i)
				}
			} else {
				s.index = i
				reveal(i)
			}
		case key.NameReturn, key.NameEnter:
			if s.index >= 0 {
				play(s.index)
			}
		default:
			if editable && s.index >= 0 {
				change(s.index, -1)
			}
		}
	}
}

// dragRows puts the pointer area on the handles only. The gesture covers the
// whole column so it can survive as different rows enter the viewport.
func (s *rowSelection) dragRows(gtx C, u *UI, r image.Rectangle, row, n int, change func(int, int)) {
	for {
		e, ok := s.drag.Update(gtx.Metric, gtx.Source, gesture.Vertical)
		if !ok {
			break
		}
		i := min(n-1, max(0, (e.Position.Round().Y-r.Min.Y)/row))
		switch e.Kind {
		case pointer.Press:
			if !e.Buttons.Contain(pointer.ButtonPrimary) {
				continue
			}
			s.from, s.to = i, i
			s.selectRow(gtx, i)
		case pointer.Drag:
			if s.from >= 0 {
				s.to = i
			}
		case pointer.Release:
			if s.from >= 0 && s.from != i {
				change(s.from, i)
			}
			s.from, s.to = -1, -1
		case pointer.Cancel:
			s.from, s.to = -1, -1
		}
	}
	if s.from >= 0 && s.to >= 0 && s.from != s.to {
		line := r.Min.Y + s.to*row
		if s.to > s.from {
			line += row
		}
		fillRect(gtx.Ops, u.th.accent, rect(r.Min.X, line-1, gtx.Constraints.Max.X-2*r.Min.X, max(2, gtx.Dp(2))))
	}
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	pointer.CursorGrab.Add(gtx.Ops)
	s.drag.Add(gtx.Ops)
}

func (u *UI) queueView(gtx C, _ string) {
	size, q := gtx.Constraints.Max, u.queue
	pad, head, row := gtx.Dp(16), gtx.Dp(48), gtx.Dp(rowTall)
	u.label(gtx, rect(pad, 0, size.X-2*pad, head), title2, u.th.text, "Queue")
	n := len(q.Upcoming)
	if q.Editable && n > 0 {
		w := u.buttonWidth(gtx, "Clear", "")
		if u.button(gtx, "queue/clear", rect(size.X-pad-w, (head-gtx.Dp(28))/2, w, gtx.Dp(28)), "Clear", "", buttonNormal, true) {
			u.run(u.b.Player.ClearQueue)
		}
	}
	if q.Current == nil {
		u.paragraph(gtx, rect(pad, head+gtx.Dp(8), size.X-2*pad, 0), body, u.th.text2,
			"Nothing is queued. Play an album, a playlist or a song to fill it.", text.Start)
		return
	}
	current := q.Current.Track
	remote := q.Source == core.SourceSpotify
	currentH := gtx.Dp(84)
	if remote {
		currentH += gtx.Dp(48)
	}
	start := currentH + gtx.Dp(32)
	trailing := gtx.Dp(16)
	if n == 0 {
		trailing += gtx.Dp(36)
	}
	if remote {
		trailing += gtx.Dp(76)
	}
	s := &u.queueRows
	s.reset("queue/"+q.Current.UID, n)
	move := func(from, to int) {
		if !q.Editable || from < 0 || from >= n || to >= n || from == to {
			return
		}
		uid := q.Upcoming[from].UID
		if to < 0 {
			u.run(func() error { return u.b.Player.RemoveFromQueue(uid) })
		} else {
			s.index = to
			u.run(func() error { return u.b.Player.MoveInQueue(uid, to) })
		}
	}
	play := func(i int) {
		if !q.Editable || !q.Upcoming[i].Track.Playable {
			return
		}
		ids := make([]string, n-i)
		for j, item := range q.Upcoming[i:] {
			ids[j] = item.Track.ID
		}
		shuffle := false
		u.play(core.PlayRequest{TrackIDs: ids, Shuffle: &shuffle})
	}
	if u.dialog == nil && u.pop == nil {
		s.keys(gtx, n, q.Editable, play, move, func(i int) { u.revealRow("queue", start+i*row, row, size.Y-head) })
	}
	s.focusArea(gtx)
	u.scroll(gtx, "queue", rect(0, head, size.X, size.Y-head), start+n*row+trailing, func(gtx C, off int) {
		viewport := size.Y - head
		if off < start {
			u.label(gtx, rect(pad, -off, size.X-2*pad, gtx.Dp(28)), captionB, u.th.text3, "Now Playing")
			a := gtx.Dp(48)
			u.cover(gtx, rect(pad, gtx.Dp(30)-off, a, a), current.ArtworkURL, current.Source, "music-note")
			x := pad + a + gtx.Dp(12)
			u.label(gtx, rect(x, gtx.Dp(32)-off, size.X-x-pad, gtx.Dp(24)), headline, u.th.text, current.Title)
			u.label(gtx, rect(x, gtx.Dp(56)-off, size.X-x-pad, gtx.Dp(20)), callout, u.th.text2, artists(current.Artists))
			if remote {
				u.spotifyMark(gtx, "queue/spotify", rect(pad, gtx.Dp(82)-off, gtx.Dp(112), gtx.Dp(46)), current.ExternalURL)
			}
			u.label(gtx, rect(pad, currentH-off, size.X-2*pad, gtx.Dp(32)), captionB, u.th.text3, "Up Next")
		}
		left := gtx.Dp(8)
		w := size.X - 2*left - gtx.Dp(4)
		for i := max(0, (off-start)/row); i < n && start+i*row-off < viewport; i++ {
			item := q.Upcoming[i]
			y := start + i*row - off
			t := u.detailTrackRow(gtx, "queue/"+item.UID, rect(left, y, w, row), i, s.index == i, item.Track, trackCells{art: true, artist: true, handle: q.Editable})
			if t.clicked() || t.menu {
				s.selectRow(gtx, i)
			}
			if t.menu {
				var action func()
				extra := menuItem{}
				if q.Editable {
					action = func() { play(i) }
					extra = menuItem{label: "Remove from Queue", danger: true, do: func() { move(i, -1) }}
				}
				u.trackActions([]core.Track{item.Track}, "", action, q.Editable, extra)
			} else if t.clicks == 2 {
				play(i)
			}
		}
		end := start + n*row - off
		if n == 0 {
			u.label(gtx, rect(pad, end, size.X-2*pad, gtx.Dp(32)), body, u.th.text2, "Nothing after this track.")
			end += gtx.Dp(36)
		}
		if remote && end < viewport {
			u.paragraph(gtx, rect(pad, end+gtx.Dp(12), size.X-2*pad, 0), callout, u.th.text2,
				"Spotify sets the queue order. You can add Spotify tracks to it.", text.Start)
		}
		if q.Editable && n > 0 {
			s.dragRows(gtx, u, rect(left+gtx.Dp(4), start-off, gtx.Dp(28), n*row), row, n, move)
		}
	})
}
