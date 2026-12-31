package library

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/library/tags"
)

// IsAudioFile reports whether the library would index a file with this name.
func IsAudioFile(name string) bool { return isAudioFile(name) }

// TracksByPath returns the tracks the library already holds for these files, by path.
func (l *Library) TracksByPath(ctx context.Context, paths []string) (map[string]core.Track, error) {
	list, err := json.Marshal(paths)
	if err != nil {
		return nil, err
	}
	rows, err := l.query(ctx, `SELECT t.path, t.id FROM tracks t WHERE t.path IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	path := map[string]string{} // track ID -> path
	var ids []string
	for rows.Next() {
		var p string
		var n int64
		if err := rows.Scan(&p, &n); err != nil {
			return nil, fmt.Errorf("library: read tracks by path: %w", err)
		}
		id := trackID(n)
		path[id] = p
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: read tracks by path: %w", err)
	}
	rows.Close()
	tracks, err := l.TracksByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]core.Track, len(tracks))
	for _, t := range tracks {
		out[path[t.ID]] = t
	}
	return out, nil
}

// DescribedFile is an audio file outside the library.
type DescribedFile struct {
	Track core.Track // without an ID; Playable is false when only the tags could be read
	Err   error      // set when the file is not readable audio
}

// DescribeFiles reads files as a scan does, in the given order, but adds
// nothing to the library. Their covers are served like the library's own.
func (l *Library) DescribeFiles(ctx context.Context, paths []string) ([]DescribedFile, error) {
	found := &walkResult{images: map[string]folderImage{}}
	for _, path := range paths {
		dir := filepath.Dir(path)
		if _, ok := found.images[dir]; !ok {
			found.images[dir] = findFolderImage(dir)
		}
	}
	arts := newArtResolver(l, found)
	out := make([]DescribedFile, len(paths))
	var wg sync.WaitGroup
	free := make(chan struct{}, 4)
	now := l.now()
	for i, path := range paths {
		select {
		case free <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return nil, ctx.Err()
		}
		wg.Go(func() {
			defer func() { <-free }()
			dir := filepath.Dir(path)
			// The folders of a loose file name neither its album nor its artist.
			root, _ := albumDir(dir)
			s, err := l.readFile(job{file: foundFile{path: path, dir: dir, root: root}}, now, false, arts)
			if err != nil {
				out[i].Err = err
				return
			}
			out[i].Track = s.track()
			switch s.artSource {
			case artEmbedded:
				l.art.addOutside(s.artKey, path)
			case artFolder:
				l.art.addOutside(s.artKey, arts.image(dir).path)
			}
		})
	}
	wg.Wait()
	return out, ctx.Err()
}

// track is a file as the interface sees it, with names but no library IDs.
func (s *scanned) track() core.Track {
	m := s.meta
	artist := strings.Join(m.AlbumArtists, ", ")
	if artist == "" {
		artist = strings.Join(m.Artists, ", ")
	}
	t := core.Track{
		Source: core.SourceLocal, Title: m.Title, Artists: []core.ArtistRef{},
		Album: core.AlbumRef{Title: m.Album}, AlbumArtist: artist,
		DurationMs: s.duration.Milliseconds(), TrackNumber: m.Track, DiscNumber: m.Disc,
		Year: m.Year, Genre: m.Genre, ArtworkURL: artURL(s.artKey), Format: &s.format, Playable: s.playable,
	}
	for _, name := range m.Artists {
		t.Artists = append(t.Artists, core.ArtistRef{Name: name})
	}
	return t
}

// addOutside records where the picture of a file outside the library is.
func (a *artwork) addOutside(key, path string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.outside[key] = path
	delete(a.misses, key)
}

func (a *artwork) outsideOriginal(key string) []byte {
	a.mu.Lock()
	path := a.outside[key]
	a.mu.Unlock()
	if path == "" {
		return nil
	}
	if isAudioFile(path) || folderImageRank(filepath.Base(path)) < 0 {
		t, err := tags.ReadFile(path, tags.Options{Picture: true})
		if err == nil && t.Picture != nil && contentKey(t.Picture.Data) == key {
			return t.Picture.Data
		}
		return nil
	}
	if data, err := readImageFile(path); err == nil && contentKey(data) == key {
		return data
	}
	return nil
}
