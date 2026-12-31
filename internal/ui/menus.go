package ui

import (
	"strings"

	"gioui.org/io/key"
	"gioui.org/widget"

	"github.com/azvyae/flow/internal/core"
)

func (u *UI) play(req core.PlayRequest) {
	u.run(func() error { return u.b.Player.Play(req) })
}

func (u *UI) playContext(id, track string, shuffle bool) {
	u.play(core.PlayRequest{ContextID: id, TrackID: track, Shuffle: &shuffle})
}

func (u *UI) trackMenu(tracks []core.Track, from string) {
	if len(tracks) == 0 {
		return
	}
	tr := tracks[0]
	u.trackActions(tracks, from, func() {
		if tr.Source == core.SourceSpotify {
			u.play(core.PlayRequest{ContextID: tr.ID})
			return
		}
		if from == "" && u.here().view == "songs" {
			order := "asc"
			if u.songs.desc {
				order = "desc"
			}
			u.playContext("local:songs:"+u.songs.sort+":"+order, tr.ID, false)
			return
		}
		u.play(core.PlayRequest{TrackIDs: trackIDs(tracks)})
	}, true, menuItem{})
}

func trackIDs(tracks []core.Track) []string {
	ids := make([]string, len(tracks))
	for i, tr := range tracks {
		ids[i] = tr.ID
	}
	return ids
}

func (u *UI) trackActions(tracks []core.Track, from string, play func(), enqueue bool, extra menuItem) {
	tr := tracks[0]
	ids := trackIDs(tracks)
	local := tr.Source == core.SourceLocal && source(tr.ID) == core.SourceLocal
	canQueue := (u.state.Source == core.SourceNone || u.state.Source == tr.Source) &&
		(u.queue.Source == core.SourceNone || u.queue.Source == tr.Source)
	for _, t := range tracks {
		if t.Source != tr.Source || source(t.ID) != source(tr.ID) {
			return
		}
	}

	var items []menuItem
	if tr.Playable {
		if play != nil {
			items = append(items, menuItem{label: "Play", icon: "play-fill", do: play})
		}
		if local && canQueue {
			items = append(items, menuItem{label: "Play Next", do: func() {
				u.run(func() error { return u.b.Player.EnqueueNext(ids) })
			}})
		}
		if enqueue && canQueue && (local || (u.spotify.LoggedIn && u.spotify.SoloistRunning && u.spotify.DeviceLoggedIn && u.spotifyCanPlay())) {
			items = append(items, menuItem{label: "Add to Queue", do: func() {
				u.run(func() error { return u.b.Player.EnqueueLast(ids) })
			}})
		}
	}
	// Files opened from outside are not in the library, so no playlist can
	// hold them.
	if local && !strings.HasPrefix(tr.ID, "local:file:") {
		items = menuGroup(items, menuItem{label: "Add to Playlist", icon: "playlist", do: func() {
			u.addToPlaylistMenu(ids)
		}})
	}
	var show []menuItem
	if tr.Album.ID != "" && tr.Album.ID != from {
		show = append(show, menuItem{label: "Show Album", do: func() { u.goTo("album", tr.Album.ID) }})
	}
	if len(tr.Artists) != 0 && tr.Artists[0].ID != "" && tr.Artists[0].ID != from {
		show = append(show, menuItem{label: "Show Artist", do: func() { u.goTo("artist", tr.Artists[0].ID) }})
	}
	items = menuGroup(items, show...)
	if !local {
		items = menuGroup(items, u.spotifyMenuItem(tr.ExternalURL)...)
	}
	if extra.label != "" {
		items = menuGroup(items, extra)
	}
	if len(items) > 0 {
		u.openMenu("track-menu", items)
	}
}

func menuGroup(items []menuItem, more ...menuItem) []menuItem {
	if len(more) == 0 {
		return items
	}
	if len(items) != 0 {
		items = append(items, menuItem{})
	}
	return append(items, more...)
}

func (u *UI) spotifyMenuItem(url string) []menuItem {
	if url == "" || u.b.OpenURL == nil {
		return nil
	}
	return []menuItem{{label: "Open in Spotify", do: func() { u.openExternal(url) }}}
}

func (u *UI) albumMenu(a core.Album) {
	items := []menuItem{
		{label: "Play", do: func() { u.playContext(a.ID, "", false) }},
		{label: "Shuffle", do: func() { u.playContext(a.ID, "", true) }},
		{},
		{label: "Show Album", do: func() { u.goTo("album", a.ID) }},
	}
	if len(a.Artists) != 0 && a.Artists[0].ID != "" && u.here() != (route{"artist", a.Artists[0].ID}) {
		items = append(items, menuItem{label: "Show Artist", do: func() { u.goTo("artist", a.Artists[0].ID) }})
	}
	u.openMenu("album-menu", menuGroup(items, u.spotifyMenuItem(a.ExternalURL)...))
}

