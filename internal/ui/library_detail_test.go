package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/azvyae/flow/internal/core"
)

func stageAlbums(t *testing.T, s *stage) []core.Album {
	t.Helper()
	page, err := s.u.b.Library.Albums(core.ListQuery{Limit: 10})
	if err != nil || len(page.Items) == 0 {
		t.Fatalf("albums = %v, %v", page.Items, err)
	}
	return page.Items
}

func TestGioDetailPictures(t *testing.T) {
	for _, tc := range []struct {
		name, theme string
		size        image.Point
	}{
		{"wide", "light", image.Pt(1180, 760)},
		{"compact", "dark", image.Pt(880, 560)},
		{"wide", "dark", image.Pt(1180, 760)},
		{"compact", "light", image.Pt(880, 560)},
	} {
		t.Run(tc.name+"-"+tc.theme, func(t *testing.T) {
			s := newStage(t, 8)
			s.size = tc.size
			s.u.reduced = true
			s.u.settings.Appearance = tc.theme
			s.u.applyTheme()
			a := stageAlbums(t, s)[0]
			s.u.goTo("album", a.ID)
			s.settle()
			if s.u.details.album.val.ID != a.ID {
				t.Fatalf("album detail = %q", s.u.details.album.val.ID)
			}
			s.picture("detail-album-" + tc.name + "-" + tc.theme)
			s.u.search.SetText("Lantern")
			s.u.goTo("search", "")
			s.settle()
			if len(s.u.results.local.val.Tracks) == 0 {
				t.Fatal("search returned no tracks")
			}
			s.picture("detail-search-" + tc.name + "-" + tc.theme)
		})
	}
}

func TestGioDetailPlaylistKeyboardAndDrag(t *testing.T) {
	s := newStage(t, 3)
	s.u.reduced = true
	lib := s.u.b.Library
	a, err := lib.Album(stageAlbums(t, s)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	p, err := lib.CreatePlaylist("Evening Listening")
	if err != nil {
		t.Fatal(err)
	}
	ids := trackIDs(a.Tracks[:3])
	if err := lib.AddToPlaylist(p.ID, ids); err != nil {
		t.Fatal(err)
	}
	s.u.goTo("playlist", p.ID)
	s.settle()
	const rowY = 290
	assertOrder := func(want ...string) {
		t.Helper()
		got, err := lib.Playlist(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Tracks) != len(want) {
			t.Fatalf("playlist length = %d, want %d", len(got.Tracks), len(want))
		}
		for i, id := range want {
			if got.Tracks[i].ID != id {
				t.Fatalf("track %d = %s, want %s", i, got.Tracks[i].ID, id)
			}
		}
	}
	s.click(370, rowY)
	s.key(key.NameDownArrow, key.ModAlt)
	assertOrder(ids[1], ids[0], ids[2])
	s.key(key.NameDeleteForward, 0)
	assertOrder(ids[1], ids[2])
	for _, e := range []pointer.Event{
		{Kind: pointer.Move, Position: f32.Pt(267, rowY)},
		{Kind: pointer.Press, Position: f32.Pt(267, rowY), Buttons: pointer.ButtonPrimary},
		{Kind: pointer.Move, Position: f32.Pt(267, rowY+48), Buttons: pointer.ButtonPrimary},
		{Kind: pointer.Release, Position: f32.Pt(267, rowY+48)},
	} {
		e.Source = pointer.Mouse
		e.Time = time.Duration(time.Now().UnixNano())
		s.router.Queue(e)
		s.frame()
	}
	s.settle()
	assertOrder(ids[2], ids[1])
	s.picture("detail-playlist")
}

func TestGioDetailSearchKeys(t *testing.T) {
	s := newStage(t, 4)
	s.u.reduced = true
	searchY := 24
	if mac {
		searchY = 64
	}
	s.click(88, searchY)
	s.router.Queue(key.EditEvent{Text: "Paper Harbours"})
	s.settle()
	r := s.u.results.local.val
	if len(r.Artists) == 0 || len(r.Tracks) == 0 {
		t.Fatalf("search = %+v", r)
	}
	for range len(r.Tracks) + len(r.Albums) + 1 {
		s.router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
		s.frame()
	}
	s.key(key.NameReturn, 0)
	if got := s.u.here(); got != (route{"artist", r.Artists[0].ID}) {
		t.Fatalf("route = %+v, want artist %s", got, r.Artists[0].ID)
	}
}

func TestGioDetailQueueRemoveClear(t *testing.T) {
	s := newStage(t, 3)
	s.u.reduced = true
	a, err := s.u.b.Library.Album(stageAlbums(t, s)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.u.b.Player.EnqueueLast(trackIDs(a.Tracks[:4])); err != nil {
		t.Fatal(err)
	}
	s.u.showQ = true
	s.settle()
	if got := len(s.u.queue.Upcoming); got != 3 {
		t.Fatalf("upcoming length = %d", got)
	}
	s.picture("detail-queue")
	s.click(990, 262)
	s.key(key.NameDeleteForward, 0)
	if got := len(s.u.queue.Upcoming); got != 2 {
		t.Fatalf("upcoming after delete = %d", got)
	}
	s.click(1134, 98)
	if got := len(s.u.queue.Upcoming); got != 0 {
		t.Fatalf("upcoming after clear = %d", got)
	}
}

func TestGioDetailPlaylistDialogs(t *testing.T) {
	s := newStage(t, 2)
	s.u.reduced = true
	a, err := s.u.b.Library.Album(stageAlbums(t, s)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	s.u.newPlaylist([]string{a.Tracks[0].ID})
	s.settle()
	s.router.Queue(key.EditEvent{Text: "Late Night"})
	s.key(key.NameReturn, 0)
	lists, err := s.u.b.Library.Playlists()
	if err != nil || len(lists) != 1 || lists[0].Name != "Late Night" || lists[0].TrackCount != 1 {
		t.Fatalf("created playlists = %+v, %v", lists, err)
	}
	s.u.renamePlaylist(lists[0])
	s.settle()
	s.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: len("Late Night")}, Text: "Night Drive"})
	s.key(key.NameReturn, 0)
	p, err := s.u.b.Library.Playlist(lists[0].ID)
	if err != nil || p.Name != "Night Drive" {
		t.Fatalf("renamed playlist = %+v, %v", p, err)
	}

	s.u.deletePlaylist(p)
	s.settle()
	if _, err := s.u.b.Library.Playlist(p.ID); err != nil {
		t.Fatal("playlist disappeared before confirmation")
	}
	s.key(key.NameEscape, 0)
	if s.u.dialog != nil {
		t.Fatal("Escape left the deletion confirmation open")
	}
	s.u.deletePlaylist(p)
	s.settle()
	r := s.u.dialog
	x := s.size.X/2 + 126
	y := (s.size.Y+r.measured)/2 - 36
	s.click(x, y)
	lists, err = s.u.b.Library.Playlists()
	if err != nil || len(lists) != 0 {
		t.Fatalf("playlists after deletion = %+v, %v", lists, err)
	}
}

