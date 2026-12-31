package library

import (
	"context"
	"reflect"
	"testing"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/library/tags"
	"github.com/azvyae/swara/internal/library/tags/tagtest"
)

func TestFoldAndSortKey(t *testing.T) {
	for in, want := range map[string]string{
		"Beyoncé":           "beyonce",
		"BEYONCE":           "beyonce",
		"Beyonce\u0301":     "beyonce", // decomposed form
		"Sigur Rós":         "sigur ros",
		"Motörhead":         "motorhead",
		"Mötley  Crüe ":     "motley crue",
		"Ｆｕｌｌｗｉｄｔｈ":         "fullwidth",
		"Don’t Stop":        "don't stop",
		"Straße":            "strasse",
		"Ærø":               "aero",
		"Łódź":              "lodz",
		"日本語":               "日本語",
		"Ελληνικά":          "ελληνικα",
		"already folded 12": "already folded 12",
		"":                  "",
	} {
		if got := fold(in); got != want {
			t.Errorf("fold(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"The Beatles":              "beatles",
		"the the":                  "the",
		"A Tribe Called Quest":     "tribe called quest",
		"An Awesome Wave":          "awesome wave",
		"A":                        "a",
		"The":                      "the",
		"Them":                     "them",
		"Anthrax":                  "anthrax",
		"...And Justice for All":   "and justice for all",
		"(What's the Story) Glory": "what's the story) glory",
		"Élan":                     "elan",
		"Track 2":                  "track 000002",
		"Track 10":                 "track 000010",
		"1999":                     "001999",
		"!!!":                      "!!!",
	} {
		if got := sortKey(in); got != want {
			t.Errorf("sortKey(%q) = %q, want %q", in, got, want)
		}
	}
	if !(sortKey("Track 2") < sortKey("Track 10")) {
		t.Error("numbers do not sort naturally")
	}
}

func TestListsIgnoreCaseDiacriticsAndArticles(t *testing.T) {
	e := newEnv(t)
	names := []string{"The Beatles", "an Albatross", "Édith Piaf", "beck", "A Perfect Circle", "Zappa", "Élan Vital", "ABBA"}
	for i, n := range names {
		e.write("x/"+string(rune('a'+i))+".flac", tagtest.Spec{Title: n, Artists: []string{n}, Album: n, AlbumArtists: []string{n}})
	}
	e.scan()
	want := []string{"ABBA", "an Albatross", "The Beatles", "beck", "Édith Piaf", "Élan Vital", "A Perfect Circle", "Zappa"}
	if got := artistNames(e.artists(core.ListQuery{})); !reflect.DeepEqual(got, want) {
		t.Errorf("artists\n got %q\nwant %q", got, want)
	}
	if got := titles(e.tracks(core.ListQuery{})); !reflect.DeepEqual(got, want) {
		t.Errorf("tracks\n got %q\nwant %q", got, want)
	}
	if got := albumTitles(e.albums(core.ListQuery{})); !reflect.DeepEqual(got, want) {
		t.Errorf("albums\n got %q\nwant %q", got, want)
	}
	desc := albumTitles(e.albums(core.ListQuery{Desc: true}))
	for i := range want {
		if desc[i] != want[len(want)-1-i] {
			t.Fatalf("descending albums %q", desc)
		}
	}
}

func TestAlbumGrouping(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tr := func(path, title, artist, album, albumArtist string, mod ...func(*tagtest.Spec)) {
		s := tagtest.Spec{Title: title, Artists: []string{artist}, Album: album}
		if albumArtist != "" {
			s.AlbumArtists = []string{albumArtist}
		}
		for _, m := range mod {
			m(&s)
		}
		e.write(path, s)
	}
	num := func(disc, track int) func(*tagtest.Spec) {
		return func(s *tagtest.Spec) { s.Disc, s.Track = disc, track }
	}

	// One album whose tags differ in case, accents and Unicode form.
	tr("Sigur/Agaetis/1.flac", "G1", "Sigur Rós", "Ágætis Byrjun", "Sigur Rós", num(0, 1))
	tr("Sigur/Agaetis/2.flac", "G2", "sigur ros", "ÁGÆTIS BYRJUN", "SIGUR ROS", num(0, 2))
	tr("Sigur/Agaetis/3.flac", "G3", "Sigur Ro\u0301s", "A\u0301gætis byrjun", "Sigur Ro\u0301s", num(0, 3))

	// Two different albums that share a title: different album artists.
	tr("Queen/Greatest Hits/1.flac", "Q1", "Queen", "Greatest Hits", "Queen")
	tr("ABBA/Greatest Hits/1.flac", "B1", "ABBA", "Greatest Hits", "ABBA")

	// Same artist, same title, two folders: two albums (self-titled albums,
	// or a FLAC and an MP3 copy).
	tr("Weezer/Weezer (1994)/1.flac", "Blue 1", "Weezer", "Weezer", "Weezer")
	tr("Weezer/Weezer (2001)/1.flac", "Green 1", "Weezer", "Weezer", "Weezer")

	// A compilation with the flag and no album artist.
	comp := func(s *tagtest.Spec) { s.Compilation = true }
	tr("Comps/Now 1/1.flac", "N1", "Artist One", "Now 1", "", comp)
	tr("Comps/Now 1/2.flac", "N2", "Artist Two", "Now 1", "", comp)

	// No album artist and no flag, different artists in one folder: still
	// one album, by "Various Artists".
	tr("Comps/Mixtape/1.flac", "M1", "Uno", "Mixtape", "")
	tr("Comps/Mixtape/2.flac", "M2", "Dos", "Mixtape", "")
	tr("Comps/Mixtape/3.flac", "M3", "Tres", "Mixtape", "")

	// No album artist, one artist with guests on some tracks: the artist
	// most tracks share owns the album.
	tr("Solo/Guests/1.flac", "S1", "Main", "Guests", "")
	tr("Solo/Guests/2.flac", "S2", "Main", "Guests", "")
	tr("Solo/Guests/3.flac", "S3", "Main feat. Guest", "Guests", "")

	// Discs in their own folders are one album, in disc order.
	tr("Box/Set/CD1/1.flac", "D1T1", "Box", "Set", "Box", num(0, 1))
	tr("Box/Set/CD1/2.flac", "D1T2", "Box", "Set", "Box", num(0, 2))
	tr("Box/Set/CD2/1.flac", "D2T1", "Box", "Set", "Box", num(0, 1))
	tr("Box/Live (Disc 1)/1.flac", "L1", "Box", "Live", "Box", num(1, 1))
	tr("Box/Live (Disc 2)/1.flac", "L2", "Box", "Live", "Box", num(2, 1))

	// Several album artists.
	e.write("Duo/Raising Sand/1.flac", tagtest.Spec{Title: "R1", Artists: []string{"Robert Plant", "Alison Krauss"}, Album: "Raising Sand", AlbumArtists: []string{"Robert Plant", "Alison Krauss"}})

	e.scan()

	// The first spelling received from the scan workers becomes the display
	// spelling. Look up the album by the shared form of all three titles.
	matches := e.albums(core.ListQuery{Filter: "Ágætis Byrjun"})
	if len(matches) != 1 {
		t.Fatalf("accent/case variants produced %d albums", len(matches))
	}
	agaetis, err := e.lib.Album(ctx, matches[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if agaetis.TrackCount != 3 || !reflect.DeepEqual(titles(agaetis.Tracks), []string{"G1", "G2", "G3"}) {
		t.Errorf("accent/case variants: %d tracks %q", agaetis.TrackCount, titles(agaetis.Tracks))
	}
	if len(agaetis.Artists) != 1 || fold(agaetis.Artists[0].Name) != "sigur ros" {
		t.Errorf("album artists %+v", agaetis.Artists)
	}

	count := map[string]int{}
	byArtist := map[string]string{}
	for _, a := range e.albums(core.ListQuery{}) {
		count[a.Title]++
		if len(a.Artists) > 0 {
			byArtist[a.Title+"/"+a.Artists[0].Name] = a.ID
		}
	}
	if count["Greatest Hits"] != 2 || byArtist["Greatest Hits/Queen"] == "" || byArtist["Greatest Hits/ABBA"] == "" {
		t.Errorf("Greatest Hits: %d albums, %v", count["Greatest Hits"], byArtist)
	}
	if count["Weezer"] != 2 {
		t.Errorf("Weezer: %d albums, want 2", count["Weezer"])
	}
	for _, title := range []string{"Now 1", "Mixtape"} {
		a := e.albumByTitle(title)
		if len(a.Artists) != 1 || a.Artists[0].Name != variousArtists {
			t.Errorf("%s: artists %+v, want %s", title, a.Artists, variousArtists)
		}
		for _, tr := range a.Tracks {
			if tr.AlbumArtist != variousArtists {
				t.Errorf("%s/%s: album artist %q", title, tr.Title, tr.AlbumArtist)
			}
		}
	}
	if a := e.albumByTitle("Mixtape"); a.TrackCount != 3 {
		t.Errorf("Mixtape has %d tracks", a.TrackCount)
	}
	if a := e.albumByTitle("Guests"); a.TrackCount != 3 || len(a.Artists) != 1 || a.Artists[0].Name != "Main" {
		t.Errorf("Guests: %d tracks by %+v", a.TrackCount, a.Artists)
	}
	set := e.albumByTitle("Set")
	if !reflect.DeepEqual(titles(set.Tracks), []string{"D1T1", "D1T2", "D2T1"}) {
		t.Errorf("Set: %q", titles(set.Tracks))
	}
	if set.Tracks[2].DiscNumber != 2 {
		t.Errorf("disc number from the folder name: %d", set.Tracks[2].DiscNumber)
	}
	if live := e.albumByTitle("Live"); !reflect.DeepEqual(titles(live.Tracks), []string{"L1", "L2"}) {
		t.Errorf("Live: %q", titles(live.Tracks))
	}
	sand := e.albumByTitle("Raising Sand")
	if len(sand.Artists) != 2 || sand.Artists[0].Name != "Robert Plant" || sand.Artists[1].Name != "Alison Krauss" {
		t.Errorf("Raising Sand artists %+v", sand.Artists)
	}

	// Artists: album artists and track artists, each once.
	var various core.Artist
	names := map[string]core.Artist{}
	for _, a := range e.artists(core.ListQuery{}) {
		if _, dup := names[fold(a.Name)]; dup {
			t.Errorf("artist %q listed twice", a.Name)
		}
		names[fold(a.Name)] = a
		if a.Name == variousArtists {
			various = a
		}
	}
	if a := names["sigur ros"]; a.TrackCount != 3 || a.AlbumCount != 1 {
		t.Errorf("Sigur Rós: %+v", a)
	}
	if various.AlbumCount != 2 || various.TrackCount != 5 {
		t.Errorf("Various Artists: %+v", various)
	}
	if a := names["alison krauss"]; a.AlbumCount != 1 || a.TrackCount != 1 {
		t.Errorf("second album artist: %+v", a)
	}
	// An artist page lists own albums first, then appearances.
	uno, err := e.lib.Artist(ctx, names["uno"].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(albumTitles(uno.Albums), []string{"Mixtape"}) || uno.AlbumCount != 1 {
		t.Errorf("Uno: %q", albumTitles(uno.Albums))
	}
	weezer, _ := e.lib.Artist(ctx, names["weezer"].ID)
	if len(weezer.Albums) != 2 || weezer.TrackCount != 2 {
		t.Errorf("Weezer: %d albums, %d tracks", len(weezer.Albums), weezer.TrackCount)
	}
}

func TestFallbackToFileAndFolderNames(t *testing.T) {
	root := "/music"
	cases := []struct {
		path string
		tags *tags.Tags
		want trackMeta
	}{
		{"/music/Pink Floyd/Animals/02 - Dogs.flac", nil,
			trackMeta{Title: "Dogs", Artists: []string{"Pink Floyd"}, Album: "Animals", Track: 2}},
		{"/music/Pink Floyd/The Wall/CD2/2-03 Hey You.flac", nil,
			trackMeta{Title: "Hey You", Artists: []string{"Pink Floyd"}, Album: "The Wall", Track: 3, Disc: 2}},
		{"/music/Daft Punk - Around the World.mp3", nil,
			trackMeta{Title: "Around the World", Artists: []string{"Daft Punk"}}},
		{"/music/Singles/loose.mp3", nil,
			trackMeta{Title: "loose", Album: "Singles"}},
		{"/music/1999.flac", nil, trackMeta{Title: "1999"}},
		// Tags win; only the gaps are filled.
		{"/music/X/Y/07 wrong.flac", &tags.Tags{Title: "Right", Artists: []string{"Tagged"}},
			trackMeta{Title: "Right", Artists: []string{"Tagged"}, Album: "Y"}},
		{"/music/X/Y/07 name.flac", &tags.Tags{Album: "Tagged Album", AlbumArtists: []string{"AA"}, Genres: []string{"Rock", "Pop"}},
			trackMeta{Title: "name", Artists: []string{"AA"}, Album: "Tagged Album", AlbumArtists: []string{"AA"}, Track: 7, Genre: "Rock, Pop"}},
	}
	for _, c := range cases {
		got := buildMeta(c.tags, c.path, root)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s\n got %+v\nwant %+v", c.path, got, c.want)
		}
	}

	// And through a real scan of files without any tags.
	e := newEnv(t)
	e.put("Pink Floyd/Animals/02 - Dogs.mp3", append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 400)...))
	e.put("Pink Floyd/Animals/03 - Pigs.mp3", append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 401)...))
	if st := e.scan(); st.Added != 2 || st.Errors != 0 {
		t.Fatalf("status %+v", st)
	}
	a := e.albumByTitle("Animals")
	if !reflect.DeepEqual(titles(a.Tracks), []string{"Dogs", "Pigs"}) || a.Artists[0].Name != "Pink Floyd" || a.Tracks[0].TrackNumber != 2 {
		t.Errorf("album from names: %+v", a)
	}
}