func (u *UI) playlistMenu(p core.Playlist) {
	items := []menuItem{
		{label: "Play", off: p.TrackCount == 0, do: func() { u.playContext(p.ID, "", false) }},
		{label: "Shuffle", off: p.TrackCount == 0, do: func() { u.playContext(p.ID, "", true) }},
	}
	if p.Editable && p.Source == core.SourceLocal && source(p.ID) == core.SourceLocal {
		items = menuGroup(items,
			menuItem{label: "Rename Playlist…", do: func() { u.renamePlaylist(p) }},
			menuItem{label: "Delete Playlist…", danger: true, do: func() { u.deletePlaylist(p) }},
		)
	}
	u.openMenu("playlist-menu", menuGroup(items, u.spotifyMenuItem(p.ExternalURL)...))
}

func (u *UI) addToPlaylistMenu(ids []string) {
	var items []menuItem
	for _, p := range u.lists {
		if p.Editable && p.Source == core.SourceLocal {
			items = append(items, menuItem{label: p.Name, do: func() {
				u.run(func() error { return u.b.Library.AddToPlaylist(p.ID, ids) })
			}})
		}
	}
	u.openMenu("add-to-playlist", menuGroup(items, menuItem{label: "New Playlist…", do: func() { u.newPlaylist(ids) }}))
}

func (u *UI) newPlaylist(ids []string) {
	for _, id := range ids {
		if source(id) != core.SourceLocal {
			return
		}
	}
	u.namePlaylist("New Playlist", "", "Create", func(name string) {
		u.run(func() error {
			p, err := u.b.Library.CreatePlaylist(name)
			if err != nil {
				return err
			}
			if len(ids) != 0 {
				return u.b.Library.AddToPlaylist(p.ID, ids)
			}
			u.post(func() { u.goTo("playlist", p.ID) })
			return nil
		})
	})
}

func (u *UI) renamePlaylist(p core.Playlist) {
	u.namePlaylist("Rename Playlist", p.Name, "Rename", func(name string) {
		u.run(func() error { return u.b.Library.RenamePlaylist(p.ID, name) })
	})
}

func (u *UI) namePlaylist(title, initial, action string, submit func(string)) {
	editor := &widget.Editor{SingleLine: true, Submit: true}
	editor.SetText(initial)
	editor.SetCaret(0, editor.Len())
	focus := true
	u.playlistDialog(title, action, func(gtx C, w, pad, y int) (int, bool, bool) {
		if focus {
			gtx.Execute(key.FocusCmd{Tag: editor})
			focus = false
		}
		submitted := false
		for {
			ev, ok := editor.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				submitted = true
			}
		}
		u.label(gtx, rect(pad, y, w-2*pad, gtx.Dp(22)), captionB, u.th.text2, "Name")
		y += gtx.Dp(24)
		u.field(gtx, rect(pad, y, w-2*pad, gtx.Dp(32)), editor, "Playlist Name", "")
		return y + gtx.Dp(52), strings.TrimSpace(editor.Text()) != "", submitted
	}, buttonProminent, func() { submit(strings.TrimSpace(editor.Text())) })
}

func (u *UI) deletePlaylist(p core.Playlist) {
	u.playlistDialog("Delete Playlist?", "Delete", func(gtx C, w, pad, y int) (int, bool, bool) {
		y += u.paragraph(gtx, rect(pad, y, w-2*pad, 0), body, u.th.text2,
			"Delete “"+p.Name+"” from your library? Its songs will stay in your library.", 0)
		return y + gtx.Dp(20), true, false
	}, buttonDanger, func() {
		u.run(func() error {
			if err := u.b.Library.DeletePlaylist(p.ID); err != nil {
				return err
			}
			u.post(func() {
				if u.here() == (route{"playlist", p.ID}) {
					u.goTo("albums", "")
				}
			})
			return nil
		})
	})
}

func (u *UI) playlistDialog(title, action string, content func(C, int, int, int) (int, bool, bool), kind buttonKind, confirm func()) {
	u.openDialog(&dialog{id: "playlist-dialog", title: title, width: 376, draw: func(gtx C, w int) int {
		pad := gtx.Dp(20)
		h := gtx.Dp(32)
		u.label(gtx, rect(pad, pad, w-2*pad, h), title2, u.th.text, title)
		y, enabled, submitted := content(gtx, w, pad, pad+h+gtx.Dp(8))
		bw := u.buttonWidth(gtx, action, "")
		x := w - pad - bw
		cancel := u.buttonWidth(gtx, "Cancel", "")
		if u.button(gtx, title+"/cancel", rect(x-gtx.Dp(8)-cancel, y, cancel, h), "Cancel", "", buttonNormal, true) {
			u.dialog = nil
		}
		if clicked := u.button(gtx, title+"/confirm", rect(x, y, bw, h), action, "", kind, enabled); enabled && (clicked || submitted) {
			u.dialog = nil
			confirm()
		}
		return y + h + pad
	}})
}