func TestGioDetailSpotifySearchSection(t *testing.T) {
	s := newStage(t, 2)
	s.u.reduced = true
	s.u.search.SetText("Lantern")
	s.u.goTo("search", "")
	s.u.spotify.LoggedIn = true
	s.u.spotify.User = &core.SpotifyUser{ID: "stage-user"}
	local := core.Track{ID: "local:track:1", Source: core.SourceLocal, Title: "Lantern", Playable: true}
	remote := core.Track{
		ID: "spotify:track:stage", Source: core.SourceSpotify, Title: "Lantern", Playable: true,
		ExternalURL: "https://open.spotify.com/track/stage",
	}
	s.u.results = searchState{
		query: "Lantern", start: time.Now().Add(-time.Second), serial: 1, active: -1,
		local: resource[core.SearchResults]{
			key: fmt.Sprint("1/", s.u.revision), ready: true, val: core.SearchResults{Tracks: []core.Track{local}},
		},
		spotify: resource[core.SearchResults]{
			key: s.u.detailKey("spotify:search:1"), ready: true, val: core.SearchResults{Tracks: []core.Track{remote}},
		},
	}
	s.settle()
	for _, id := range []string{"search/Library/0", "search/Spotify/0", "search/spotify"} {
		if _, ok := s.u.clicks[id]; !ok {
			t.Fatalf("missing control %s", id)
		}
	}
	s.picture("detail-search-spotify")
	s.press(400, 405, pointer.ButtonSecondary)
	var spotifyLink bool
	for id := range s.u.clicks {
		spotifyLink = spotifyLink || strings.HasPrefix(id, "track-menu/Open in Spotify")
		if strings.HasPrefix(id, "track-menu/Add to Playlist") || strings.HasPrefix(id, "track-menu/Play Next") {
			t.Fatalf("Spotify menu included %s", id)
		}
	}
	if !spotifyLink {
		t.Fatal("Spotify track menu has no link back")
	}
}
