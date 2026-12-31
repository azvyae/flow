package library

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/azvyae/swara/internal/core"
)

// scanned is one file, read and ready to be written to the index.
type scanned struct {
	existingID int64 // 0 = a file the index does not know yet
	folderID   int64
	path, dir  string
	size       int64
	mtimeNs    int64
	meta       trackMeta
	format     core.AudioFormat
	duration   time.Duration
	playable   bool
	artKey     string
	artSource  int
	addedAt    int64
}

const (
	artNone     = 0
	artEmbedded = 1
	artFolder   = 2
)

// changeSet collects what a run of writes touched, so that aggregates are
// refreshed once per batch instead of once per track. It also remembers the
// IDs it resolved; forget must be called when a transaction is rolled back,
// because rows it created are gone then.
type changeSet struct {
	albums    map[int64]struct{}
	artists   map[int64]struct{}
	newAlbums map[int64]string // albums created in this scan -> base key
	artistIDs map[string]int64 // folded name -> id
	albumIDs  map[string]int64 // album key -> id
}

func newChangeSet() *changeSet {
	return &changeSet{
		albums:    map[int64]struct{}{},
		artists:   map[int64]struct{}{},
		newAlbums: map[int64]string{},
		artistIDs: map[string]int64{},
		albumIDs:  map[string]int64{},
	}
}

func (c *changeSet) forget() {
	clear(c.artistIDs)
	clear(c.albumIDs)
	clear(c.newAlbums)
}

// artist returns the ID of the artist called name, creating the row when it
// is new. Names that fold to nothing give 0.
func (w *wtx) artist(name string, cs *changeSet) (int64, error) {
	name = strings.TrimSpace(name)
	key := fold(name)
	if key == "" {
		return 0, nil
	}
	if id, ok := cs.artistIDs[key]; ok {
		return id, nil
	}
	var id int64
	var current string
	err := w.row(`SELECT id, name FROM artists WHERE key = ?`, []any{key}, &id, &current)
	switch {
	case err == nil:
		// The first spelling met in a scan becomes the displayed one, so a
		// corrected tag shows up without the artist having to disappear first.
		if current != name {
			if _, err := w.exec(`UPDATE artists SET name = ?, sort_key = ? WHERE id = ?`, name, sortKey(name), id); err != nil {
				return 0, err
			}
			if err := w.ftsPut("artist_fts", id, indexText(name)); err != nil {
				return 0, err
			}
		}
	case errors.Is(err, sql.ErrNoRows):
		res, err := w.exec(`INSERT INTO artists (key, name, sort_key) VALUES (?, ?, ?)`, key, name, sortKey(name))
		if err != nil {
			return 0, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, err
		}
		if err := w.ftsPut("artist_fts", id, indexText(name)); err != nil {
			return 0, err
		}
	default:
		return 0, err
	}
	cs.artistIDs[key] = id
	return id, nil
}

// ftsPut replaces the search text of a row. The tables are contentless, so
// an update is a delete followed by an insert.
func (w *wtx) ftsPut(table string, id int64, cols ...string) error {
	if err := w.ftsDelete(table, id); err != nil {
		return err
	}
	var err error
	switch table {
	case "track_fts":
		_, err = w.exec(`INSERT INTO track_fts (rowid, title, artist, album) VALUES (?, ?, ?, ?)`, id, cols[0], cols[1], cols[2])
	case "album_fts":
		_, err = w.exec(`INSERT INTO album_fts (rowid, title, artist) VALUES (?, ?, ?)`, id, cols[0], cols[1])
	default:
		_, err = w.exec(`INSERT INTO artist_fts (rowid, name) VALUES (?, ?)`, id, cols[0])
	}
	return err
}

func (w *wtx) ftsDelete(table string, id int64) error {
	var err error
	switch table {
	case "track_fts":
		_, err = w.exec(`DELETE FROM track_fts WHERE rowid = ?`, id)
	case "album_fts":
		_, err = w.exec(`DELETE FROM album_fts WHERE rowid = ?`, id)
	default:
		_, err = w.exec(`DELETE FROM artist_fts WHERE rowid = ?`, id)
	}
	return err
}

