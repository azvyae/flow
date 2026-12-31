package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/azvyae/swara/internal/core"
)

func TestResumeOnlyLocal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume.json")
	item := func(id string) core.QueueItem { return core.QueueItem{Track: core.Track{ID: id}} }
	current := item("local:track:2")
	q := core.Queue{Source: core.SourceLocal, Previous: []core.QueueItem{item("local:track:1")}, Current: &current, Upcoming: []core.QueueItem{item("local:track:1")}}
	if err := saveResume(path, q, 4321); err != nil {
		t.Fatal(err)
	}
	got, err := readResume(path)
	if err != nil || got.Index != 1 || got.Position != 4321 || !slices.Equal(got.IDs, []string{"local:track:1", "local:track:2", "local:track:1"}) {
		t.Fatalf("unexpected resume point %+v, %v", got, err)
	}
	q.Upcoming[0] = item("spotify:track:x")
	if err := saveResume(path, q, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("mixed queue left a resume file")
	}
}
