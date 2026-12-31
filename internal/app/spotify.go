package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/spotify"
)

// SpotifyService exposes Spotify settings, sign-in, and browsing to the interface.
type SpotifyService struct {
	ctx  context.Context
	s    *spotify.Service
	pick func() (string, error)
	open func(string) error
	save func(core.SpotifyConfig) error

	configMu sync.Mutex
}

// NewSpotifyService forwards status changes until ctx ends or s closes.
func NewSpotifyService(ctx context.Context, s *spotify.Service, pick func() (string, error), open func(string) error, save func(core.SpotifyConfig) error, emit func(string, any)) *SpotifyService {
	if emit != nil {
		changes, unsubscribe := s.StatusChanges()
		go func() {
			defer unsubscribe()
			for {
				select {
				case <-ctx.Done():
					return
				case status, ok := <-changes:
					if !ok || ctx.Err() != nil {
						return
					}
					emit(core.EventSpotifyStatus, status)
				}
			}
		}()
	}
	return &SpotifyService{ctx: ctx, s: s, pick: pick, open: open, save: save}
}

// Status returns the current Spotify sign-in and Soloist status.
func (s *SpotifyService) Status() core.SpotifyStatus {
	return s.s.Status()
}

// Configure saves the user's Spotify settings before applying them.
func (s *SpotifyService) Configure(cfg core.SpotifyConfig) (core.SpotifyStatus, error) {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return s.Status(), err
	}
	if s.save != nil {
		if err := s.save(cfg); err != nil {
			return s.Status(), fmt.Errorf("spotify: save configuration: %w", err)
		}
	}
	return s.s.Configure(s.ctx, cfg), nil
}

// PickSoloist opens the file picker for the user's Soloist. The archive as it
// was downloaded will do: it is unpacked into Flow's own folder.
func (s *SpotifyService) PickSoloist() (string, error) {
	if s.pick == nil {
		return "", errors.New("spotify: file picker is unavailable")
	}
	path, err := s.pick()
	if err != nil {
		return "", fmt.Errorf("spotify: choose Soloist: %w", err)
	}
	if path == "" || !isSoloistArchive(path) {
		return path, nil
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("spotify: unpack Soloist: %w", err)
	}
	found, err := installSoloist(path, filepath.Join(config, "flow", "soloist"))
	return found, plain(err)
}

// Login opens the system browser and waits for the Spotify sign-in to finish.
func (s *SpotifyService) Login() error {
	if s.open == nil {
		return errors.New("spotify: browser opener is unavailable")
	}
	return plain(s.s.Login(s.ctx, s.open))
}

// Logout disconnects the Spotify account and stops Soloist.
func (s *SpotifyService) Logout() error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	return plain(s.s.Logout(s.ctx))
}

// SetupSoloistAPIKey passes the user's API key to Soloist for setup.
func (s *SpotifyService) SetupSoloistAPIKey(key string) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	return plain(s.s.SetupSoloistAPIKey(s.ctx, key))
}

// RetrySoloist asks the Soloist supervisor to retry the configured binary.
func (s *SpotifyService) RetrySoloist() {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	s.s.RetrySoloist()
}

// Search finds matches on Spotify.
func (s *SpotifyService) Search(query string, limit int) (core.SearchResults, error) {
	v, err := s.s.API().Search(s.ctx, query, limit)
	return v, plain(err)
}

// SavedAlbums lists a page of the user's saved Spotify albums.
func (s *SpotifyService) SavedAlbums(offset, limit int) (core.AlbumPage, error) {
	v, err := s.s.API().SavedAlbums(s.ctx, offset, limit)
	return v, plain(err)
}

// SavedTracks lists a page of the user's liked Spotify tracks.
func (s *SpotifyService) SavedTracks(offset, limit int) (core.TrackPage, error) {
	v, err := s.s.API().SavedTracks(s.ctx, offset, limit)
	return v, plain(err)
}

// Playlists lists a page of the user's Spotify playlists.
func (s *SpotifyService) Playlists(offset, limit int) (core.PlaylistPage, error) {
	v, err := s.s.API().Playlists(s.ctx, offset, limit)
	return v, plain(err)
}

// Playlist returns a Spotify playlist with a page of its tracks.
func (s *SpotifyService) Playlist(id string, offset, limit int) (core.Playlist, error) {
	v, err := s.s.API().Playlist(s.ctx, id, offset, limit)
	return v, plain(err)
}

// Album returns a Spotify album and its tracks.
func (s *SpotifyService) Album(id string) (core.Album, error) {
	v, err := s.s.API().Album(s.ctx, id)
	return v, plain(err)
}

// Artist returns a Spotify artist and their albums.
func (s *SpotifyService) Artist(id string) (core.Artist, error) {
	v, err := s.s.API().Artist(s.ctx, id)
	return v, plain(err)
}