// album returns the ID of the album the track belongs to, creating it when
// it is new (see albumKeys for the grouping rule).
func (w *wtx) album(m trackMeta, dir string, cs *changeSet) (int64, error) {
	key, base, mode := albumKeys(m, dir)
	if id, ok := cs.albumIDs[key]; ok {
		return id, nil
	}
	title := strings.TrimSpace(m.Album)
	var id int64
	var current string
	err := w.row(`SELECT id, title FROM albums WHERE key = ?`, []any{key}, &id, &current)
	switch {
	case err == nil:
		if current != title {
			if _, err := w.exec(`UPDATE albums SET title = ?, sort_key = ? WHERE id = ?`, title, sortKey(title), id); err != nil {
				return 0, err
			}
		}
	case errors.Is(err, sql.ErrNoRows):
		res, err := w.exec(`INSERT INTO albums (key, base_key, mode, title, sort_key) VALUES (?, ?, ?, ?, ?)`,
			key, base, mode, title, sortKey(title))
		if err != nil {
			return 0, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, err
		}
		// The album artists of a tagged album or a flagged compilation are
		// known now; those of a derived album come from refreshAlbum.
		names := m.AlbumArtists
		if mode == albumCompilation {
			names = []string{variousArtists}
		}
		if mode != albumDerived {
			pos := 0
			for _, name := range names {
				aid, err := w.artist(name, cs)
				if err != nil {
					return 0, err
				}
				if aid == 0 {
					continue
				}
				if _, err := w.exec(`INSERT OR IGNORE INTO album_artists (album_id, position, artist_id) VALUES (?, ?, ?)`, id, pos, aid); err != nil {
					return 0, err
				}
				pos++
			}
		}
		cs.newAlbums[id] = base
	default:
		return 0, err
	}
	cs.albumIDs[key] = id
	return id, nil
}

// putTrack inserts or updates one track and reports whether it was new.
func (w *wtx) putTrack(s *scanned, cs *changeSet) (added bool, err error) {
	m := s.meta
	var ids []int64
	var names []string
	for _, name := range m.Artists {
		id, err := w.artist(name, cs)
		if err != nil {
			return false, err
		}
		if id == 0 || containsID(ids, id) {
			continue
		}
		ids, names = append(ids, id), append(names, strings.TrimSpace(name))
	}
	albumID, err := w.album(m, s.dir, cs)
	if err != nil {
		return false, err
	}
	var primary int64
	if len(ids) > 0 {
		primary = ids[0]
	}
	display := strings.Join(names, ", ")
	f := s.format
	args := []any{
		s.folderID, s.path, s.dir, s.size, s.mtimeNs,
		m.Title, sortKey(m.Title), packRefs(ids, names), sortKey(display), primary,
		albumID, sortKey(m.Album), m.Disc, m.Track, m.Year, m.Genre,
		s.duration.Milliseconds(), f.Codec, f.Lossless, f.SampleRate, f.BitDepth, f.Channels, f.BitrateKbps, formatRank(f),
		s.artKey, s.artSource, s.playable,
	}

	id := s.existingID
	if id != 0 {
		// Everything the old version of the track counted towards is stale.
		var oldAlbum int64
		if err := w.row(`SELECT album_id FROM tracks WHERE id = ?`, []any{id}, &oldAlbum); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return false, err
			}
			id = 0 // removed in the meantime: index it as a new file
		} else {
			cs.albums[oldAlbum] = struct{}{}
			if err := w.markTrackArtists(id, cs); err != nil {
				return false, err
			}
		}
	}
	if id != 0 {
		if _, err := w.exec(`UPDATE tracks SET
			folder_id = ?, path = ?, dir = ?, size = ?, mtime_ns = ?,
			title = ?, sort_title = ?, artists = ?, sort_artist = ?, primary_artist_id = ?,
			album_id = ?, sort_album = ?, disc_no = ?, track_no = ?, year = ?, genre = ?,
			duration_ms = ?, codec = ?, lossless = ?, sample_rate = ?, bit_depth = ?, channels = ?, bitrate = ?, fmt_rank = ?,
			artwork_key = ?, art_source = ?, playable = ?
			WHERE id = ?`, append(args, id)...); err != nil {
			return false, err
		}
		if _, err := w.exec(`DELETE FROM track_artists WHERE track_id = ?`, id); err != nil {
			return false, err
		}
	} else {
		res, err := w.exec(`INSERT INTO tracks (
			folder_id, path, dir, size, mtime_ns,
			title, sort_title, artists, sort_artist, primary_artist_id,
			album_id, sort_album, disc_no, track_no, year, genre,
			duration_ms, codec, lossless, sample_rate, bit_depth, channels, bitrate, fmt_rank,
			artwork_key, art_source, playable, added_at)
			VALUES (?,?,?,?,?, ?,?,?,?,?, ?,?,?,?,?,?, ?,?,?,?,?,?,?,?, ?,?,?,?)`, append(args, s.addedAt)...)
		if err != nil {
			return false, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return false, err
		}
		added = true
	}
	for pos, aid := range ids {
		if _, err := w.exec(`INSERT INTO track_artists (track_id, position, artist_id) VALUES (?, ?, ?)`, id, pos, aid); err != nil {
			return false, err
		}
		cs.artists[aid] = struct{}{}
	}
	// The artist column also holds the album artists, so that searching for
	// an album artist finds the tracks of the album.
	artistText := display
	for _, a := range m.AlbumArtists {
		if !strings.Contains(fold(artistText), fold(a)) {
			artistText += " " + a
		}
	}
	if err := w.ftsPut("track_fts", id, indexText(m.Title), indexText(artistText), indexText(m.Album)); err != nil {
		return false, err
	}
	cs.albums[albumID] = struct{}{}
	return added, nil
}

