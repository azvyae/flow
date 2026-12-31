package library

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/library/tags/tagtest"
)

// smallLibrary: three albums by two artists, lossless and lossy, with years.
func smallLibrary(t *testing.T) *env {
	e := newEnv(t)
	e.album("Alpha/Blue", "Alpha", "Blue", 3, func(i int, s *tagtest.Spec) { s.Date = "1999"; s.Picture = blue })
	e.album("Alpha/Red", "Alpha", "Red", 2, func(i int, s *tagtest.Spec) { s.Date = "2005"; s.Picture = red })
	for i := 1; i <= 2; i++ {
		e.write(fmt.Sprintf("Beta/Lossy/%02d.mp3", i), tagtest.Spec{
			Title: fmt.Sprintf("Lossy Song %d", i), Artists: []string{"Beta"}, Album: "Lossy", AlbumArtists: []string{"Beta"}, Track: i, Date: "2010",
		})
	}
	e.scan()
	return e
}

func TestListQueries(t *testing.T) {
	e := smallLibrary(t)
	ctx := context.Background()

	page, err := e.lib.Tracks(ctx, core.ListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 7 || len(page.Items) != 7 || page.Offset != 0 {
		t.Fatalf("tracks page: total %d, %d items", page.Total, len(page.Items))
	}
	if page, _ = e.lib.Tracks(ctx, core.ListQuery{Offset: 5, Limit: 5}); page.Total != 7 || len(page.Items) != 2 || page.Offset != 5 {
		t.Fatalf("second page: %+v", page)
	}
	if page, _ = e.lib.Tracks(ctx, core.ListQuery{Offset: 50}); page.Total != 7 || len(page.Items) != 0 {
		t.Fatalf("page past the end: %+v", page)
	}

	sorted := func(q core.ListQuery) []string { return titles(e.tracks(q)) }
	if got := sorted(core.ListQuery{Sort: "album"}); !reflect.DeepEqual(got, []string{
		"Blue Song 1", "Blue Song 2", "Blue Song 3", "Lossy Song 1", "Lossy Song 2", "Red Song 1", "Red Song 2"}) {
		t.Errorf("by album: %q", got)
	}
	if got := sorted(core.ListQuery{Sort: "artist", Desc: true}); got[0] != "Lossy Song 1" || got[2] != "Blue Song 1" {
		t.Errorf("by artist, descending: %q", got)
	}
	if got := sorted(core.ListQuery{Sort: "year", Desc: true}); got[0] != "Lossy Song 1" || got[6][:4] != "Blue" {
		t.Errorf("by year, descending: %q", got)
	}
	// The fake prober gives all five FLAC tracks the same duration.
	var durations []int64
	for _, track := range e.tracks(core.ListQuery{Sort: "duration"}) {
		durations = append(durations, track.DurationMs)
	}
	if want := []int64{200_000, 200_000, 200_000, 200_000, 200_000, 204_000, 204_000}; !reflect.DeepEqual(durations, want) {
		t.Errorf("by duration: got %v, want %v", durations, want)
	}
	if got := sorted(core.ListQuery{Sort: "added", Desc: true}); len(got) != 7 {
		t.Errorf("by added: %q", got)
	}
	if got := sorted(core.ListQuery{LosslessOnly: true}); len(got) != 5 {
		t.Errorf("lossless only: %q", got)
	}
	if got := sorted(core.ListQuery{Filter: "red so"}); !reflect.DeepEqual(got, []string{"Red Song 1", "Red Song 2"}) {
		t.Errorf("filter: %q", got)
	}
	if got := sorted(core.ListQuery{Filter: "beta"}); len(got) != 2 {
		t.Errorf("filter by artist: %q", got)
	}
	if got := sorted(core.ListQuery{Filter: "nothing-like-this"}); len(got) != 0 {
		t.Errorf("filter without match: %q", got)
	}
	if got := sorted(core.ListQuery{Filter: "  ?!  "}); len(got) != 0 {
		t.Errorf("filter of punctuation: %q", got)
	}

	albums := func(q core.ListQuery) []string { return albumTitles(e.albums(q)) }
	if got := albums(core.ListQuery{}); !reflect.DeepEqual(got, []string{"Blue", "Lossy", "Red"}) {
		t.Errorf("albums: %q", got)
	}
	if got := albums(core.ListQuery{Sort: "year", Desc: true}); !reflect.DeepEqual(got, []string{"Lossy", "Red", "Blue"}) {
		t.Errorf("albums by year: %q", got)
	}
	if got := albums(core.ListQuery{Sort: "artist"}); !reflect.DeepEqual(got, []string{"Blue", "Red", "Lossy"}) {
		t.Errorf("albums by artist: %q", got)
	}
	if got := albums(core.ListQuery{LosslessOnly: true}); !reflect.DeepEqual(got, []string{"Blue", "Red"}) {
		t.Errorf("lossless albums: %q", got)
	}
	if got := albums(core.ListQuery{Filter: "alp"}); !reflect.DeepEqual(got, []string{"Blue", "Red"}) {
		t.Errorf("albums filtered by artist: %q", got)
	}
	ap, _ := e.lib.Albums(ctx, core.ListQuery{Limit: 2})
	if ap.Total != 3 || len(ap.Items) != 2 || ap.Items[0].Tracks == nil || len(ap.Items[0].Tracks) != 0 {
		t.Errorf("album page: %+v", ap)
	}

	if got := artistNames(e.artists(core.ListQuery{LosslessOnly: true})); !reflect.DeepEqual(got, []string{"Alpha"}) {
		t.Errorf("lossless artists: %q", got)
	}
	if got := artistNames(e.artists(core.ListQuery{Filter: "be"})); !reflect.DeepEqual(got, []string{"Beta"}) {
		t.Errorf("filtered artists: %q", got)
	}
	arp, _ := e.lib.Artists(ctx, core.ListQuery{Limit: 1, Offset: 1})
	if arp.Total != 2 || len(arp.Items) != 1 || arp.Items[0].Name != "Beta" || arp.Items[0].ArtworkURL != "" {
		t.Errorf("artist page: %+v", arp)
	}
}

func TestDetailQueriesAndContexts(t *testing.T) {
	e := smallLibrary(t)
	ctx := context.Background()

	blueAlbum := e.albumByTitle("Blue")
	if blueAlbum.Year != 1999 || blueAlbum.DurationMs != 600_000 || blueAlbum.ArtworkURL == "" || blueAlbum.AddedAt == 0 {
		t.Errorf("album %+v", blueAlbum)
	}
	tr, err := e.lib.Track(ctx, blueAlbum.Tracks[1].ID)
	if err != nil || !reflect.DeepEqual(tr, blueAlbum.Tracks[1]) {
		t.Errorf("Track: %+v, %v", tr, err)
	}
	if path, err := e.lib.TrackPath(ctx, tr.ID); err != nil || path != e.music+"/Alpha/Blue/02.flac" && path != e.music+`\Alpha\Blue\02.flac` {
		t.Errorf("TrackPath: %q, %v", path, err)
	}
	got, err := e.lib.TracksByID(ctx, []string{blueAlbum.Tracks[2].ID, "local:track:99999", blueAlbum.Tracks[0].ID})
	if err != nil || !reflect.DeepEqual(titles(got), []string{"Blue Song 3", "Blue Song 1"}) {
		t.Errorf("TracksByID: %q, %v", titles(got), err)
	}

	artist, err := e.lib.Artist(ctx, blueAlbum.Artists[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if artist.Name != "Alpha" || artist.AlbumCount != 2 || artist.TrackCount != 5 || !reflect.DeepEqual(albumTitles(artist.Albums), []string{"Red", "Blue"}) {
		t.Errorf("artist %+v (albums %q)", artist, albumTitles(artist.Albums))
	}
	if artist.ArtworkURL != e.albumByTitle("Red").ArtworkURL {
		t.Errorf("artist picture %q is not the newest album's cover", artist.ArtworkURL)
	}

	recent, err := e.lib.RecentlyAdded(ctx, 2)
	if err != nil || len(recent) != 2 {
		t.Fatalf("RecentlyAdded: %d, %v", len(recent), err)
	}
	if recent[0].AddedAt < recent[1].AddedAt {
		t.Errorf("RecentlyAdded is not newest first")
	}

	ctxTracks := func(id string) []string {
		items, err := e.lib.ContextTracks(ctx, id)
		if err != nil {
			t.Fatalf("ContextTracks(%s): %v", id, err)
		}
		return titles(items)
	}
	if got := ctxTracks(blueAlbum.ID); !reflect.DeepEqual(got, []string{"Blue Song 1", "Blue Song 2", "Blue Song 3"}) {
		t.Errorf("album context: %q", got)
	}
	// An artist plays oldest album first.
	if got := ctxTracks(artist.ID); !reflect.DeepEqual(got, []string{"Blue Song 1", "Blue Song 2", "Blue Song 3", "Red Song 1", "Red Song 2"}) {
		t.Errorf("artist context: %q", got)
	}
	if got := ctxTracks(SongsContext); len(got) != 7 || got[0] != "Blue Song 1" || got[6] != "Red Song 2" {
		t.Errorf("songs context: %q", got)
	}
	pl, _ := e.lib.CreatePlaylist(ctx, "Mix")
	_ = e.lib.AddToPlaylist(ctx, pl.ID, []string{blueAlbum.Tracks[2].ID, blueAlbum.Tracks[0].ID})
	if got := ctxTracks(pl.ID); !reflect.DeepEqual(got, []string{"Blue Song 3", "Blue Song 1"}) {
		t.Errorf("playlist context: %q", got)
	}

	for _, id := range []string{"local:track:999", "local:album:999", "local:artist:999", "local:playlist:999"} {
		if _, err := e.lib.ContextTracks(ctx, id); id != "local:track:999" && !errors.Is(err, ErrNotFound) {
			t.Errorf("ContextTracks(%s): %v, want ErrNotFound", id, err)
		}
	}
	for _, id := range []string{"", "spotify:album:abc", "local:album:", "local:album:x", "local:album:-1", "local:album:1;DROP", "local:track:1"} {
		if _, err := e.lib.ContextTracks(ctx, id); !errors.Is(err, ErrBadID) {
			t.Errorf("ContextTracks(%q): %v, want ErrBadID", id, err)
		}
		if _, err := e.lib.Album(ctx, id); !errors.Is(err, ErrBadID) {
			t.Errorf("Album(%q): %v, want ErrBadID", id, err)
		}
	}
	if _, err := e.lib.Track(ctx, "local:track:999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Track: %v", err)
	}
	if _, err := e.lib.TrackPath(ctx, "local:track:999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("TrackPath: %v", err)
	}
	if _, err := e.lib.Album(ctx, "local:album:999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Album: %v", err)
	}
	if _, err := e.lib.Artist(ctx, "local:artist:999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Artist: %v", err)
	}
}

