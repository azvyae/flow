package app

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/audio"
	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/library"
)

type filesProber struct{}

func (filesProber) Probe(path string) (core.AudioFormat, time.Duration, error) {
	return audio.Probe(path)
}

func newFilesTest(t *testing.T) (*PlayerService, *library.Library) {
	t.Helper()
	lib, err := library.Open(t.Context(), library.Options{
		DataDir: t.TempDir(), CacheDir: t.TempDir(), Prober: filesProber{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	requirePlayerOK(t, err)
	capture := &output.Capture{}
	capture.SetBudget(0)
	local, err := audio.NewPlayer(audio.Options{Backend: capture})
	requirePlayerOK(t, err)
	p := newPlayerService(t.Context(), lib, local, nil, nil)
	t.Cleanup(func() {
		p.Stop()
		local.Close()
		lib.Close()
	})
	return p, lib
}

func copyFixture(t *testing.T, fixture, to string) string {
	t.Helper()
	data, err := os.ReadFile(playerFixture(fixture))
	requirePlayerOK(t, err)
	requirePlayerOK(t, os.MkdirAll(filepath.Dir(to), 0o700))
	requirePlayerOK(t, os.WriteFile(to, data, 0o600))
	return to
}

func queueTitles(q core.Queue) []string {
	var titles []string
	for _, item := range slices.Concat(q.Previous, []core.QueueItem{*q.Current}, q.Upcoming) {
		titles = append(titles, item.Track.Title)
	}
	return titles
}

func TestPlayFilesPlaysAFolderInOrder(t *testing.T) {
	p, lib := newFilesTest(t)
	dir := t.TempDir()
	copyFixture(t, "a_44_16_2.flac", filepath.Join(dir, "10 Ten.flac"))
	copyFixture(t, "a_44_16_2_cbr.mp3", filepath.Join(dir, "2 Two.mp3"))
	copyFixture(t, "a_44_16_2.ogg", filepath.Join(dir, "B side", "1 Last.ogg"))
	copyFixture(t, "a_44_16_2.wav", filepath.Join(dir, ".hidden.wav"))
	requirePlayerOK(t, os.WriteFile(filepath.Join(dir, "cover.png"), onePixel, 0o600))
	requirePlayerOK(t, p.PlayFiles([]string{dir}))

	q := p.Queue()
	if got, want := queueTitles(q), []string{"Two", "Ten", "Last"}; !slices.Equal(got, want) {
		t.Fatalf("queue = %q, want %q", got, want)
	}
	s := p.State()
	if s.Status != core.StatusPlaying || s.Source != core.SourceLocal || s.Track.ID != "local:file:1" || s.Track.Format.Codec != "mp3" || s.Track.DurationMs == 0 {
		t.Fatalf("state = %+v, track %+v", s, s.Track)
	}
	if file, err := lib.ArtworkFile(context.Background(), s.Track.ArtworkURL, 64); err != nil {
		t.Errorf("folder cover: %v", err)
	} else if data, _ := os.ReadFile(file); !slices.Equal(data, onePixel) {
		t.Error("the folder cover is another picture")
	}
	stats, err := lib.Stats(t.Context())
	requirePlayerOK(t, err)
	if stats.Tracks != 0 {
		t.Errorf("%d tracks were added to the library", stats.Tracks)
	}

	// The IDs work wherever the queue takes local tracks.
	requirePlayerOK(t, p.Next())
	requirePlayerOK(t, p.EnqueueNext([]string{"local:file:1", "local:file:99"}))
	if got, want := queueTitles(p.Queue()), []string{"Two", "Ten", "Two", "Last"}; !slices.Equal(got, want) {
		t.Errorf("queue = %q, want %q", got, want)
	}
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{"local:file:3", "local:file:2"}, StartIndex: 1}))
	if got := p.State().Track.Title; got != "Ten" {
		t.Errorf("playing %q", got)
	}
	// The same file keeps its ID.
	requirePlayerOK(t, p.PlayFiles([]string{filepath.Join(dir, "10 Ten.flac")}))
	if got := p.State().Track.ID; got != "local:file:2" {
		t.Errorf("ID = %s", got)
	}
}

