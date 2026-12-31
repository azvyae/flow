package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/library/tags/tagtest"
)

func TestOpenTwiceAndReopen(t *testing.T) {
	e := newEnv(t)
	_, err := Open(context.Background(), Options{DataDir: e.data, CacheDir: e.cache})
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("second Open: err = %v, want ErrLocked", err)
	}
	e.album("A/One", "A", "One", 2)
	e.scan()
	if err := e.lib.Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.lib.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := e.lib.Stats(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("use after Close: err = %v, want ErrClosed", err)
	}
	// The data survives, and the folder is free again.
	e.open()
	stats, err := e.lib.Stats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Tracks != 2 || stats.Albums != 1 || stats.Artists != 1 {
		t.Fatalf("after reopen: %+v", stats)
	}
}

func TestSQLiteHasWhatWeNeed(t *testing.T) {
	e := newEnv(t)
	var mode string
	if err := e.lib.wdb.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
	rows, err := e.lib.rdb.Query("PRAGMA compile_options")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	fts5 := false
	for rows.Next() {
		var opt string
		_ = rows.Scan(&opt)
		fts5 = fts5 || opt == "ENABLE_FTS5"
	}
	if !fts5 {
		t.Fatal("SQLite was built without FTS5")
	}
	var version string
	_ = e.lib.rdb.QueryRow("SELECT sqlite_version()").Scan(&version)
	t.Logf("SQLite %s", version)
	// The reader pool must not be able to write.
	if _, err := e.lib.rdb.Exec("DELETE FROM folders"); err == nil {
		t.Fatal("a reader connection could write")
	}
}

func TestScanEveryFileType(t *testing.T) {
	e := newEnv(t)
	spec := func(i int, title string) tagtest.Spec {
		return tagtest.Spec{
			Title: title, Artists: []string{"Björk", "Thom Yorke"}, Album: "Selmasongs", AlbumArtists: []string{"Björk"},
			Track: i, TrackTotal: 8, Disc: 1, Date: "2000-09-18", Genre: "Soundtrack", Picture: red,
		}
	}
	files := []string{"01.flac", "02.m4a", "03.wav", "04.aiff", "05.aif", "06.mp3", "07.ogg", "08.opus"}
	for i, f := range files {
		e.write("Björk/Selmasongs/"+f, spec(i+1, "Song "+f))
	}
	e.put("Björk/Selmasongs/notes.txt", []byte("not audio"))
	e.put("Björk/Selmasongs/.hidden.flac", []byte("ignored"))

	st := e.scan()
	if st.Running || st.Total != 8 || st.Done != 8 || st.Added != 8 || st.Updated != 0 || st.Removed != 0 || st.Errors != 0 {
		t.Fatalf("status %+v", st)
	}
	if got := e.lib.ScanStatus(); got != st {
		t.Fatalf("ScanStatus() = %+v, want %+v", got, st)
	}
	album := e.albumByTitle("Selmasongs")
	if len(album.Tracks) != 8 || album.TrackCount != 8 || album.Year != 2000 {
		t.Fatalf("album %+v", album)
	}
	wantCodec := []string{"flac", "alac", "wav", "aiff", "aiff", "mp3", "vorbis", "opus"}
	for i, tr := range album.Tracks {
		if tr.TrackNumber != i+1 || tr.Title != "Song "+files[i] {
			t.Errorf("track %d is %q (number %d)", i, tr.Title, tr.TrackNumber)
		}
		if tr.Format == nil || tr.Format.Codec != wantCodec[i] {
			t.Errorf("%s: format %+v, want codec %s", files[i], tr.Format, wantCodec[i])
		}
		if tr.Source != core.SourceLocal || !tr.Playable || tr.DurationMs < 200_000 || tr.AddedAt == 0 {
			t.Errorf("%s: %+v", files[i], tr)
		}
		if len(tr.Artists) != 2 || tr.Artists[0].Name != "Björk" || tr.Artists[1].Name != "Thom Yorke" {
			t.Errorf("%s: artists %+v", files[i], tr.Artists)
		}
		if tr.AlbumArtist != "Björk" || tr.Album.ID != album.ID || tr.Album.Title != "Selmasongs" || tr.Genre != "Soundtrack" || tr.Year != 2000 || tr.DiscNumber != 1 {
			t.Errorf("%s: %+v", files[i], tr)
		}
		if tr.ArtworkURL == "" || tr.ArtworkURL != album.ArtworkURL {
			t.Errorf("%s: artwork %q, album has %q", files[i], tr.ArtworkURL, album.ArtworkURL)
		}
	}
	// The best format among the tracks: 24-bit/48 kHz ALAC beats 16/44.1.
	if f := album.Format; f == nil || f.Codec != "alac" || !f.Lossless || f.BitDepth != 24 || f.SampleRate != 48000 {
		t.Errorf("album format %+v", album.Format)
	}
	if got := artistNames(e.artists(core.ListQuery{})); !reflect.DeepEqual(got, []string{"Björk", "Thom Yorke"}) {
		t.Errorf("artists %q", got)
	}
	stats, _ := e.lib.Stats(context.Background())
	if stats.Tracks != 8 || stats.Albums != 1 || stats.Artists != 2 || stats.LosslessTracks != 5 || stats.SizeBytes == 0 || stats.DurationMs == 0 {
		t.Errorf("stats %+v", stats)
	}
}

