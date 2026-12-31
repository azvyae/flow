package desktop

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestNewLaunchReadsPathsAndFileURLs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	got := NewLaunch([]string{
		"--unknown", "one.flac", "/music/a b.mp3", "file:///music/caf%C3%A9%20%231.ogg", "FILE://localhost/music/x.wav",
		"file://elsewhere/music/x.wav", "file:///bad%zz", "file:///nul%00.wav", "", "--", "-dash.flac",
	}).Files
	want := []string{
		filepath.Join(dir, "one.flac"), "/music/a b.mp3", "/music/café #1.ogg", "/music/x.wav", filepath.Join(dir, "-dash.flac"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
}

func TestLaunchIsBounded(t *testing.T) {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	many := NewLaunch(slices.Repeat([]string{root + "a"}, maxLaunchFiles+1))
	if len(many.Files) != maxLaunchFiles || !many.valid() {
		t.Errorf("kept %d files", len(many.Files))
	}
	long := NewLaunch(slices.Repeat([]string{root + strings.Repeat("a", 1000)}, 2000))
	if len(long.Files) == 0 || !long.valid() {
		t.Errorf("kept %d long paths", len(long.Files))
	}
	for name, bad := range map[string]Launch{
		"relative":   {Files: []string{"a.flac"}},
		"empty":      {Files: []string{""}},
		"NUL":        {Files: []string{root + "a\x00b"}},
		"too many":   {Files: slices.Repeat([]string{root}, maxLaunchFiles+1)},
		"too large":  {Files: []string{root + strings.Repeat("a", maxLaunchBytes)}},
		"long token": {Token: strings.Repeat("a", maxTokenBytes+1)},
		"token":      {Token: "a\nb"},
	} {
		if bad.valid() {
			t.Errorf("%s: accepted", name)
		}
	}
}
