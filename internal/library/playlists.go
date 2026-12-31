package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/azvyae/swara/internal/core"
)

// ErrInvalid is returned for arguments that cannot be used: an empty
// playlist name, a position outside the playlist.
var ErrInvalid = errors.New("library: invalid argument")

const maxPlaylistName = 200

const playlistColumns = `p.id, p.name,
	(SELECT COUNT(*) FROM playlist_tracks pt WHERE pt.playlist_id = p.id),
	(SELECT COALESCE(SUM(t.duration_ms), 0) FROM playlist_tracks pt JOIN tracks t ON t.id = pt.track_id WHERE pt.playlist_id = p.id),
	COALESCE((SELECT t.artwork_key FROM playlist_tracks pt JOIN tracks t ON t.id = pt.track_id
		WHERE pt.playlist_id = p.id AND t.artwork_key != '' ORDER BY pt.position LIMIT 1), '')`

func scanPlaylist(rows *sql.Rows) (core.Playlist, error) {
	var (
		p   core.Playlist
		id  int64
		art string
	)
	if err := rows.Scan(&id, &p.Name, &p.TrackCount, &p.DurationMs, &art); err != nil {
		return p, fmt.Errorf("library: read playlist: %w", err)
	}
	p.ID = playlistID(id)
	p.Source = core.SourceLocal
	p.ArtworkURL = artURL(art)
	p.Editable = true
	p.Tracks = []core.Track{}
	return p, nil
}

func (l *Library) playlists(ctx context.Context, query string, args ...any) ([]core.Playlist, error) {
	rows, err := l.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.Playlist{}
	for rows.Next() {
		p, err := scanPlaylist(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: read playlists: %w", err)
	}
	return out, nil
}

// Playlists lists the local playlists by name, without their tracks.
func (l *Library) Playlists(ctx context.Context) ([]core.Playlist, error) {
	return l.playlists(ctx, `SELECT `+playlistColumns+` FROM playlists p ORDER BY p.sort_key, p.id`)
}

// Playlist returns one playlist with its tracks in playlist order. A track
// can be in a playlist more than once.
func (l *Library) Playlist(ctx context.Context, id string) (core.Playlist, error) {
	n, err := parseID(playlistPrefix, id)
	if err != nil {
		return core.Playlist{}, err
	}
	items, err := l.playlists(ctx, `SELECT `+playlistColumns+` FROM playlists p WHERE p.id = ?`, n)
	if err != nil {
		return core.Playlist{}, err
	}
	if len(items) == 0 {
		return core.Playlist{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	p := items[0]
	if p.Tracks, err = l.playlistTracks(ctx, n); err != nil {
		return core.Playlist{}, err
	}
	return p, nil
}

func (l *Library) playlistTracks(ctx context.Context, playlist int64) ([]core.Track, error) {
	return l.tracks(ctx, `SELECT `+trackColumns+` FROM playlist_tracks pt JOIN tracks t ON t.id = pt.track_id
		JOIN albums a ON a.id = t.album_id WHERE pt.playlist_id = ? ORDER BY pt.position`, playlist)
}

func playlistName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: the playlist name is empty", ErrInvalid)
	}
	if utf8.RuneCountInString(name) > maxPlaylistName {
		return "", fmt.Errorf("%w: the playlist name is longer than %d characters", ErrInvalid, maxPlaylistName)
	}
	return name, nil
}

// CreatePlaylist creates an empty playlist. Names need not be unique.
func (l *Library) CreatePlaylist(ctx context.Context, name string) (core.Playlist, error) {
	name, err := playlistName(name)
	if err != nil {
		return core.Playlist{}, err
	}
	var id int64
	now := l.now().UnixMilli()
	err = l.write(ctx, func(w *wtx) error {
		res, err := w.exec(`INSERT INTO playlists (name, sort_key, created_at, updated_at) VALUES (?, ?, ?, ?)`, name, sortKey(name), now, now)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return core.Playlist{}, err
	}
	return core.Playlist{ID: playlistID(id), Source: core.SourceLocal, Name: name, Editable: true, Tracks: []core.Track{}}, nil
}

// RenamePlaylist gives a playlist a new name.
func (l *Library) RenamePlaylist(ctx context.Context, id, name string) error {
	n, err := parseID(playlistPrefix, id)
	if err != nil {
		return err
	}
	if name, err = playlistName(name); err != nil {
		return err
	}
	return l.write(ctx, func(w *wtx) error {
		res, err := w.exec(`UPDATE playlists SET name = ?, sort_key = ?, updated_at = ? WHERE id = ?`, name, sortKey(name), l.now().UnixMilli(), n)
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return nil
	})
}

// DeletePlaylist deletes a playlist. The tracks stay in the library.
func (l *Library) DeletePlaylist(ctx context.Context, id string) error {
	n, err := parseID(playlistPrefix, id)
	if err != nil {
		return err
	}
	return l.write(ctx, func(w *wtx) error {
		res, err := w.exec(`DELETE FROM playlists WHERE id = ?`, n)
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return nil
	})
}

// AddToPlaylist appends tracks to a playlist, in the order given. Adding a
// track that is already there adds it again. Nothing is added when one of
// the IDs names no track.
func (l *Library) AddToPlaylist(ctx context.Context, id string, trackIDs []string) error {
	n, err := parseID(playlistPrefix, id)
	if err != nil {
		return err
	}
	tracks := make([]int64, len(trackIDs))
	for i, tid := range trackIDs {
		if tracks[i], err = parseID(trackPrefix, tid); err != nil {
			return err
		}
	}
	return l.write(ctx, func(w *wtx) error {
		if err := w.touchPlaylist(n, id); err != nil {
			return err
		}
		var next int
		if err := w.row(`SELECT COALESCE(MAX(position), -1) + 1 FROM playlist_tracks WHERE playlist_id = ?`, []any{n}, &next); err != nil {
			return err
		}
		for i, t := range tracks {
			var exists int
			if err := w.row(`SELECT 1 FROM tracks WHERE id = ?`, []any{t}, &exists); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("%w: %s", ErrNotFound, trackIDs[i])
				}
				return err
			}
			if _, err := w.exec(`INSERT INTO playlist_tracks (playlist_id, position, track_id) VALUES (?, ?, ?)`, n, next+i, t); err != nil {
				return err
			}
		}
		return nil
	})
}