func TestSearch(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	add := func(path, title, artist, album string) {
		e.write(path, tagtest.Spec{Title: title, Artists: []string{artist}, Album: album, AlbumArtists: []string{artist}})
	}
	add("1/a.flac", "Homogenic Dreams", "Someone", "Other")      // "homogenic" in the title
	add("2/a.flac", "Jóga", "Björk", "Homogenic")                // in the album
	add("2/b.flac", "Bachelorette", "Björk", "Homogenic")        // in the album
	add("4/a.flac", "Hunter", "Homogenic Band", "Third")         // in the artist
	add("5/a.flac", "Blue", "Joni Mitchell", "Blue")             // short title
	add("6/a.flac", "Blue Moon Rising Over the Hills", "X", "Y") // long title with the same word
	add("7/a.flac", "Ænima", "Tool", "Ænima")
	add("8/a.flac", "Señorita", "Motörhead", "Straße")
	e.scan()

	search := func(text string) core.SearchResults {
		res, err := e.lib.Search(ctx, text, 0)
		if err != nil {
			t.Fatalf("Search(%q): %v", text, err)
		}
		return res
	}

	// Ranked title over artist over album.
	if got := titles(search("homogenic").Tracks); !reflect.DeepEqual(got[:2], []string{"Homogenic Dreams", "Hunter"}) || len(got) != 4 {
		t.Errorf("ranking: %q", got)
	}
	// Inside a tier the closer match comes first.
	if got := titles(search("blue").Tracks); !reflect.DeepEqual(got, []string{"Blue", "Blue Moon Rising Over the Hills"}) {
		t.Errorf("closeness: %q", got)
	}
	// Every word is a prefix, words may sit in different fields, and
	// diacritics and case do not matter in either direction.
	for query, want := range map[string][]string{
		"bjo hom":      {"Bachelorette", "Jóga"},
		"BJORK joga":   {"Jóga"},
		"björk jóga":   {"Jóga"},
		"joga bjork":   {"Jóga"},
		"aenima":       {"Ænima"},
		"senorita mot": {"Señorita"},
		"strasse":      {"Señorita"},
		"straße":       {"Señorita"},
		"motorhead":    {"Señorita"},
		"bjork xyz":    {},
		"jog":          {"Jóga"},
		"oga":          {}, // a prefix, not a substring
		"":             {},
		"   ":          {},
		`"*) OR (`:     {},
		"hom*":         {"Bachelorette", "Homogenic Dreams", "Hunter", "Jóga"},
	} {
		got := titles(search(query).Tracks)
		sortStrings(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Search(%q) tracks = %q, want %q", query, got, want)
		}
	}

	res := search("homogenic")
	if got := albumTitles(res.Albums); !reflect.DeepEqual(got, []string{"Homogenic", "Third"}) {
		t.Errorf("albums: %q", got) // title match first, then the artist match
	}
	if got := artistNames(res.Artists); !reflect.DeepEqual(got, []string{"Homogenic Band"}) {
		t.Errorf("artists: %q", got)
	}
	if got := artistNames(search("bjo").Artists); !reflect.DeepEqual(got, []string{"Björk"}) {
		t.Errorf("artist prefix: %q", got)
	}

	pl, _ := e.lib.CreatePlaylist(ctx, "Björk's Best")
	_, _ = e.lib.CreatePlaylist(ctx, "Road Trip")
	if got := search("bjork be").Playlists; len(got) != 1 || got[0].ID != pl.ID {
		t.Errorf("playlists: %+v", got)
	}

	// The limit applies per kind.
	res, _ = e.lib.Search(ctx, "homogenic", 1)
	if len(res.Tracks) != 1 || res.Tracks[0].Title != "Homogenic Dreams" || len(res.Albums) != 1 {
		t.Errorf("limit 1: %q, %d albums", titles(res.Tracks), len(res.Albums))
	}

	// A removed track leaves the search index too.
	_ = removeFile(e, "2/a.flac")
	e.scan()
	if got := titles(search("joga").Tracks); len(got) != 0 {
		t.Errorf("removed track still found: %q", got)
	}
}