func containsID(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// markTrackArtists marks the artists of a track as needing fresh counts.
func (w *wtx) markTrackArtists(trackID int64, cs *changeSet) error {
	rows, err := w.query(`SELECT artist_id FROM track_artists WHERE track_id = ?`, trackID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		cs.artists[id] = struct{}{}
	}
	return rows.Err()
}

// deleteTrack removes a track, its search text and (through the foreign
// keys) its artist links and playlist entries.
func (w *wtx) deleteTrack(id int64, cs *changeSet) error {
	var albumID int64
	if err := w.row(`SELECT album_id FROM tracks WHERE id = ?`, []any{id}, &albumID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	cs.albums[albumID] = struct{}{}
	if err := w.markTrackArtists(id, cs); err != nil {
		return err
	}
	if err := w.ftsDelete("track_fts", id); err != nil {
		return err
	}
	_, err := w.exec(`DELETE FROM tracks WHERE id = ?`, id)
	return err
}

// refresh recomputes the aggregates of every album and artist in the change
// set and empties the set. It must run before the transaction commits, so
// that readers never see counts that disagree with the tracks.
func (w *wtx) refresh(cs *changeSet) error {
	for id := range cs.albums {
		if err := w.refreshAlbum(id, cs); err != nil {
			return err
		}
	}
	clear(cs.albums)
	for id := range cs.artists {
		if err := w.refreshArtist(id); err != nil {
			return err
		}
	}
	clear(cs.artists)
	return nil
}

// refreshAlbum recomputes what an album derives from its tracks: counts,
// year, artwork, best format and, for an album without tagged album artist,
// the artist. An album left without tracks keeps its row (with a count of
// zero, which hides it) until the scan ends: see adoptRenamedAlbums.
func (w *wtx) refreshAlbum(id int64, cs *changeSet) error {
	var mode, count int
	var title string
	var duration, year, added int64
	if err := w.row(`SELECT mode, title FROM albums WHERE id = ?`, []any{id}, &mode, &title); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if err := w.row(`SELECT COUNT(*), COALESCE(SUM(duration_ms), 0), COALESCE(MAX(year), 0), COALESCE(MAX(added_at), 0)
		FROM tracks WHERE album_id = ?`, []any{id}, &count, &duration, &year, &added); err != nil {
		return err
	}
	// Whoever is or was an album artist here gets new counts.
	if err := w.markAlbumArtists(id, cs); err != nil {
		return err
	}
	if count == 0 {
		if _, err := w.exec(`UPDATE albums SET track_count = 0, duration_ms = 0, artwork_key = '' WHERE id = ?`, id); err != nil {
			return err
		}
		return w.ftsDelete("album_fts", id)
	}

	if mode == albumDerived {
		// The artist most tracks share, when that is more than half of them;
		// otherwise the album is a compilation.
		var top int64
		var n int
		if err := w.row(`SELECT primary_artist_id, COUNT(*) AS n FROM tracks WHERE album_id = ?
			GROUP BY primary_artist_id ORDER BY n DESC, primary_artist_id LIMIT 1`, []any{id}, &top, &n); err != nil {
			return err
		}
		var want int64
		switch {
		case n*2 > count:
			want = top // 0 when most tracks name no artist: the album has none either
		default:
			var err error
			if want, err = w.artist(variousArtists, cs); err != nil {
				return err
			}
		}
		var have int64
		if err := w.row(`SELECT artist_id FROM album_artists WHERE album_id = ? AND position = 0`, []any{id}, &have); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if have != want {
			if _, err := w.exec(`DELETE FROM album_artists WHERE album_id = ?`, id); err != nil {
				return err
			}
			if want != 0 {
				if _, err := w.exec(`INSERT INTO album_artists (album_id, position, artist_id) VALUES (?, 0, ?)`, id, want); err != nil {
					return err
				}
				cs.artists[want] = struct{}{}
			}
		}
	}

	var ids []int64
	var names []string
	var artistSort string
	rows, err := w.query(`SELECT ar.id, ar.name, ar.sort_key FROM album_artists aa JOIN artists ar ON ar.id = aa.artist_id
		WHERE aa.album_id = ? ORDER BY aa.position`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var aid int64
		var name, sk string
		if err := rows.Scan(&aid, &name, &sk); err != nil {
			rows.Close()
			return err
		}
		if len(ids) == 0 {
			artistSort = sk
		}
		ids, names = append(ids, aid), append(names, name)
	}
	if err := rows.Close(); err != nil {
		return err
	}

	var art string
	if err := w.row(`SELECT artwork_key FROM tracks WHERE album_id = ? AND artwork_key != ''
		ORDER BY max(disc_no, 1), track_no, id LIMIT 1`, []any{id}, &art); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var f core.AudioFormat
	if err := w.row(`SELECT codec, lossless, sample_rate, bit_depth, channels, bitrate FROM tracks WHERE album_id = ?
		ORDER BY fmt_rank DESC, id LIMIT 1`, []any{id}, &f.Codec, &f.Lossless, &f.SampleRate, &f.BitDepth, &f.Channels, &f.BitrateKbps); err != nil {
		return err
	}
	artistName := strings.Join(names, ", ")
	if _, err := w.exec(`UPDATE albums SET artists = ?, artist_name = ?, artist_sort = ?, year = ?, track_count = ?,
		duration_ms = ?, artwork_key = ?, added_at = ?, codec = ?, lossless = ?, sample_rate = ?, bit_depth = ?, channels = ?, bitrate = ?
		WHERE id = ?`, packRefs(ids, names), artistName, artistSort, year, count, duration, art, added,
		f.Codec, f.Lossless, f.SampleRate, f.BitDepth, f.Channels, f.BitrateKbps, id); err != nil {
		return err
	}
	return w.ftsPut("album_fts", id, indexText(title), indexText(artistName))
}

func (w *wtx) markAlbumArtists(albumID int64, cs *changeSet) error {
	rows, err := w.query(`SELECT artist_id FROM album_artists WHERE album_id = ?`, albumID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		cs.artists[id] = struct{}{}
	}
	return rows.Err()
}

// refreshArtist recomputes an artist's counts: the tracks they perform on or
// are album artist of, the albums those tracks are on, whether any of it is
// lossless, and a picture (the cover of their newest album).
func (w *wtx) refreshArtist(id int64) error {
	_, err := w.exec(`UPDATE artists SET
		track_count = (SELECT COUNT(*) FROM (
			SELECT track_id FROM track_artists WHERE artist_id = ?1
			UNION
			SELECT t.id FROM album_artists aa JOIN tracks t ON t.album_id = aa.album_id WHERE aa.artist_id = ?1)),
		album_count = (SELECT COUNT(*) FROM (
			SELECT aa.album_id FROM album_artists aa JOIN albums al ON al.id = aa.album_id WHERE aa.artist_id = ?1 AND al.track_count > 0
			UNION
			SELECT t.album_id FROM track_artists ta JOIN tracks t ON t.id = ta.track_id WHERE ta.artist_id = ?1)),
		lossless = EXISTS (SELECT 1 FROM track_artists ta JOIN tracks t ON t.id = ta.track_id WHERE ta.artist_id = ?1 AND t.lossless = 1)
			OR EXISTS (SELECT 1 FROM album_artists aa JOIN albums al ON al.id = aa.album_id WHERE aa.artist_id = ?1 AND al.lossless = 1 AND al.track_count > 0),
		artwork_key = COALESCE(
			(SELECT al.artwork_key FROM album_artists aa JOIN albums al ON al.id = aa.album_id
				WHERE aa.artist_id = ?1 AND al.artwork_key != '' AND al.track_count > 0 ORDER BY al.year DESC, al.id DESC LIMIT 1),
			(SELECT t.artwork_key FROM track_artists ta JOIN tracks t ON t.id = ta.track_id
				WHERE ta.artist_id = ?1 AND t.artwork_key != '' ORDER BY t.id DESC LIMIT 1),
			'')
		WHERE id = ?1`, id)
	return err
}

// adoptRenamedAlbums keeps album IDs stable when an album folder is renamed
// or moved. The folder is part of the album key, so the scan first sees a new
// album next to the old one that has just lost all its tracks. When an album
// created in this scan matches an emptied one in artist and title, the old
// row takes over the tracks and the new row is dropped.
func (w *wtx) adoptRenamedAlbums(cs *changeSet) error {
	for newID, base := range cs.newAlbums {
		var oldID int64
		err := w.row(`SELECT id FROM albums WHERE base_key = ? AND track_count = 0 AND id != ? ORDER BY id LIMIT 1`, []any{base, newID}, &oldID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var key, title, sk string
		var mode int
		if err := w.row(`SELECT key, mode, title, sort_key FROM albums WHERE id = ?`, []any{newID}, &key, &mode, &title, &sk); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return err
		}
		if _, err := w.exec(`UPDATE tracks SET album_id = ? WHERE album_id = ?`, oldID, newID); err != nil {
			return err
		}
		if _, err := w.exec(`DELETE FROM album_artists WHERE album_id = ?`, oldID); err != nil {
			return err
		}
		if _, err := w.exec(`UPDATE album_artists SET album_id = ? WHERE album_id = ?`, oldID, newID); err != nil {
			return err
		}
		if _, err := w.exec(`DELETE FROM albums WHERE id = ?`, newID); err != nil {
			return err
		}
		if err := w.ftsDelete("album_fts", newID); err != nil {
			return err
		}
		if _, err := w.exec(`UPDATE albums SET key = ?, mode = ?, title = ?, sort_key = ? WHERE id = ?`, key, mode, title, sk, oldID); err != nil {
			return err
		}
		// Refresh at once: the old row must stop looking empty before the
		// next new album searches for one to adopt.
		if err := w.refreshAlbum(oldID, cs); err != nil {
			return err
		}
		delete(cs.albums, newID)
		for k, v := range cs.albumIDs {
			if v == newID {
				cs.albumIDs[k] = oldID
			}
		}
	}
	clear(cs.newAlbums)
	return w.refresh(cs)
}

// sweep removes the albums and artists nothing refers to any more. It runs
// at the end of a scan, after adoptRenamedAlbums had its chance.
func (w *wtx) sweep(cs *changeSet) error {
	rows, err := w.query(`SELECT id FROM albums WHERE track_count = 0`)
	if err != nil {
		return err
	}
	var albums []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		albums = append(albums, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, id := range albums {
		if err := w.markAlbumArtists(id, cs); err != nil {
			return err
		}
		if err := w.ftsDelete("album_fts", id); err != nil {
			return err
		}
		if _, err := w.exec(`DELETE FROM albums WHERE id = ?`, id); err != nil {
			return err
		}
	}
	if err := w.refresh(cs); err != nil {
		return err
	}

	rows, err = w.query(`SELECT id FROM artists WHERE track_count = 0 AND album_count = 0`)
	if err != nil {
		return err
	}
	var artists []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		artists = append(artists, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, id := range artists {
		if err := w.ftsDelete("artist_fts", id); err != nil {
			return err
		}
		if _, err := w.exec(`DELETE FROM artists WHERE id = ?`, id); err != nil {
			return err
		}
	}
	cs.forget()
	return nil
}