func TestIncrementalRescan(t *testing.T) {
	e := newEnv(t)
	e.album("Artist/First", "Artist", "First", 3)
	e.album("Artist/Second", "Artist", "Second", 2)
	if st := e.scan(); st.Added != 5 {
		t.Fatalf("first scan %+v", st)
	}
	probes := e.prober.calls.Load()
	before := e.tracks(core.ListQuery{})

	// Nothing changed: nothing is read again.
	st := e.scan()
	if st.Total != 5 || st.Done != 5 || st.Added != 0 || st.Updated != 0 || st.Removed != 0 {
		t.Fatalf("idle rescan %+v", st)
	}
	if got := e.prober.calls.Load(); got != probes {
		t.Fatalf("idle rescan probed %d files", got-probes)
	}
	if after := e.tracks(core.ListQuery{}); !reflect.DeepEqual(before, after) {
		t.Fatal("idle rescan changed the tracks")
	}

	// One file is retagged (new size and time): only that one is read, and
	// it keeps its ID.
	old := e.trackByTitle("First Song 2")
	e.write("Artist/First/02.flac", tagtest.Spec{Title: "Renamed Song", Artists: []string{"Artist"}, Album: "First", AlbumArtists: []string{"Artist"}, Track: 2, Filler: 64})
	st = e.scan()
	if st.Added != 0 || st.Updated != 1 || st.Removed != 0 {
		t.Fatalf("after retag %+v", st)
	}
	if got := e.prober.calls.Load(); got != probes+1 {
		t.Fatalf("retag probed %d files, want 1", got-probes)
	}
	if now := e.trackByTitle("Renamed Song"); now.ID != old.ID || now.AddedAt != old.AddedAt {
		t.Fatalf("retagged track: ID %s (was %s), added %d (was %d)", now.ID, old.ID, now.AddedAt, old.AddedAt)
	}

	// A file disappears: its entry goes, and the album shrinks.
	if err := os.Remove(filepath.Join(e.music, "Artist", "First", "03.flac")); err != nil {
		t.Fatal(err)
	}
	st = e.scan()
	if st.Removed != 1 || st.Added != 0 || st.Updated != 0 || st.Total != 4 {
		t.Fatalf("after removal %+v", st)
	}
	if a := e.albumByTitle("First"); a.TrackCount != 2 || len(a.Tracks) != 2 {
		t.Fatalf("album after removal: %d tracks", a.TrackCount)
	}

	// The last tracks of an album disappear: album and stats follow.
	if err := os.RemoveAll(filepath.Join(e.music, "Artist", "Second")); err != nil {
		t.Fatal(err)
	}
	if st = e.scan(); st.Removed != 2 {
		t.Fatalf("after folder removal %+v", st)
	}
	if got := albumTitles(e.albums(core.ListQuery{})); !reflect.DeepEqual(got, []string{"First"}) {
		t.Fatalf("albums %q", got)
	}
	stats, _ := e.lib.Stats(context.Background())
	if stats.Tracks != 2 || stats.Albums != 1 || stats.Artists != 1 {
		t.Fatalf("stats %+v", stats)
	}
}

