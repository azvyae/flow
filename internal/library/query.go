package library

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/azvyae/swara/internal/core"
)

const (
	defaultLimit = 200
	maxLimit     = 1000
)

// page returns the effective limit and offset of a list query: no limit
// means 200, and no more than 1000 rows are returned at once.
func page(q core.ListQuery) (limit, offset int) {
	limit, offset = q.Limit, q.Offset
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

const trackColumns = `t.id, t.title, t.artists, t.album_id, a.title, a.artist_name, t.duration_ms,
	t.track_no, t.disc_no, t.year, t.genre, t.artwork_key, t.codec, t.lossless, t.sample_rate,
	t.bit_depth, t.channels, t.bitrate, t.playable, t.added_at`

const trackFrom = ` FROM tracks t JOIN albums a ON a.id = t.album_id `

func scanTrack(rows *sql.Rows) (core.Track, error) {
	var (
		t       core.Track
		id      int64
		album   int64
		artists string
		art     string
		f       core.AudioFormat
	)
	if err := rows.Scan(&id, &t.Title, &artists, &album, &t.Album.Title, &t.AlbumArtist, &t.DurationMs,
		&t.TrackNumber, &t.DiscNumber, &t.Year, &t.Genre, &art, &f.Codec, &f.Lossless, &f.SampleRate,
		&f.BitDepth, &f.Channels, &f.BitrateKbps, &t.Playable, &t.AddedAt); err != nil {
		return t, fmt.Errorf("library: read track: %w", err)
	}
	t.ID = trackID(id)
	t.Source = core.SourceLocal
	t.Artists = unpackRefs(artists)
	t.Album.ID = albumID(album)
	t.ArtworkURL = artURL(art)
	t.Format = &f
	return t, nil
}

func (l *Library) tracks(ctx context.Context, query string, args ...any) ([]core.Track, error) {
	rows, err := l.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.Track{}
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: read tracks: %w", err)
	}
	return out, nil
}

const albumColumns = `a.id, a.title, a.artists, a.year, a.track_count, a.duration_ms, a.artwork_key,
	a.codec, a.lossless, a.sample_rate, a.bit_depth, a.channels, a.bitrate, a.added_at`

func scanAlbum(rows *sql.Rows) (core.Album, error) {
	var (
		a       core.Album
		id      int64
		artists string
		art     string
		f       core.AudioFormat
	)
	if err := rows.Scan(&id, &a.Title, &artists, &a.Year, &a.TrackCount, &a.DurationMs, &art,
		&f.Codec, &f.Lossless, &f.SampleRate, &f.BitDepth, &f.Channels, &f.BitrateKbps, &a.AddedAt); err != nil {
		return a, fmt.Errorf("library: read album: %w", err)
	}
	a.ID = albumID(id)
	a.Source = core.SourceLocal
	a.Artists = unpackRefs(artists)
	a.ArtworkURL = artURL(art)
	a.Format = &f
	a.Tracks = []core.Track{}
	return a, nil
}

