package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/azvyae/flow/internal/audio"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/library"
)

// maxOpenedFiles bounds what one folder can put in the queue.
const maxOpenedFiles = 10_000

// filePrefix starts the IDs of opened files that are not in the library. They
// are valid until Flow quits.
const filePrefix = "local:file:"

func isFileID(id string) bool { return strings.HasPrefix(id, filePrefix) }

// fileReader is the part of the library that opening files needs.
type fileReader interface {
	TracksByPath(context.Context, []string) (map[string]core.Track, error)
	DescribeFiles(context.Context, []string) ([]library.DescribedFile, error)
}

// openedFiles are the files opened in this session that the library does not hold.
type openedFiles struct {
	files  []openedFile
	byPath map[string]int
}

type openedFile struct {
	path  string
	track core.Track
}

func (o *openedFiles) add(path string, track core.Track) core.Track {
	i, ok := o.byPath[path]
	if !ok {
		if o.byPath == nil {
			o.byPath = map[string]int{}
		}
		i = len(o.files)
		o.byPath[path] = i
		o.files = append(o.files, openedFile{})
	}
	track.ID = filePrefix + strconv.Itoa(i+1)
	o.files[i] = openedFile{path, track}
	return track
}

func (o *openedFiles) get(id string) (openedFile, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(id, filePrefix))
	if err != nil || n < 1 || n > len(o.files) {
		return openedFile{}, false
	}
	return o.files[n-1], true
}

// merge puts the opened files among ids back between the library's tracks,
// which are in the order of ids but lack the deleted ones.
func (o *openedFiles) merge(ids []string, known []core.Track) []core.Track {
	var tracks []core.Track
	for _, id := range ids {
		if isFileID(id) {
			if file, ok := o.get(id); ok {
				tracks = append(tracks, file.track)
			}
		} else if len(known) > 0 && known[0].ID == id {
			tracks = append(tracks, known[0])
			known = known[1:]
		}
	}
	return tracks
}

func (p *PlayerService) trackPath(id string) (string, error) {
	if !isFileID(id) {
		return p.lib.TrackPath(p.ctx, id)
	}
	if file, ok := p.localQueue.opened.get(id); ok {
		return file.path, nil
	}
	return "", fmt.Errorf("%w: %s", library.ErrNotFound, id)
}

// PlayFiles replaces the queue with audio files, and the audio files in
// folders, and plays it. Nothing is added to the library. Files that cannot be
// played are left out; the error then says so although the rest plays.
func (p *PlayerService) PlayFiles(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	reader, ok := p.lib.(fileReader)
	if !ok || p.local == nil {
		return errors.New("local playback is unavailable")
	}
	var skipped skippedFiles
	files, err := expandFiles(p.ctx, paths, &skipped)
	if err != nil {
		return err
	}
	// Reading many files takes a while, so the player is not locked for it.
	known, err := reader.TracksByPath(p.ctx, files)
	if err != nil {
		return plain(err)
	}
	var fresh []string
	for _, path := range files {
		if !known[path].Playable {
			fresh = append(fresh, path)
		}
	}
	described, err := reader.DescribeFiles(p.ctx, fresh)
	if err != nil {
		return plain(err)
	}
	var playable []openedFile
	for _, path := range files {
		if track := known[path]; track.Playable {
			playable = append(playable, openedFile{path, track})
			continue
		}
		file := described[0]
		described = described[1:]
		if reason := unplayableFile(path, file); reason != "" {
			skipped.add(path, reason)
			continue
		}
		playable = append(playable, openedFile{path, file.Track})
	}
	if len(playable) == 0 {
		return skipped.error()
	}
	err = p.command("play files", func() error {
		tracks := make([]core.Track, len(playable))
		for i, file := range playable {
			tracks[i] = file.track
			if file.track.ID == "" {
				tracks[i] = p.localQueue.opened.add(file.path, file.track)
			}
		}
		// Like an album, the queue starts at the first file that works.
		return p.startLocalQueue(tracks, core.PlayRequest{ContextID: "local:files"}, true, 0)
	})
	if err != nil {
		return err
	}
	return skipped.error()
}

