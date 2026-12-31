package ui

import (
	"testing"

	"gioui.org/io/pointer"

	"github.com/azvyae/flow/internal/core"
)

func TestShell(t *testing.T) {
	s := newStage(t, 24)
	if s.u.albums.list.total != 24 {
		t.Fatalf("%d albums, want 24", s.u.albums.list.total)
	}
	s.picture("albums")
	s.click(80, 190) // Songs in the sidebar
	if v := s.u.here().view; v != "songs" {
		t.Fatalf("view %q after clicking Songs", v)
	}
	s.click(500, 230)
	if s.u.songs.sel == "" {
		t.Fatal("a click selects a song")
	}
	if err := s.u.b.Player.Play(core.PlayRequest{ContextID: "local:songs"}); err == nil {
		t.Log("fixtures have no audio; playing them is expected to fail")
	}
	s.picture("songs")
	s.press(500, 230, pointer.ButtonSecondary)
	s.u.settings.Appearance = "dark"
	s.u.applyTheme()
	s.picture("songs-dark")
}

func TestFirstRun(t *testing.T) {
	s := newStage(t, 0)
	s.picture("first-run")
}

// BenchmarkSongs draws the Songs table with 20 000 songs while it scrolls.
func BenchmarkSongs(b *testing.B) {
	s := newStage(b, 2000)
	s.u.goTo("songs", "")
	s.settle()
	b.ReportAllocs()
	for b.Loop() {
		sc := s.u.scrolls["songs"]
		sc.off += 37
		if sc.off > 600000 {
			sc.off = 0
		}
		s.frame()
	}
}
