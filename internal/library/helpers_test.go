package library

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/library/tags/tagtest"
)

// fakeProber stands in for the audio engine: it answers from the file
// extension and counts how often it is asked.
type fakeProber struct {
	calls atomic.Int64
	mu    sync.Mutex
	fail  map[string]error            // by file name
	fixed map[string]core.AudioFormat // by file name
	gate  chan struct{}               // when set, Probe waits for it
}

func (p *fakeProber) Probe(path string) (core.AudioFormat, time.Duration, error) {
	p.calls.Add(1)
	if p.gate != nil {
		<-p.gate
	}
	name := filepath.Base(path)
	p.mu.Lock()
	err, fixed := p.fail[name], p.fixed[name]
	p.mu.Unlock()
	if err != nil {
		return core.AudioFormat{}, 0, err
	}
	if fixed.Codec != "" {
		return fixed, 3 * time.Minute, nil
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".flac":
		return core.AudioFormat{Codec: "flac", Lossless: true, SampleRate: 44100, BitDepth: 16, Channels: 2, BitrateKbps: 900}, 200 * time.Second, nil
	case ".m4a":
		return core.AudioFormat{Codec: "alac", Lossless: true, SampleRate: 48000, BitDepth: 24, Channels: 2, BitrateKbps: 1400}, 201 * time.Second, nil
	case ".wav":
		return core.AudioFormat{Codec: "wav", Lossless: true, SampleRate: 44100, BitDepth: 16, Channels: 2, BitrateKbps: 1411}, 202 * time.Second, nil
	case ".aiff", ".aif":
		return core.AudioFormat{Codec: "aiff", Lossless: true, SampleRate: 44100, BitDepth: 16, Channels: 2, BitrateKbps: 1411}, 203 * time.Second, nil
	case ".mp3":
		return core.AudioFormat{Codec: "mp3", SampleRate: 44100, Channels: 2, BitrateKbps: 320}, 204 * time.Second, nil
	case ".ogg":
		return core.AudioFormat{Codec: "vorbis", SampleRate: 44100, Channels: 2, BitrateKbps: 160}, 205 * time.Second, nil
	case ".opus":
		return core.AudioFormat{Codec: "opus", SampleRate: 48000, Channels: 2, BitrateKbps: 128}, 206 * time.Second, nil
	}
	return core.AudioFormat{}, 0, errors.New("fake prober: unknown type")
}

type env struct {
	t      testing.TB
	lib    *Library
	prober *fakeProber
	music  string // a library folder, already added
	data   string
	cache  string
}

// newEnv opens a library on temporary folders with one music folder added.
func newEnv(t testing.TB, mod ...func(*Options)) *env {
	t.Helper()
	base := t.TempDir()
	// macOS reaches its temporary folder through a symbolic link; resolve it
	// so that paths compare equal to what the walk reports.
	if real, err := filepath.EvalSymlinks(base); err == nil {
		base = real
	}
	e := &env{t: t, prober: &fakeProber{}, music: filepath.Join(base, "Music"), data: filepath.Join(base, "data"), cache: filepath.Join(base, "cache")}
	if err := os.MkdirAll(e.music, 0o755); err != nil {
		t.Fatal(err)
	}
	initialScan := make(chan struct{})
	var once sync.Once
	e.open(append(mod, func(o *Options) {
		onScan := o.OnScan
		o.OnScan = func(status core.ScanStatus) {
			if onScan != nil {
				onScan(status)
			}
			if !status.Running {
				once.Do(func() { close(initialScan) })
			}
		}
	})...)
	if _, err := e.lib.AddFolder(context.Background(), e.music); err != nil {
		t.Fatal(err)
	}
	// The worker can take the request before it acquires the scan slot.
	// Wait for the actual scan before tests start adding files.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	select {
	case <-initialScan:
	case <-ctx.Done():
		t.Fatal("initial scan did not finish")
	}
	select {
	case e.lib.scanSem <- struct{}{}:
		<-e.lib.scanSem
	case <-ctx.Done():
		t.Fatal("initial scan did not release the scan slot")
	}
	return e
}

