package library

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/azvyae/swara/internal/core"
)

const (
	defaultSearchLimit = 20
	maxSearchLimit     = 200
)

// Search finds tracks, albums, artists and playlists. The text is split into
// words; every word must match the start of a word in the title, an artist
// or the album, with case and diacritics ignored ("bjo hom" finds Björk's
// Homogenic). Results are ranked in strict tiers: matches in the title
// first, then matches that need the artist, then matches that need the
// album; inside a tier the closer match (fewer other words) comes first.
// limit applies to each kind; 0 means 20 and at most 200 are returned.
func (l *Library) Search(ctx context.Context, text string, limit int) (core.SearchResults, error) {
	out := core.SearchResults{Tracks: []core.Track{}, Albums: []core.Album{}, Artists: []core.Artist{}, Playlists: []core.Playlist{}}
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	limit = min(limit, maxSearchLimit)
	tokens := searchTokens(text)
	if len(tokens) == 0 {
		return out, nil
	}

	ids, err := l.searchIDs(ctx, "track_fts", tokens, limit, "title", "title artist", "")
	if err != nil {
		return out, err
	}
	if len(ids) > 0 {
		items, err := l.tracks(ctx, `SELECT `+trackColumns+trackFrom+` WHERE t.id IN (SELECT value FROM json_each(?))`, jsonIDs(ids))
		if err != nil {
			return out, err
		}
		out.Tracks = inOrder(items, ids, func(t core.Track) string { return t.ID }, trackPrefix)
	}

	if ids, err = l.searchIDs(ctx, "album_fts", tokens, limit, "title", ""); err != nil {
		return out, err
	}
	if len(ids) > 0 {
		items, err := l.albums(ctx, `SELECT `+albumColumns+` FROM albums a WHERE a.track_count > 0 AND a.id IN (SELECT value FROM json_each(?))`, jsonIDs(ids))
		if err != nil {
			return out, err
		}
		out.Albums = inOrder(items, ids, func(a core.Album) string { return a.ID }, albumPrefix)
	}

	if ids, err = l.searchIDs(ctx, "artist_fts", tokens, limit, ""); err != nil {
		return out, err
	}
	if len(ids) > 0 {
		items, err := l.artists(ctx, `SELECT `+artistColumns+` FROM artists ar WHERE (ar.track_count > 0 OR ar.album_count > 0) AND ar.id IN (SELECT value FROM json_each(?))`, jsonIDs(ids))
		if err != nil {
			return out, err
		}
		out.Artists = inOrder(items, ids, func(a core.Artist) string { return a.ID }, artistPrefix)
	}

	playlists, err := l.Playlists(ctx)
	if err != nil {
		return out, err
	}
	for _, p := range playlists {
		if len(out.Playlists) == limit {
			break
		}
		if matchesWords(p.Name, tokens) {
			out.Playlists = append(out.Playlists, p)
		}
	}
	return out, nil
}

// searchIDs runs the query once per tier, most specific first, and returns
// up to limit row IDs in rank order. Each tier is a set of columns the words
// must all be found in ("" = any column); a row found by an earlier tier is
// not repeated. A later tier only runs while there is room left, so a query
// that fills the list from titles costs a single index lookup.
func (l *Library) searchIDs(ctx context.Context, table string, tokens []string, limit int, tiers ...string) ([]int64, error) {
	var ids []int64
	seen := map[int64]struct{}{}
	for _, columns := range tiers {
		if len(ids) >= limit {
			break
		}
		// "rank" is the built-in bm25 score: rows where the words make up
		// more of the text score better, so "Blue" beats "Blue Moon Rising".
		// Earlier tiers are subsets of later ones, so asking for limit rows
		// is always enough to fill the rest of the list.
		rows, err := l.query(ctx, `SELECT rowid FROM `+table+` WHERE `+table+` MATCH ? ORDER BY rank LIMIT ?`,
			ftsQuery(tokens, columns), limit)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, fmt.Errorf("library: search: %w", err)
			}
			if _, dup := seen[id]; dup || len(ids) >= limit {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
		if err := rows.Close(); err != nil {
			return nil, fmt.Errorf("library: search: %w", err)
		}
	}
	return ids, nil
}

// jsonIDs renders ids as a JSON array, the one bound parameter that
// json_each turns back into rows. It keeps the statement text constant.
func jsonIDs(ids []int64) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatInt(id, 10))
	}
	b.WriteByte(']')
	return b.String()
}

// inOrder sorts items into the order of ids. Items the index no longer has
// (removed between the two queries) are simply absent.
func inOrder[T any](items []T, ids []int64, idOf func(T) string, prefix string) []T {
	byID := make(map[string]T, len(items))
	for _, it := range items {
		byID[idOf(it)] = it
	}
	out := make([]T, 0, len(items))
	for _, id := range ids {
		if it, ok := byID[prefix+strconv.FormatInt(id, 10)]; ok {
			out = append(out, it)
		}
	}
	return out
}

// matchesWords reports whether every token is the start of a word of text.
func matchesWords(text string, tokens []string) bool {
	words := strings.Fields(indexText(text))
	for _, tok := range tokens {
		found := false
		for _, w := range words {
			if strings.HasPrefix(w, tok) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