// RemoveFromPlaylist removes the entries at the given positions (indexes
// into Playlist(id).Tracks, starting at 0). The positions all refer to the
// playlist as it is before the call, so several can be removed at once.
func (l *Library) RemoveFromPlaylist(ctx context.Context, id string, positions []int) error {
	n, err := parseID(playlistPrefix, id)
	if err != nil {
		return err
	}
	return l.write(ctx, func(w *wtx) error {
		entries, err := w.playlistEntries(n, id)
		if err != nil {
			return err
		}
		drop := make(map[int]struct{}, len(positions))
		for _, p := range positions {
			if p < 0 || p >= len(entries) {
				return fmt.Errorf("%w: position %d in a playlist of %d", ErrInvalid, p, len(entries))
			}
			drop[p] = struct{}{}
		}
		kept := entries[:0]
		for i, e := range entries {
			if _, gone := drop[i]; !gone {
				kept = append(kept, e)
			}
		}
		return w.setPlaylistEntries(n, kept)
	})
}

// MovePlaylistTrack moves the entry at position from so that it ends up at
// position to; the entries in between shift by one.
func (l *Library) MovePlaylistTrack(ctx context.Context, id string, from, to int) error {
	n, err := parseID(playlistPrefix, id)
	if err != nil {
		return err
	}
	return l.write(ctx, func(w *wtx) error {
		entries, err := w.playlistEntries(n, id)
		if err != nil {
			return err
		}
		if from < 0 || from >= len(entries) || to < 0 || to >= len(entries) {
			return fmt.Errorf("%w: move %d to %d in a playlist of %d", ErrInvalid, from, to, len(entries))
		}
		if from == to {
			return nil
		}
		moved := entries[from]
		copy(entries[from:], entries[from+1:])
		copy(entries[to+1:], entries[to:len(entries)-1])
		entries[to] = moved
		return w.setPlaylistEntries(n, entries)
	})
}

// touchPlaylist checks that the playlist exists and marks it as changed.
func (w *wtx) touchPlaylist(n int64, id string) error {
	res, err := w.exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, w.l.now().UnixMilli(), n)
	if err != nil {
		return err
	}
	if c, _ := res.RowsAffected(); c == 0 {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return nil
}

// playlistEntries returns the track of every entry, in order.
func (w *wtx) playlistEntries(n int64, id string) ([]int64, error) {
	if err := w.touchPlaylist(n, id); err != nil {
		return nil, err
	}
	rows, err := w.query(`SELECT track_id FROM playlist_tracks WHERE playlist_id = ? ORDER BY position`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var t int64
		if err := rows.Scan(&t); err != nil {
			return nil, fmt.Errorf("library: read playlist: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// setPlaylistEntries replaces the entries, numbering them from 0 without
// gaps (tracks removed from the library leave gaps behind).
func (w *wtx) setPlaylistEntries(n int64, tracks []int64) error {
	if _, err := w.exec(`DELETE FROM playlist_tracks WHERE playlist_id = ?`, n); err != nil {
		return err
	}
	for i, t := range tracks {
		if _, err := w.exec(`INSERT INTO playlist_tracks (playlist_id, position, track_id) VALUES (?, ?, ?)`, n, i, t); err != nil {
			return err
		}
	}
	return nil
}
