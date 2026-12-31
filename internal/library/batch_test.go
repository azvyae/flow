package library

import (
	"fmt"
	"github.com/azvyae/swara/internal/core"
	"testing"
	"time"
)

func TestLargeQueueWithDuplicates(t *testing.T) {
	e := smallLibrary(t)
	page, err := e.lib.Tracks(t.Context(), core.ListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 2048)
	for i := range ids {
		ids[i] = page.Items[i%len(page.Items)].ID
	}
	got, err := e.lib.TracksByID(t.Context(), ids)
	if err != nil || len(got) != len(ids) {
		t.Fatalf("got %d tracks: %v", len(got), err)
	}
	for i, track := range got {
		if track.ID != ids[i] {
			t.Fatalf("track %d: %s, want %s", i, track.ID, ids[i])
		}
	}
}

// BenchmarkSearch20K times a prefix lookup after indexing tagged fixtures.
// Setup measures the scanner separately, without decoding audio or artwork.
func BenchmarkSearch20K(b *testing.B) {
	e := newEnv(b)
	for i := 0; i < 1000; i++ {
		title := fmt.Sprintf("Collection %04d", i)
		e.album(title, fmt.Sprintf("Artist %03d", i/10), title, 20)
	}
	before := time.Now()
	e.scan()
	scan := time.Since(before)
	stats, err := e.lib.Stats(b.Context())
	if err != nil || stats.Tracks != 20000 {
		b.Fatalf("scan: %+v %v", stats, err)
	}
	for b.Loop() {
		result, err := e.lib.Search(b.Context(), "collection 012", 20)
		if err != nil || len(result.Tracks) != 20 {
			b.Fatalf("search: %d results, %v", len(result.Tracks), err)
		}
	}
	b.ReportMetric(20000/scan.Seconds(), "tracks/s")
}