func (e *env) open(mod ...func(*Options)) {
	e.t.Helper()
	opts := Options{
		DataDir: e.data, CacheDir: e.cache, Prober: e.prober,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, m := range mod {
		m(&opts)
	}
	lib, err := Open(context.Background(), opts)
	if err != nil {
		e.t.Fatal(err)
	}
	e.lib = lib
	e.t.Cleanup(func() { _ = lib.Close() })
}

func (e *env) scan() core.ScanStatus {
	e.t.Helper()
	st, err := e.lib.Scan(context.Background())
	if err != nil {
		e.t.Fatalf("scan: %v", err)
	}
	return st
}

// write puts a generated audio file at rel (relative to the music folder).
// The type follows the extension.
func (e *env) write(rel string, s tagtest.Spec) string {
	e.t.Helper()
	path := filepath.Join(e.music, filepath.FromSlash(rel))
	data, err := tagtest.Build(filepath.Ext(path), s)
	if err != nil {
		e.t.Fatal(err)
	}
	e.put(path, data)
	return path
}

func (e *env) put(path string, data []byte) {
	e.t.Helper()
	if !filepath.IsAbs(path) {
		path = filepath.Join(e.music, filepath.FromSlash(path))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// album writes n tracks of one album into dir (relative).
func (e *env) album(dir, artist, album string, n int, mod ...func(i int, s *tagtest.Spec)) {
	e.t.Helper()
	for i := 1; i <= n; i++ {
		s := tagtest.Spec{
			Title: fmt.Sprintf("%s Song %d", album, i), Artists: []string{artist}, Album: album,
			AlbumArtists: []string{artist}, Track: i, TrackTotal: n, Date: "2001",
		}
		for _, m := range mod {
			m(i, &s)
		}
		e.write(fmt.Sprintf("%s/%02d.flac", dir, i), s)
	}
}

func (e *env) tracks(q core.ListQuery) []core.Track {
	e.t.Helper()
	page, err := e.lib.Tracks(context.Background(), q)
	if err != nil {
		e.t.Fatal(err)
	}
	return page.Items
}

func (e *env) albums(q core.ListQuery) []core.Album {
	e.t.Helper()
	page, err := e.lib.Albums(context.Background(), q)
	if err != nil {
		e.t.Fatal(err)
	}
	return page.Items
}

func (e *env) artists(q core.ListQuery) []core.Artist {
	e.t.Helper()
	page, err := e.lib.Artists(context.Background(), q)
	if err != nil {
		e.t.Fatal(err)
	}
	return page.Items
}

// trackByTitle returns the one track with that title.
func (e *env) trackByTitle(title string) core.Track {
	e.t.Helper()
	var found []core.Track
	for _, t := range e.tracks(core.ListQuery{Limit: 1000}) {
		if t.Title == title {
			found = append(found, t)
		}
	}
	if len(found) != 1 {
		e.t.Fatalf("%d tracks titled %q", len(found), title)
	}
	return found[0]
}

func (e *env) albumByTitle(title string) core.Album {
	e.t.Helper()
	var found []core.Album
	for _, a := range e.albums(core.ListQuery{Limit: 1000}) {
		if a.Title == title {
			found = append(found, a)
		}
	}
	if len(found) != 1 {
		e.t.Fatalf("%d albums titled %q", len(found), title)
	}
	full, err := e.lib.Album(context.Background(), found[0].ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return full
}

func titles(tracks []core.Track) []string {
	out := make([]string, len(tracks))
	for i, t := range tracks {
		out[i] = t.Title
	}
	return out
}

func albumTitles(albums []core.Album) []string {
	out := make([]string, len(albums))
	for i, a := range albums {
		out[i] = a.Title
	}
	return out
}

func artistNames(artists []core.Artist) []string {
	out := make([]string, len(artists))
	for i, a := range artists {
		out[i] = a.Name
	}
	return out
}

var (
	red  = tagtest.JPEG(40, 40, color.RGBA{200, 20, 20, 255})
	blue = tagtest.JPEG(40, 40, color.RGBA{20, 20, 200, 255})
)