func TestPlayFilesUsesLibraryTracks(t *testing.T) {
	p, lib := newFilesTest(t)
	music := t.TempDir()
	known := copyFixture(t, "a_44_16_2.flac", filepath.Join(music, "Known.flac"))
	loose := copyFixture(t, "b_44_16_2.flac", filepath.Join(t.TempDir(), "Loose.flac"))
	_, err := lib.AddFolder(t.Context(), music)
	requirePlayerOK(t, err)
	_, err = lib.Scan(t.Context())
	requirePlayerOK(t, err)

	requirePlayerOK(t, p.PlayFiles([]string{loose, known}))
	q := p.Queue()
	if q.Current.Track.ID != "local:file:1" || len(q.Upcoming) != 1 || !strings.HasPrefix(q.Upcoming[0].Track.ID, "local:track:") {
		t.Fatalf("queue = %+v", q)
	}
	ids := []string{q.Upcoming[0].Track.ID, "local:track:999", "local:file:1"}
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: ids, StartIndex: 2}))
	if got := queueTrackIDs(p.Queue().Previous); p.State().Track.ID != ids[2] || !slices.Equal(got, ids[:1]) {
		t.Errorf("mixed list plays %s after %v", p.State().Track.ID, got)
	}
}

func TestPlayFilesSaysWhatItCannotPlay(t *testing.T) {
	p, _ := newFilesTest(t)
	dir := t.TempDir()
	notes := filepath.Join(dir, "notes.txt")
	requirePlayerOK(t, os.WriteFile(notes, []byte("Nothing to hear here, only text."), 0o600))
	aac := copyFixture(t, "a_44_16_2_aac.m4a", filepath.Join(dir, "a", "aac.m4a"))
	opus := copyFixture(t, "a_48_16_1.opus", filepath.Join(dir, "a", "voice.opus"))
	good := copyFixture(t, "a_44_16_2.m4a", filepath.Join(dir, "good.m4a"))
	empty := filepath.Join(dir, "empty")
	requirePlayerOK(t, os.Mkdir(empty, 0o700))
	missing := filepath.Join(dir, "gone.flac")

	for _, test := range []struct {
		paths []string
		want  string
	}{
		{[]string{aac}, "“aac.m4a” cannot be played: Flow does not support AAC audio."},
		{[]string{opus}, "“voice.opus” cannot be played: Flow does not support Opus audio."},
		{[]string{notes}, "“notes.txt” cannot be played: it is damaged or not an audio file."},
		{[]string{missing}, "“gone.flac” cannot be played: the file is missing."},
		{[]string{empty}, "“empty” cannot be played: Flow found no music in this folder."},
		{[]string{missing, empty, notes}, "“gone.flac” cannot be played: the file is missing. 2 more items were skipped."},
	} {
		if err := p.PlayFiles(test.paths); err == nil || err.Error() != test.want {
			t.Errorf("PlayFiles(%v) = %v, want %s", test.paths, err, test.want)
		}
	}
	if s := p.State(); s.Track != nil {
		t.Errorf("playing %+v", s.Track)
	}
	// What can be played plays, and the message still names the rest.
	err := p.PlayFiles([]string{aac, good})
	if err == nil || !strings.Contains(err.Error(), "AAC") {
		t.Errorf("error = %v", err)
	}
	if s := p.State(); s.Status != core.StatusPlaying || s.Track.Title != "good" || len(p.Queue().Upcoming) != 0 {
		t.Errorf("state = %+v", s)
	}
}

func TestSortFiles(t *testing.T) {
	got := []string{"/m/Track 10.mp3", "/m/track 2.mp3", "/m/Track 1.mp3", "/m/a.mp3", "/m/Track 02b.mp3"}
	SortFiles(got)
	want := []string{"/m/a.mp3", "/m/Track 1.mp3", "/m/track 2.mp3", "/m/Track 02b.mp3", "/m/Track 10.mp3"}
	if !slices.Equal(got, want) {
		t.Errorf("sorted %q, want %q", got, want)
	}
}

var onePixel = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82")