func TestRenamedFilesKeepTheirIDs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.album("Artist/Album", "Artist", "Album", 3, func(i int, s *tagtest.Spec) { s.Filler = i * 10 })
	e.write("Loose/song.mp3", tagtest.Spec{Title: "Convert Me", Artists: []string{"Artist"}, Album: "Singles"})
	e.scan()
	album := e.albumByTitle("Album")
	two := e.trackByTitle("Album Song 2")
	convert := e.trackByTitle("Convert Me")
	pl, err := e.lib.CreatePlaylist(ctx, "Keep")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.lib.AddToPlaylist(ctx, pl.ID, []string{two.ID, convert.ID}); err != nil {
		t.Fatal(err)
	}

	// A file is renamed inside its folder.
	dir := filepath.Join(e.music, "Artist", "Album")
	if err := os.Rename(filepath.Join(dir, "02.flac"), filepath.Join(dir, "02 - Album Song 2.flac")); err != nil {
		t.Fatal(err)
	}
	st := e.scan()
	if st.Added != 0 || st.Removed != 0 || st.Updated != 1 {
		t.Fatalf("after file rename %+v", st)
	}
	if got := e.trackByTitle("Album Song 2"); got.ID != two.ID {
		t.Fatalf("renamed file got ID %s, was %s", got.ID, two.ID)
	}
	if path, _ := e.lib.TrackPath(ctx, two.ID); path != filepath.Join(dir, "02 - Album Song 2.flac") {
		t.Fatalf("TrackPath = %s", path)
	}

	// The whole album folder is renamed: tracks and album keep their IDs.
	if err := os.Rename(dir, filepath.Join(e.music, "Artist", "Album (2001)")); err != nil {
		t.Fatal(err)
	}
	st = e.scan()
	if st.Added != 0 || st.Removed != 0 || st.Updated != 3 {
		t.Fatalf("after folder rename %+v", st)
	}
	moved := e.albumByTitle("Album")
	if moved.ID != album.ID {
		t.Fatalf("album ID changed from %s to %s", album.ID, moved.ID)
	}
	for i, tr := range moved.Tracks {
		if tr.ID != album.Tracks[i].ID {
			t.Fatalf("track %d: ID %s, was %s", i, tr.ID, album.Tracks[i].ID)
		}
	}

	// A file is converted to another format under the same name.
	if err := os.Remove(filepath.Join(e.music, "Loose", "song.mp3")); err != nil {
		t.Fatal(err)
	}
	e.write("Loose/song.flac", tagtest.Spec{Title: "Convert Me", Artists: []string{"Artist"}, Album: "Singles", Filler: 500})
	st = e.scan()
	if st.Added != 0 || st.Removed != 0 || st.Updated != 1 {
		t.Fatalf("after conversion %+v", st)
	}
	if got := e.trackByTitle("Convert Me"); got.ID != convert.ID || got.Format.Codec != "flac" {
		t.Fatalf("converted file: ID %s (was %s), codec %s", got.ID, convert.ID, got.Format.Codec)
	}

	// The playlist still holds both tracks, in order.
	got, err := e.lib.Playlist(ctx, pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(titles(got.Tracks), []string{"Album Song 2", "Convert Me"}) {
		t.Fatalf("playlist after renames: %q", titles(got.Tracks))
	}
}