func unplayableFile(path string, file library.DescribedFile) string {
	if file.Err == nil && file.Track.Playable {
		return ""
	}
	format, _, err := audio.Probe(path)
	switch {
	case errors.Is(err, audio.ErrUnsupported):
		switch format.Codec {
		case "aac":
			return "Flow does not support AAC audio"
		case "opus":
			return "Flow does not support Opus audio"
		}
		return "Flow does not support this format"
	case errors.Is(err, fs.ErrPermission):
		return "Flow may not read the file"
	case errors.Is(err, audio.ErrCorrupt):
		return "it is damaged or not an audio file"
	}
	return "the file could not be read"
}

// expandFiles replaces each folder with the audio files in it.
func expandFiles(ctx context.Context, paths []string, skipped *skippedFiles) ([]string, error) {
	var files []string
	for _, path := range paths {
		path = filepath.Clean(path)
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			skipped.add(path, "the file is missing")
		case errors.Is(err, fs.ErrPermission):
			skipped.add(path, "Flow may not read the file")
		case err != nil:
			skipped.add(path, "the file could not be read")
		case info.IsDir():
			before := len(files)
			if files, err = folderFiles(ctx, path, files); err != nil {
				return nil, err
			}
			if len(files) == before {
				skipped.add(path, "Flow found no music in this folder")
			}
		case info.Mode().IsRegular():
			files = append(files, path)
		default:
			skipped.add(path, "it is not a file")
		}
	}
	return files[:min(len(files), maxOpenedFiles)], nil
}

// folderFiles appends the audio files in dir in name order, then those in its
// subfolders. Links to folders are not followed, so it always ends.
func folderFiles(ctx context.Context, dir string, files []string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return files, nil
	}
	var names, folders []string
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case strings.HasPrefix(name, "."):
		case entry.IsDir():
			folders = append(folders, filepath.Join(dir, name))
		case library.IsAudioFile(name):
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				names = append(names, path)
			}
		}
	}
	SortFiles(names)
	SortFiles(folders)
	files = append(files, names...)
	for _, folder := range folders {
		if len(files) >= maxOpenedFiles {
			break
		}
		if files, err = folderFiles(ctx, folder, files); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// SortFiles sorts paths as file managers do: by name, with numbers by value.
func SortFiles(paths []string) {
	slices.SortStableFunc(paths, func(a, b string) int {
		return cmp.Or(compareNames(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	})
}

func compareNames(a, b string) int {
	for a != "" && b != "" {
		na, nb := digits(a), digits(b)
		if na > 0 && nb > 0 {
			va, vb := strings.TrimLeft(a[:na], "0"), strings.TrimLeft(b[:nb], "0")
			if c := cmp.Or(cmp.Compare(len(va), len(vb)), strings.Compare(va, vb)); c != 0 {
				return c
			}
			a, b = a[na:], b[nb:]
			continue
		}
		if a[0] != b[0] {
			return cmp.Compare(a[0], b[0])
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}

func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// skippedFiles words what PlayFiles left out: the first file by name, the rest by number.
type skippedFiles struct {
	name, reason string
	count        int
}

func (s *skippedFiles) add(path, reason string) {
	if s.count == 0 {
		s.name, s.reason = filepath.Base(path), reason
	}
	s.count++
}

func (s *skippedFiles) error() error {
	if s.count == 0 {
		return nil
	}
	text := fmt.Sprintf("“%s” cannot be played: %s.", s.name, s.reason)
	switch s.count {
	case 1:
	case 2:
		text += " One more item was skipped."
	default:
		text += fmt.Sprintf(" %d more items were skipped.", s.count-1)
	}
	return &userError{text, errUnplayable}
}
