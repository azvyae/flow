package app

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func soloistArchive(t *testing.T, path string, names ...string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g := gzip.NewWriter(f)
	w := tar.NewWriter(g)
	for _, n := range names {
		_ = w.WriteHeader(&tar.Header{Name: n, Mode: 0o755, Size: 4, Typeflag: tar.TypeReg})
		_, _ = w.Write([]byte("test"))
	}
	_ = w.Close()
	_ = g.Close()
}

func TestFindSoloist(t *testing.T) {
	downloads, own := t.TempDir(), filepath.Join(t.TempDir(), "flow", "soloist")
	if p, err := findSoloist(downloads, own); p != "" || err != nil {
		t.Fatalf("empty folder: %q, %v", p, err)
	}
	soloistArchive(t, filepath.Join(downloads, "soloist_release_x86_64.tar.gz"), "./CHANGELOG.md", "./"+soloistName())
	p, err := findSoloist(downloads, own)
	if err != nil || p != filepath.Join(own, soloistName()) {
		t.Fatalf("archive: %q, %v", p, err)
	}
	// A bad archive is refused and leaves the working copy alone.
	bad := t.TempDir()
	badArchive := filepath.Join(bad, "soloist_release_bad.tar.gz")
	soloistArchive(t, badArchive, "../escape", soloistName())
	// Only an archive newer than the copy is opened, and the clock of a file
	// system can be too coarse to tell two writes in a test apart.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(badArchive, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := findSoloist(bad, own); err == nil {
		t.Fatal("a name outside the folder was accepted")
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("the old copy is gone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(own), "escape")); err == nil {
		t.Fatal("the archive wrote outside its folder")
	}
}