func TestUnreadableThingsAreCountedAndSkipped(t *testing.T) {
	e := newEnv(t)
	e.album("Good/Album", "Good", "Album", 2)
	// Audio by name only: neither the tag reader nor the prober accepts it.
	e.put("Bad/garbage.mp3", []byte("this is not an mp3 file at all, just text"))
	e.prober.fail = map[string]error{"garbage.mp3": errors.New("no audio frames")}
	// Tagged, but the engine cannot play it: listed, marked unplayable.
	e.write("Odd/odd.ogg", tagtest.Spec{Title: "Odd One", Artists: []string{"Odd"}, Album: "Odd"})
	e.prober.fail["odd.ogg"] = errors.New("unsupported codec")

	st := e.scan()
	if st.Total != 4 || st.Done != 4 || st.Added != 3 || st.Errors != 1 {
		t.Fatalf("status %+v", st)
	}
	odd := e.trackByTitle("Odd One")
	if odd.Playable || odd.Format == nil || odd.Format.Codec != "vorbis" {
		t.Fatalf("unplayable track %+v (format %+v)", odd, odd.Format)
	}

	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		// A folder that cannot be listed keeps its tracks.
		locked := filepath.Join(e.music, "Good", "Album")
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		st = e.scan()
		if st.Removed != 0 || st.Errors < 2 {
			t.Fatalf("with locked folder %+v", st)
		}
		if n := len(e.tracks(core.ListQuery{})); n != 3 {
			t.Fatalf("%d tracks left after a folder became unreadable", n)
		}
		_ = os.Chmod(locked, 0o755)
	}

	// The library folder itself goes away (a drive that is not plugged in):
	// nothing is removed, and the folder is reported as missing.
	away := e.music + " (away)"
	if err := os.Rename(e.music, away); err != nil {
		t.Fatal(err)
	}
	st = e.scan()
	if st.Removed != 0 || st.Errors == 0 {
		t.Fatalf("with missing library folder %+v", st)
	}
	folders, _ := e.lib.Folders(context.Background())
	if len(folders) != 1 || !folders[0].Missing || folders[0].TrackCount != 3 {
		t.Fatalf("folders %+v", folders)
	}
	// Same when only an empty mount point is left.
	if err := os.Mkdir(e.music, 0o755); err != nil {
		t.Fatal(err)
	}
	if st = e.scan(); st.Removed != 0 {
		t.Fatalf("with empty library folder %+v", st)
	}
	// And when it comes back everything is as before, nothing reread.
	if err := os.Remove(e.music); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(away, e.music); err != nil {
		t.Fatal(err)
	}
	probes := e.prober.calls.Load()
	st = e.scan()
	if st.Removed != 0 || st.Added != 0 || st.Updated != 0 || e.prober.calls.Load() != probes+1 {
		// +1: the garbage file is tried again on every scan.
		t.Fatalf("after the folder came back %+v (%d probes)", st, e.prober.calls.Load()-probes)
	}
	if folders, _ := e.lib.Folders(context.Background()); folders[0].Missing {
		t.Fatal("folder still reported missing")
	}
}

func TestSymlinksAreFollowedWithoutLoops(t *testing.T) {
	e := newEnv(t)
	outside := filepath.Join(filepath.Dir(e.music), "Elsewhere")
	e.put(filepath.Join(outside, "Linked", "01.flac"), tagtest.FLAC(tagtest.Spec{Title: "Linked Song", Artists: []string{"L"}, Album: "Linked"}))
	e.album("Real/Album", "Real", "Album", 1)
	if err := os.Symlink(outside, filepath.Join(e.music, "link")); err != nil {
		t.Skipf("symbolic links are not available here: %v", err)
	}
	// A loop: a link back to the library folder, and one to a parent.
	_ = os.Symlink(e.music, filepath.Join(e.music, "Real", "loop"))
	_ = os.Symlink(filepath.Join(e.music, "Real"), filepath.Join(e.music, "Real", "Album", "up"))
	// A second way to the same folder must not index its files twice.
	_ = os.Symlink(outside, filepath.Join(e.music, "zz-again"))
	_ = os.Symlink(filepath.Join(e.music, "nowhere"), filepath.Join(e.music, "dangling"))

	st := e.scan()
	if st.Total != 2 || st.Added != 2 || st.Errors != 0 {
		t.Fatalf("status %+v", st)
	}
	if got := titles(e.tracks(core.ListQuery{})); !reflect.DeepEqual(got, []string{"Album Song 1", "Linked Song"}) {
		t.Fatalf("tracks %q", got)
	}
	if st = e.scan(); st.Added != 0 || st.Removed != 0 || st.Updated != 0 {
		t.Fatalf("rescan %+v", st)
	}
}

