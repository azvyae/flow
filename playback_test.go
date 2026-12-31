package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/azvyae/swara/internal/app"
	"github.com/azvyae/swara/internal/audio"
	"github.com/azvyae/swara/internal/audio/output"
	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/library"
)

// Exercise the same boundaries as a desktop session without an audio device.
func TestLocalSession(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	data, err := os.ReadFile("internal/audio/testdata/a_96_24_2.flac")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "test.flac"), data, 0600); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Open(ctx, library.Options{DataDir: t.TempDir(), CacheDir: t.TempDir(), Prober: fileProber{}})
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	svc := app.NewLibraryService(ctx, lib, func() (string, error) { return root, nil }, nil)
	if _, err := svc.AddFolder(); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	page, err := svc.Tracks(core.ListQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("scan: %+v %v", page, err)
	}
	track := page.Items[0]
	if f := track.Format; f == nil || !f.Lossless || f.BitDepth != 24 || f.SampleRate != 96000 {
		t.Fatalf("format: %+v", f)
	}
	sink := &output.Capture{}
	sink.SetBudget(0)
	engine, err := audio.NewPlayer(audio.Options{Backend: sink})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ready := make(chan struct{}, 1)
	player := app.NewPlayerService(ctx, lib, engine, nil, func(name string, v any) {
		if s, ok := v.(core.PlaybackState); ok && s.Status == core.StatusPlaying {
			select {
			case ready <- struct{}{}:
			default:
			}
		}
	})
	defer player.Stop()
	req := core.PlayRequest{TrackIDs: []string{track.ID}}
	if err := app.RestoreLocal(player, req, 50); err != nil {
		t.Fatal(err)
	}
	if s := player.State(); s.Status != core.StatusPaused || s.Track == nil || s.Track.ID != track.ID {
		t.Fatalf("restore: %+v", s)
	}
	if err := player.Resume(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("no playback event")
	}
	if q := player.Queue(); q.Current == nil || q.Current.Track.ID != track.ID {
		t.Fatalf("queue: %+v", q)
	}
	if err := player.StopPlayback(); err != nil {
		t.Fatal(err)
	}
	if err := player.Play(req); err != nil {
		t.Fatal(err)
	}
}