func (l *Library) albums(ctx context.Context, query string, args ...any) ([]core.Album, error) {
	rows, err := l.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.Album{}
	for rows.Next() {
		a, err := scanAlbum(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: read albums: %w", err)
	}
	return out, nil
}

const artistColumns = `ar.id, ar.name, ar.artwork_key, ar.album_count, ar.track_count`

func scanArtist(rows *sql.Rows) (core.Artist, error) {
	var (
		a   core.Artist
		id  int64
		art string
	)
	if err := rows.Scan(&id, &a.Name, &art, &a.AlbumCount, &a.TrackCount); err != nil {
		return a, fmt.Errorf("library: read artist: %w", err)
	}
	a.ID = artistID(id)
	a.Source = core.SourceLocal
	a.ArtworkURL = artURL(art)
	a.Albums = []core.Album{}
	return a, nil
}

func (l *Library) artists(ctx context.Context, query string, args ...any) ([]core.Artist, error) {
	rows, err := l.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.Artist{}
	for rows.Next() {
		a, err := scanArtist(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: read artists: %w", err)
	}
	return out, nil
}

// direction returns the SQL keyword for the first sort column.
func direction(desc bool) string {
	if desc {
		return " DESC"
	}
	return ""
}

// Order of the tracks of one album: by disc and track number, unnumbered
// tracks by title. A missing disc number counts as disc 1.
const albumTrackOrder = ` max(t.disc_no, 1), t.track_no, t.sort_title, t.id`

// Tracks lists tracks. Sort is one of title (default), artist, album, year,
// added, duration, format. Filter matches like Search: every word as a prefix in
// title, artist or album.
func (l *Library) Tracks(ctx context.Context, q core.ListQuery) (core.TrackPage, error) {
	limit, offset := page(q)
	out := core.TrackPage{Items: []core.Track{}, Offset: offset}
	var where []string
	var args []any
	if match := ftsQuery(searchTokens(q.Filter), ""); match != "" {
		where = append(where, `t.id IN (SELECT rowid FROM track_fts WHERE track_fts MATCH ?)`)
		args = append(args, match)
	} else if strings.TrimSpace(q.Filter) != "" {
		return out, nil // a filter without a single letter or digit matches nothing
	}
	if q.LosslessOnly {
		where = append(where, `t.lossless = 1`)
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	d := direction(q.Desc)
	var order string
	switch q.Sort {
	case "artist":
		order = `t.sort_artist` + d + `, t.sort_album, t.disc_no, t.track_no, t.id`
	case "album":
		order = `t.sort_album` + d + `, t.album_id, t.disc_no, t.track_no, t.id`
	case "year":
		order = `t.year` + d + `, t.sort_album, t.album_id, t.disc_no, t.track_no, t.id`
	case "added":
		order = `t.added_at` + d + `, t.id` + d
	case "duration":
		order = `t.duration_ms` + d + `, t.id`
	case "format": // from plain to best quality
		order = `t.lossless` + d + `, t.bit_depth` + d + `, t.sample_rate` + d + `, t.bitrate` + d + `, t.sort_title, t.id`
	default:
		order = `t.sort_title` + d + `, t.id`
	}
	if err := l.row(ctx, `SELECT COUNT(*) FROM tracks t`+cond, args, &out.Total); err != nil {
		return out, err
	}
	items, err := l.tracks(ctx, `SELECT `+trackColumns+trackFrom+cond+` ORDER BY `+order+` LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return out, err
	}
	out.Items = items
	return out, nil
}

// Albums lists albums. Sort is one of title (default), artist, year, added,
// duration. Filter matches album title and album artist. LosslessOnly keeps
// the albums whose best format is lossless.
func (l *Library) Albums(ctx context.Context, q core.ListQuery) (core.AlbumPage, error) {
	limit, offset := page(q)
	out := core.AlbumPage{Items: []core.Album{}, Offset: offset}
	where := []string{`a.track_count > 0`}
	var args []any
	if match := ftsQuery(searchTokens(q.Filter), ""); match != "" {
		where = append(where, `a.id IN (SELECT rowid FROM album_fts WHERE album_fts MATCH ?)`)
		args = append(args, match)
	} else if strings.TrimSpace(q.Filter) != "" {
		return out, nil
	}
	if q.LosslessOnly {
		where = append(where, `a.lossless = 1`)
	}
	cond := " WHERE " + strings.Join(where, " AND ")
	d := direction(q.Desc)
	var order string
	switch q.Sort {
	case "artist":
		order = `a.artist_sort` + d + `, a.year, a.sort_key, a.id`
	case "year":
		order = `a.year` + d + `, a.sort_key, a.id`
	case "added":
		order = `a.added_at` + d + `, a.id` + d
	case "duration":
		order = `a.duration_ms` + d + `, a.id`
	default:
		order = `a.sort_key` + d + `, a.id`
	}
	if err := l.row(ctx, `SELECT COUNT(*) FROM albums a`+cond, args, &out.Total); err != nil {
		return out, err
	}
	items, err := l.albums(ctx, `SELECT `+albumColumns+` FROM albums a`+cond+` ORDER BY `+order+` LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return out, err
	}
	out.Items = items
	return out, nil
}

// Artists lists artists, album artists and track artists alike, by name.
// Filter matches the name. LosslessOnly keeps artists with lossless music.
func (l *Library) Artists(ctx context.Context, q core.ListQuery) (core.ArtistPage, error) {
	limit, offset := page(q)
	out := core.ArtistPage{Items: []core.Artist{}, Offset: offset}
	where := []string{`(ar.track_count > 0 OR ar.album_count > 0)`}
	var args []any
	if match := ftsQuery(searchTokens(q.Filter), ""); match != "" {
		where = append(where, `ar.id IN (SELECT rowid FROM artist_fts WHERE artist_fts MATCH ?)`)
		args = append(args, match)
	} else if strings.TrimSpace(q.Filter) != "" {
		return out, nil
	}
	if q.LosslessOnly {
		where = append(where, `ar.lossless = 1`)
	}
	cond := " WHERE " + strings.Join(where, " AND ")
	if err := l.row(ctx, `SELECT COUNT(*) FROM artists ar`+cond, args, &out.Total); err != nil {
		return out, err
	}
	items, err := l.artists(ctx, `SELECT `+artistColumns+` FROM artists ar`+cond+
		` ORDER BY ar.sort_key`+direction(q.Desc)+`, ar.id LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return out, err
	}
	out.Items = items
	return out, nil
}

// Track returns one track.
func (l *Library) Track(ctx context.Context, id string) (core.Track, error) {
	n, err := parseID(trackPrefix, id)
	if err != nil {
		return core.Track{}, err
	}
	items, err := l.tracks(ctx, `SELECT `+trackColumns+trackFrom+` WHERE t.id = ?`, n)
	if err != nil {
		return core.Track{}, err
	}
	if len(items) == 0 {
		return core.Track{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return items[0], nil
}

// TracksByID returns the tracks with the given IDs, in that order. IDs that
// name nothing (any more) are left out.
func (l *Library) TracksByID(ctx context.Context, ids []string) ([]core.Track, error) {
	// One indexed join avoids preparing a query per queue item at launch.
	// json_each retains duplicate entries and avoids SQLite's parameter limit.
	numbers := make([]int64, len(ids))
	for i, id := range ids {
		n, err := parseID(trackPrefix, id)
		if err != nil {
			return nil, err
		}
		numbers[i] = n
	}
	return l.tracks(ctx, `SELECT `+trackColumns+`
 FROM json_each(?) AS requested
 JOIN tracks t ON t.id=requested.value
 JOIN albums a ON a.id=t.album_id
 ORDER BY requested.key`, jsonIDs(numbers))
}

// TrackPath returns the file of a track, for the player to open.
func (l *Library) TrackPath(ctx context.Context, id string) (string, error) {
	n, err := parseID(trackPrefix, id)
	if err != nil {
		return "", err
	}
	var path string
	if err := l.row(ctx, `SELECT path FROM tracks WHERE id = ?`, []any{n}, &path); err != nil {
		return "", fmt.Errorf("%w: %s", err, id)
	}
	return path, nil
}

// Album returns one album with its tracks in disc and track order.
func (l *Library) Album(ctx context.Context, id string) (core.Album, error) {
	n, err := parseID(albumPrefix, id)
	if err != nil {
		return core.Album{}, err
	}
	items, err := l.albums(ctx, `SELECT `+albumColumns+` FROM albums a WHERE a.id = ? AND a.track_count > 0`, n)
	if err != nil {
		return core.Album{}, err
	}
	if len(items) == 0 {
		return core.Album{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	a := items[0]
	if a.Tracks, err = l.albumTracks(ctx, n); err != nil {
		return core.Album{}, err
	}
	return a, nil
}

func (l *Library) albumTracks(ctx context.Context, album int64) ([]core.Track, error) {
	return l.tracks(ctx, `SELECT `+trackColumns+trackFrom+` WHERE t.album_id = ? ORDER BY`+albumTrackOrder, album)
}

// artistAlbumsQuery lists an artist's albums: first the albums they are the
// album artist of, newest first, then the albums of others they appear on.
const artistAlbumsQuery = `SELECT ` + albumColumns + ` FROM albums a
	JOIN (
		SELECT album_id, MIN(own) AS own FROM (
			SELECT album_id, 0 AS own FROM album_artists WHERE artist_id = ?1
			UNION ALL
			SELECT t.album_id, 1 AS own FROM track_artists ta JOIN tracks t ON t.id = ta.track_id WHERE ta.artist_id = ?1
		) GROUP BY album_id
	) m ON m.album_id = a.id
	WHERE a.track_count > 0
	ORDER BY m.own, a.year DESC, a.sort_key, a.id`

// Artist returns one artist with their albums: their own first (newest
// first), then albums by others that they appear on. An album is the
// artist's own when its Artists list names them.
func (l *Library) Artist(ctx context.Context, id string) (core.Artist, error) {
	n, err := parseID(artistPrefix, id)
	if err != nil {
		return core.Artist{}, err
	}
	items, err := l.artists(ctx, `SELECT `+artistColumns+` FROM artists ar WHERE ar.id = ?`, n)
	if err != nil {
		return core.Artist{}, err
	}
	if len(items) == 0 {
		return core.Artist{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	a := items[0]
	if a.Albums, err = l.albums(ctx, artistAlbumsQuery, n); err != nil {
		return core.Artist{}, err
	}
	return a, nil
}

// RecentlyAdded returns the albums that got tracks most recently. limit 0
// means 50; at most 1000 are returned.
func (l *Library) RecentlyAdded(ctx context.Context, limit int) ([]core.Album, error) {
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, maxLimit)
	return l.albums(ctx, `SELECT `+albumColumns+` FROM albums a WHERE a.track_count > 0
		ORDER BY a.added_at DESC, a.id DESC LIMIT ?`, limit)
}

// ContextTracks resolves a play context to its tracks in playing order:
// "local:album:<n>" (disc and track order), "local:artist:<n>" (their albums
// oldest first, then the tracks they have on other albums),
// "local:playlist:<n>" (playlist order) and "local:songs" (all tracks by
// title, the order of the Songs list).
func (l *Library) ContextTracks(ctx context.Context, contextID string) ([]core.Track, error) {
	switch {
	case contextID == SongsContext:
		return l.tracks(ctx, `SELECT `+trackColumns+trackFrom+` ORDER BY t.sort_title, t.id`)
	case strings.HasPrefix(contextID, albumPrefix):
		n, err := parseID(albumPrefix, contextID)
		if err != nil {
			return nil, err
		}
		items, err := l.albumTracks(ctx, n)
		if err == nil && len(items) == 0 {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, contextID)
		}
		return items, err
	case strings.HasPrefix(contextID, artistPrefix):
		n, err := parseID(artistPrefix, contextID)
		if err != nil {
			return nil, err
		}
		items, err := l.tracks(ctx, `SELECT `+trackColumns+trackFrom+`
			JOIN (
				SELECT track_id, MIN(own) AS own FROM (
					SELECT t2.id AS track_id, 0 AS own FROM album_artists aa JOIN tracks t2 ON t2.album_id = aa.album_id WHERE aa.artist_id = ?1
					UNION ALL
					SELECT track_id, 1 AS own FROM track_artists WHERE artist_id = ?1
				) GROUP BY track_id
			) m ON m.track_id = t.id
			ORDER BY m.own, a.year, a.sort_key, a.id,`+albumTrackOrder, n)
		if err == nil && len(items) == 0 {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, contextID)
		}
		return items, err
	case strings.HasPrefix(contextID, playlistPrefix):
		n, err := parseID(playlistPrefix, contextID)
		if err != nil {
			return nil, err
		}
		var exists int
		if err := l.row(ctx, `SELECT 1 FROM playlists WHERE id = ?`, []any{n}, &exists); err != nil {
			return nil, fmt.Errorf("%w: %s", err, contextID)
		}
		return l.playlistTracks(ctx, n)
	}
	return nil, fmt.Errorf("%w: %q is not a local context", ErrBadID, contextID)
}

// Stats returns the totals of the library.
func (l *Library) Stats(ctx context.Context) (core.LibraryStats, error) {
	if l.closed.Load() {
		return core.LibraryStats{}, ErrClosed
	}
	l.statsMu.Lock()
	gen := l.statsGen
	if l.stats != nil && l.statsFor == gen {
		s := *l.stats
		l.statsMu.Unlock()
		return s, nil
	}
	l.statsMu.Unlock()

	var s core.LibraryStats
	if err := l.row(ctx, `SELECT COUNT(*), COALESCE(SUM(duration_ms), 0), COALESCE(SUM(size), 0), COALESCE(SUM(lossless), 0) FROM tracks`,
		nil, &s.Tracks, &s.DurationMs, &s.SizeBytes, &s.LosslessTracks); err != nil {
		return s, err
	}
	if err := l.row(ctx, `SELECT COUNT(*) FROM albums WHERE track_count > 0`, nil, &s.Albums); err != nil {
		return s, err
	}
	if err := l.row(ctx, `SELECT COUNT(*) FROM artists WHERE track_count > 0 OR album_count > 0`, nil, &s.Artists); err != nil {
		return s, err
	}
	l.statsMu.Lock()
	l.stats, l.statsFor = &s, gen
	l.statsMu.Unlock()
	return s, nil
}
