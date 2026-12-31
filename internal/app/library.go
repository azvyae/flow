package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/library"
)

// LibraryService exposes the local index and its scan events to the interface.
type LibraryService struct {
	ctx  context.Context
	lib  *library.Library
	pick func() (string, error)
	emit func(string, any)

	foldersMu sync.Mutex
}

// NewLibraryService forwards index events, including scans from the watcher
// when the caller opens lib with library.Options.Watch enabled.
func NewLibraryService(ctx context.Context, lib *library.Library, pick func() (string, error), emit func(string, any)) *LibraryService {
	s := &LibraryService{ctx: ctx, lib: lib, pick: pick, emit: emit}
	if emit != nil {
		lib.SetListeners(func(status core.ScanStatus) {
			s.publish(core.EventLibraryScan, status)
		}, func(stats core.LibraryStats) {
			s.publish(core.EventLibraryChange, stats)
		})
	}
	return s
}

func (s *LibraryService) publish(name string, payload any) {
	if s.emit != nil && s.ctx.Err() == nil {
		s.emit(name, payload)
	}
}

// Folders lists the configured library roots.
func (s *LibraryService) Folders() ([]core.Folder, error) {
	return s.lib.Folders(s.ctx)
}

// AddFolder opens the folder picker and starts indexing the chosen folder.
// An empty folder path reports cancellation to the frontend.
func (s *LibraryService) AddFolder() (core.Folder, error) {
	if s.pick == nil {
		return core.Folder{}, errors.New("library: folder picker is unavailable")
	}
	path, err := s.pick()
	if err != nil {
		return core.Folder{}, fmt.Errorf("library: choose folder: %w", err)
	}
	if path == "" {
		return core.Folder{}, nil
	}

	s.foldersMu.Lock()
	defer s.foldersMu.Unlock()
	return s.lib.AddFolder(s.ctx, path)
}

// RemoveFolder drops the folder and its tracks from the index.
func (s *LibraryService) RemoveFolder(path string) error {
	s.foldersMu.Lock()
	defer s.foldersMu.Unlock()
	return s.lib.RemoveFolder(s.ctx, path)
}

// Rescan schedules an incremental scan.
func (s *LibraryService) Rescan() {
	s.lib.Rescan()
}

// ScanStatus returns the latest scan progress.
func (s *LibraryService) ScanStatus() core.ScanStatus {
	return s.lib.ScanStatus()
}

// Stats returns the local library totals.
func (s *LibraryService) Stats() (core.LibraryStats, error) {
	return s.lib.Stats(s.ctx)
}

// Albums lists a page of local albums.
func (s *LibraryService) Albums(query core.ListQuery) (core.AlbumPage, error) {
	return s.lib.Albums(s.ctx, query)
}

// Album returns a local album and its tracks.
func (s *LibraryService) Album(id string) (core.Album, error) {
	return s.lib.Album(s.ctx, id)
}

// Artists lists a page of local artists.
func (s *LibraryService) Artists(query core.ListQuery) (core.ArtistPage, error) {
	return s.lib.Artists(s.ctx, query)
}

// Artist returns a local artist and their albums.
func (s *LibraryService) Artist(id string) (core.Artist, error) {
	return s.lib.Artist(s.ctx, id)
}

// Tracks lists a page of local tracks.
func (s *LibraryService) Tracks(query core.ListQuery) (core.TrackPage, error) {
	return s.lib.Tracks(s.ctx, query)
}

// RecentlyAdded lists the most recently added local albums.
func (s *LibraryService) RecentlyAdded(limit int) ([]core.Album, error) {
	return s.lib.RecentlyAdded(s.ctx, limit)
}

// Search finds matches in the local index.
func (s *LibraryService) Search(query string, limit int) (core.SearchResults, error) {
	return s.lib.Search(s.ctx, query, limit)
}

// Playlists lists local playlists.
func (s *LibraryService) Playlists() ([]core.Playlist, error) {
	return s.lib.Playlists(s.ctx)
}

// Playlist returns a local playlist and its tracks in playlist order.
func (s *LibraryService) Playlist(id string) (core.Playlist, error) {
	return s.lib.Playlist(s.ctx, id)
}

// CreatePlaylist creates an empty local playlist.
func (s *LibraryService) CreatePlaylist(name string) (core.Playlist, error) {
	playlist, err := s.lib.CreatePlaylist(s.ctx, name)
	return playlist, s.playlistChanged(err)
}

// RenamePlaylist changes a local playlist's name.
func (s *LibraryService) RenamePlaylist(id, name string) error {
	return s.playlistChanged(s.lib.RenamePlaylist(s.ctx, id, name))
}

// DeletePlaylist deletes a local playlist.
func (s *LibraryService) DeletePlaylist(id string) error {
	return s.playlistChanged(s.lib.DeletePlaylist(s.ctx, id))
}

// AddToPlaylist appends local tracks to a playlist.
func (s *LibraryService) AddToPlaylist(id string, trackIDs []string) error {
	return s.playlistChanged(s.lib.AddToPlaylist(s.ctx, id, trackIDs))
}

// RemoveFromPlaylist removes tracks at the given playlist positions.
func (s *LibraryService) RemoveFromPlaylist(id string, positions []int) error {
	return s.playlistChanged(s.lib.RemoveFromPlaylist(s.ctx, id, positions))
}

// MovePlaylistTrack moves a track between positions in a local playlist.
func (s *LibraryService) MovePlaylistTrack(id string, from, to int) error {
	return s.playlistChanged(s.lib.MovePlaylistTrack(s.ctx, id, from, to))
}

func (s *LibraryService) playlistChanged(err error) error {
	if err != nil || s.emit == nil || s.ctx.Err() != nil {
		return err
	}
	// Playlist edits leave the totals intact but invalidate the UI's library data.
	stats, err := s.Stats()
	if err != nil {
		// The edit committed. Returning this error could cause it to be repeated.
		if s.ctx.Err() == nil {
			slog.Warn("read library totals after playlist edit", "error", err)
		}
		return nil
	}
	s.publish(core.EventLibraryChange, stats)
	return nil
}
