package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/azvyae/swara/internal/core"
)

func sortStrings(s []string) { sort.Strings(s) }

func removeFile(e *env, rel string) error {
	return os.Remove(filepath.Join(e.music, filepath.FromSlash(rel)))
}

func TestPlaylists(t *testing.T) {
	e := smallLibrary(t)
	ctx := context.Background()
	all := e.tracks(core.ListQuery{Sort: "album"})
	id := func(i int) string { return all[i].ID }

	if _, err := e.lib.CreatePlaylist(ctx, "   "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}
	pl, err := e.lib.CreatePlaylist(ctx, "  Morning  ")
	if err != nil {
		t.Fatal(err)
	}
	if pl.Name != "Morning" || !pl.Editable || pl.Source != core.SourceLocal || pl.TrackCount != 0 {
		t.Fatalf("new playlist %+v", pl)
	}
	other, _ := e.lib.CreatePlaylist(ctx, "an Evening")
	third, _ := e.lib.CreatePlaylist(ctx, "The Afternoon")

	list, _ := e.lib.Playlists(ctx)
	var names []string
	for _, p := range list {
		names = append(names, p.Name)
	}
	if !reflect.DeepEqual(names, []string{"The Afternoon", "an Evening", "Morning"}) {
		t.Fatalf("playlists %q", names)
	}

	order := func() []string {
		p, err := e.lib.Playlist(ctx, pl.ID)
		if err != nil {
			t.Fatal(err)
		}
		if p.TrackCount != len(p.Tracks) {
			t.Fatalf("TrackCount %d, %d tracks", p.TrackCount, len(p.Tracks))
		}
		return titles(p.Tracks)
	}
	check := func(step string, want ...string) {
		t.Helper()
		if got := order(); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s:\n got %q\nwant %q", step, got, want)
		}
	}

	// Add keeps the order given, appends, and allows a track twice.
	if err := e.lib.AddToPlaylist(ctx, pl.ID, []string{id(2), id(0), id(5)}); err != nil {
		t.Fatal(err)
	}
	if err := e.lib.AddToPlaylist(ctx, pl.ID, []string{id(0), id(6)}); err != nil {
		t.Fatal(err)
	}
	check("add", "Blue Song 3", "Blue Song 1", "Red Song 1", "Blue Song 1", "Red Song 2")

	// Nothing is added when one ID is wrong.
	if err := e.lib.AddToPlaylist(ctx, pl.ID, []string{id(1), "local:track:99999"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("add with unknown track: %v", err)
	}
	if err := e.lib.AddToPlaylist(ctx, pl.ID, []string{"spotify:track:abc"}); !errors.Is(err, ErrBadID) {
		t.Fatalf("add with a Spotify track: %v", err)
	}
	check("failed add", "Blue Song 3", "Blue Song 1", "Red Song 1", "Blue Song 1", "Red Song 2")

	// Move: forwards, backwards, to the ends.
	move := func(from, to int) {
		t.Helper()
		if err := e.lib.MovePlaylistTrack(ctx, pl.ID, from, to); err != nil {
			t.Fatal(err)
		}
	}
	move(0, 2)
	check("move 0 to 2", "Blue Song 1", "Red Song 1", "Blue Song 3", "Blue Song 1", "Red Song 2")
	move(4, 0)
	check("move 4 to 0", "Red Song 2", "Blue Song 1", "Red Song 1", "Blue Song 3", "Blue Song 1")
	move(1, 4)
	check("move 1 to 4", "Red Song 2", "Red Song 1", "Blue Song 3", "Blue Song 1", "Blue Song 1")
	move(3, 3)
	check("move 3 to 3", "Red Song 2", "Red Song 1", "Blue Song 3", "Blue Song 1", "Blue Song 1")
	for _, bad := range [][2]int{{-1, 0}, {0, 5}, {5, 0}} {
		if err := e.lib.MovePlaylistTrack(ctx, pl.ID, bad[0], bad[1]); !errors.Is(err, ErrInvalid) {
			t.Fatalf("move %v: %v", bad, err)
		}
	}

	// Remove by positions: all positions refer to the list before the call.
	if err := e.lib.RemoveFromPlaylist(ctx, pl.ID, []int{4, 0, 0}); err != nil {
		t.Fatal(err)
	}
	check("remove 4 and 0", "Red Song 1", "Blue Song 3", "Blue Song 1")
	if err := e.lib.RemoveFromPlaylist(ctx, pl.ID, []int{3}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("remove out of range: %v", err)
	}
	check("failed remove", "Red Song 1", "Blue Song 3", "Blue Song 1")

	// Totals and cover.
	p, _ := e.lib.Playlist(ctx, pl.ID)
	if p.DurationMs != 600_000 || p.ArtworkURL != p.Tracks[0].ArtworkURL || p.ArtworkURL == "" {
		t.Fatalf("playlist totals %+v", p)
	}

	// A track that leaves the library leaves the playlist; the order of the
	// rest stays, and positions work on the list as it now is.
	if err := removeFile(e, "Alpha/Blue/03.flac"); err != nil {
		t.Fatal(err)
	}
	e.scan()
	check("after the file was deleted", "Red Song 1", "Blue Song 1")
	move(1, 0)
	check("move after a gap", "Blue Song 1", "Red Song 1")
	if err := e.lib.RemoveFromPlaylist(ctx, pl.ID, []int{1}); err != nil {
		t.Fatal(err)
	}
	check("remove after a gap", "Blue Song 1")

	// Rename and delete.
	if err := e.lib.RenamePlaylist(ctx, pl.ID, "Night"); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.lib.Playlist(ctx, pl.ID); p.Name != "Night" {
		t.Fatalf("renamed to %q", p.Name)
	}
	if err := e.lib.RenamePlaylist(ctx, pl.ID, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rename to nothing: %v", err)
	}
	if err := e.lib.DeletePlaylist(ctx, pl.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.lib.Playlist(ctx, pl.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted playlist: %v", err)
	}
	for _, err := range []error{
		e.lib.DeletePlaylist(ctx, pl.ID),
		e.lib.RenamePlaylist(ctx, pl.ID, "x"),
		e.lib.AddToPlaylist(ctx, pl.ID, []string{id(0)}),
		e.lib.RemoveFromPlaylist(ctx, pl.ID, []int{0}),
		e.lib.MovePlaylistTrack(ctx, pl.ID, 0, 0),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("operation on a deleted playlist: %v", err)
		}
	}
	// The other playlists and the tracks are untouched, and IDs are not reused.
	list, _ = e.lib.Playlists(ctx)
	if len(list) != 2 || list[0].ID != third.ID || list[1].ID != other.ID {
		t.Fatalf("remaining playlists %+v", list)
	}
	again, _ := e.lib.CreatePlaylist(ctx, "Morning")
	if again.ID == pl.ID {
		t.Fatal("a deleted playlist's ID was reused")
	}
	if n := len(e.tracks(core.ListQuery{})); n != 6 {
		t.Fatalf("%d tracks after playlist operations", n)
	}
}