func TestScanCanBeCancelled(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 40; i++ {
		e.write(fmt.Sprintf("A/Album/%02d.flac", i), tagtest.Spec{Title: fmt.Sprintf("Song %02d", i), Artists: []string{"A"}, Album: "Album", Track: i + 1})
	}
	// The prober blocks, so the scan is certainly in the middle of reading
	// files when it is cancelled.
	gate := make(chan struct{})
	e.prober.gate = gate
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := e.lib.Scan(ctx)
		done <- err
	}()
	for e.prober.calls.Load() == 0 {
		runtime.Gosched()
	}
	cancel()
	close(gate)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled scan returned %v", err)
	}
	if st := e.lib.ScanStatus(); st.Running {
		t.Fatalf("status still running: %+v", st)
	}
	// The next scan finishes the job.
	e.prober.gate = nil
	st := e.scan()
	if st.Total != 40 || len(e.tracks(core.ListQuery{})) != 40 {
		t.Fatalf("after resuming: %+v, %d tracks", st, len(e.tracks(core.ListQuery{})))
	}
}

func TestScanStatusIsRateLimited(t *testing.T) {
	// A fake clock that advances one millisecond per reading: the scan of
	// 300 files then "takes" a fraction of a second, and the number of
	// progress events must stay under ten per second of that time.
	var clock atomic.Int64
	var events []core.ScanStatus
	var mu sync.Mutex
	e := newEnv(t, func(o *Options) {
		o.OnScan = func(s core.ScanStatus) {
			mu.Lock()
			events = append(events, s)
			mu.Unlock()
		}
	})
	start := time.Unix(1_800_000_000, 0)
	e.lib.now = func() time.Time { return start.Add(time.Duration(clock.Add(1)) * time.Millisecond) }
	for i := 0; i < 300; i++ {
		e.write(fmt.Sprintf("A/Album %d/%03d.flac", i/10, i), tagtest.Spec{Title: fmt.Sprintf("Song %03d", i), Artists: []string{"A"}, Album: fmt.Sprintf("Album %d", i/10), Track: i%10 + 1})
	}
	mu.Lock()
	events = nil
	mu.Unlock()
	first := clock.Load()
	st := e.scan()
	elapsed := time.Duration(clock.Load()-first) * time.Millisecond

	mu.Lock()
	defer mu.Unlock()
	if len(events) < 3 {
		t.Fatalf("only %d progress events", len(events))
	}
	// One at the start and one at the end are always sent.
	if limit := int(elapsed/scanEmitInterval) + 2; len(events) > limit {
		t.Fatalf("%d events in %v, limit %d", len(events), elapsed, limit)
	}
	if !events[0].Running || events[len(events)-1].Running || events[len(events)-1] != st {
		t.Fatalf("first %+v, last %+v, returned %+v", events[0], events[len(events)-1], st)
	}
	for i := 1; i < len(events); i++ {
		if events[i].Done < events[i-1].Done || events[i].Total < events[i-1].Total {
			t.Fatalf("progress went backwards: %+v then %+v", events[i-1], events[i])
		}
	}
	if st.Added != 300 || st.Done != 300 || st.Total != 300 {
		t.Fatalf("status %+v", st)
	}
}
