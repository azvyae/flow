package library

import (
	"context"
	"database/sql"
	"fmt"
)

// ftsTokenizer splits on anything that is not a letter, number or mark and
// leaves the text as it is: folding is done in Go before text is stored, so
// index and queries always agree (see indexText).
const ftsTokenizer = `tokenize = "unicode61 remove_diacritics 0 categories 'L* N* M* Co'"`

// migrations are applied in order; the index of the last one applied is kept
// in PRAGMA user_version. Never edit a released entry: append a new one.
var migrations = []string{
	// 1: first schema.
	`
CREATE TABLE folders (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	path         TEXT NOT NULL UNIQUE,
	added_at     INTEGER NOT NULL,
	last_scan_at INTEGER NOT NULL DEFAULT 0,
	missing      INTEGER NOT NULL DEFAULT 0
);

-- key is the folded name: one row per artist however the name is written.
CREATE TABLE artists (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	key         TEXT NOT NULL UNIQUE,
	name        TEXT NOT NULL,
	sort_key    TEXT NOT NULL,
	album_count INTEGER NOT NULL DEFAULT 0,
	track_count INTEGER NOT NULL DEFAULT 0,
	lossless    INTEGER NOT NULL DEFAULT 0,
	artwork_key TEXT NOT NULL DEFAULT ''
);
CREATE INDEX artists_sort ON artists(sort_key, id);

-- key is how tracks find their album (see albumKey); base_key is the same
-- without the folder, used to keep the ID when an album folder is renamed.
-- mode: 0 = album artist from the tags, 1 = compilation flag, 2 = derived
-- from the track artists. Counts, year, artwork and format are aggregates of
-- the tracks, refreshed whenever the tracks change.
CREATE TABLE albums (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	key         TEXT NOT NULL UNIQUE,
	base_key    TEXT NOT NULL,
	mode        INTEGER NOT NULL,
	title       TEXT NOT NULL,
	sort_key    TEXT NOT NULL,
	artists     TEXT NOT NULL DEFAULT '',
	artist_name TEXT NOT NULL DEFAULT '',
	artist_sort TEXT NOT NULL DEFAULT '',
	year        INTEGER NOT NULL DEFAULT 0,
	track_count INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	artwork_key TEXT NOT NULL DEFAULT '',
	added_at    INTEGER NOT NULL DEFAULT 0,
	codec       TEXT NOT NULL DEFAULT '',
	lossless    INTEGER NOT NULL DEFAULT 0,
	sample_rate INTEGER NOT NULL DEFAULT 0,
	bit_depth   INTEGER NOT NULL DEFAULT 0,
	channels    INTEGER NOT NULL DEFAULT 0,
	bitrate     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX albums_base ON albums(base_key);
CREATE INDEX albums_sort ON albums(sort_key, id);
CREATE INDEX albums_artist ON albums(artist_sort, year, sort_key, id);
CREATE INDEX albums_added ON albums(added_at, id);

CREATE TABLE album_artists (
	album_id  INTEGER NOT NULL REFERENCES albums(id) ON DELETE CASCADE,
	position  INTEGER NOT NULL,
	artist_id INTEGER NOT NULL REFERENCES artists(id),
	PRIMARY KEY (album_id, position)
) WITHOUT ROWID;
CREATE INDEX album_artists_artist ON album_artists(artist_id, album_id);

-- artists is the packed list of (artist id, name as tagged) for display, so
-- listing tracks needs no join per row. track_artists is the same relation
-- for lookups by artist.
CREATE TABLE tracks (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	folder_id   INTEGER NOT NULL REFERENCES folders(id),
	path        TEXT NOT NULL UNIQUE,
	dir         TEXT NOT NULL,
	size        INTEGER NOT NULL,
	mtime_ns    INTEGER NOT NULL,
	title       TEXT NOT NULL,
	sort_title  TEXT NOT NULL,
	artists     TEXT NOT NULL DEFAULT '',
	sort_artist TEXT NOT NULL DEFAULT '',
	primary_artist_id INTEGER NOT NULL DEFAULT 0,
	album_id    INTEGER NOT NULL REFERENCES albums(id),
	sort_album  TEXT NOT NULL DEFAULT '',
	disc_no     INTEGER NOT NULL DEFAULT 0,
	track_no    INTEGER NOT NULL DEFAULT 0,
	year        INTEGER NOT NULL DEFAULT 0,
	genre       TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	codec       TEXT NOT NULL DEFAULT '',
	lossless    INTEGER NOT NULL DEFAULT 0,
	sample_rate INTEGER NOT NULL DEFAULT 0,
	bit_depth   INTEGER NOT NULL DEFAULT 0,
	channels    INTEGER NOT NULL DEFAULT 0,
	bitrate     INTEGER NOT NULL DEFAULT 0,
	fmt_rank    INTEGER NOT NULL DEFAULT 0,
	artwork_key TEXT NOT NULL DEFAULT '',
	art_source  INTEGER NOT NULL DEFAULT 0,
	playable    INTEGER NOT NULL DEFAULT 1,
	added_at    INTEGER NOT NULL
);
CREATE INDEX tracks_album ON tracks(album_id, disc_no, track_no);
CREATE INDEX tracks_dir ON tracks(dir);
CREATE INDEX tracks_folder ON tracks(folder_id);
CREATE INDEX tracks_title ON tracks(sort_title, id);
CREATE INDEX tracks_artist ON tracks(sort_artist, sort_album, disc_no, track_no, id);
CREATE INDEX tracks_sort_album ON tracks(sort_album, album_id, disc_no, track_no, id);
CREATE INDEX tracks_added ON tracks(added_at, id);
CREATE INDEX tracks_year ON tracks(year, sort_album, id);
CREATE INDEX tracks_duration ON tracks(duration_ms, id);
CREATE INDEX tracks_artwork ON tracks(artwork_key) WHERE artwork_key != '';

CREATE TABLE track_artists (
	track_id  INTEGER NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
	position  INTEGER NOT NULL,
	artist_id INTEGER NOT NULL REFERENCES artists(id),
	PRIMARY KEY (track_id, position)
) WITHOUT ROWID;
CREATE INDEX track_artists_artist ON track_artists(artist_id, track_id);

-- The folder image (cover.jpg and the like) each folder with tracks had at
-- the last scan, so a changed or new image is noticed without rereading tags.
CREATE TABLE folder_art (
	dir         TEXT PRIMARY KEY,
	image_path  TEXT NOT NULL,
	size        INTEGER NOT NULL,
	mtime_ns    INTEGER NOT NULL,
	artwork_key TEXT NOT NULL
) WITHOUT ROWID;
CREATE INDEX folder_art_key ON folder_art(artwork_key);

CREATE TABLE playlists (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name       TEXT NOT NULL,
	sort_key   TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE playlist_tracks (
	playlist_id INTEGER NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
	position    INTEGER NOT NULL,
	track_id    INTEGER NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
	PRIMARY KEY (playlist_id, position)
) WITHOUT ROWID;
CREATE INDEX playlist_tracks_track ON playlist_tracks(track_id);

-- Search. The tables hold no copy of the text (content=''), only the index;
-- rowid is the track, album or artist id.
CREATE VIRTUAL TABLE track_fts USING fts5(title, artist, album, content='', contentless_delete=1, prefix='1 2 3', ` + ftsTokenizer + `);
CREATE VIRTUAL TABLE album_fts USING fts5(title, artist, content='', contentless_delete=1, prefix='1 2 3', ` + ftsTokenizer + `);
CREATE VIRTUAL TABLE artist_fts USING fts5(name, content='', contentless_delete=1, prefix='1 2 3', ` + ftsTokenizer + `);
`,
}

// migrate brings the database to the current schema, one transaction per
// step. A database written by a newer Swara is refused instead of guessed at.
func migrate(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("library: read schema version: %w", err)
	}
	if version > len(migrations) {
		return fmt.Errorf("library: the index was written by a newer version of Swara (schema %d, this build knows %d)", version, len(migrations))
	}
	for v := version; v < len(migrations); v++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("library: migrate to schema %d: %w", v+1, err)
		}
		if _, err := tx.ExecContext(ctx, migrations[v]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("library: migrate to schema %d: %w", v+1, err)
		}
		// PRAGMA takes no bound parameters; v is our own integer.
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", v+1)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("library: migrate to schema %d: %w", v+1, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("library: migrate to schema %d: %w", v+1, err)
		}
	}
	return nil
}
