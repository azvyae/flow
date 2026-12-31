package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/library"
)

func openAdapterLibrary(t *testing.T, watch bool) *library.Library {
	t.Helper()
	dir := t.TempDir()
	lib, err := library.Open(t.Context(), library.Options{
		DataDir:       filepath.Join(dir, "index"),
		CacheDir:      filepath.Join(dir, "cache"),
		Watch:         watch,
		WatchDebounce: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lib.Close(); err != nil {
			t.Error(err)
		}
	})
	return lib
}

func TestLibraryServiceFolderPicker(t *testing.T) {
	lib := openAdapterLibrary(t, false)
	pickErr := errors.New("dialog failed")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "cancelled"},
		{name: "failed", err: pickErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewLibraryService(t.Context(), lib, func() (string, error) { return "", tc.err }, nil)
			if folder, err := s.AddFolder(); folder != (core.Folder{}) || !errors.Is(err, tc.err) {
				t.Fatalf("folder = %+v, error = %v", folder, err)
			}
			if folders, err := s.Folders(); err != nil || len(folders) != 0 {
				t.Fatalf("folders = %+v, error = %v", folders, err)
			}
		})
	}
}

func TestLibraryServiceScanAndWatcherEvents(t *testing.T) {
	dir := t.TempDir()
	lib := openAdapterLibrary(t, true)
	if !lib.WatchState().Active {
		t.Fatal("folder watcher could not start")
	}

	fixture, err := os.ReadFile("../audio/testdata/a_44_16_2.flac")
	if err != nil {
		t.Fatal(err)
	}
	writeTrack := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), fixture, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeTrack("first.flac")

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	scans := make(chan core.ScanStatus, 32)
	changes := make(chan core.LibraryStats, 32)
	s := NewLibraryService(ctx, lib, func() (string, error) { return dir, nil }, func(name string, payload any) {
		switch name {
		case core.EventLibraryScan:
			scans <- payload.(core.ScanStatus)
		case core.EventLibraryChange:
			changes <- payload.(core.LibraryStats)
		}
	})
	if folder, err := s.AddFolder(); err != nil || folder.Path != dir {
		t.Fatalf("added folder = %+v, error = %v", folder, err)
	}
waitForScan:
	for {
		select {
		case status := <-scans:
			if !status.Running && status.Added == 1 {
				break waitForScan
			}
		case <-ctx.Done():
			t.Fatal("did not receive completed scan for added folder")
		}
	}
	writeTrack("second.flac")
	for {
		select {
		case stats := <-changes:
			if stats.Tracks == 2 {
				return
			}
		case <-ctx.Done():
			t.Fatal("did not receive library totals after a filesystem change")
		}
	}
}

func TestLibraryServicePlaylistChanges(t *testing.T) {
	lib := openAdapterLibrary(t, false)
	var changes []core.LibraryStats
	s := NewLibraryService(t.Context(), lib, nil, func(name string, payload any) {
		if name == core.EventLibraryChange {
			changes = append(changes, payload.(core.LibraryStats))
		}
	})
	playlist, err := s.CreatePlaylist("My picks")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RenamePlaylist(playlist.ID, "Favourites"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Playlist(playlist.ID); err != nil || got.Name != "Favourites" {
		t.Fatalf("renamed playlist = %+v, error = %v", got, err)
	}
	if err := s.DeletePlaylist(playlist.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RenamePlaylist(playlist.ID, "Gone"); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("renaming deleted playlist returned %v", err)
	}
	if len(changes) != 3 {
		t.Fatalf("library change events = %v, want one per successful edit", changes)
	}
	for _, stats := range changes {
		if stats != (core.LibraryStats{}) {
			t.Fatalf("unexpected library totals: %+v", stats)
		}
	}
}
