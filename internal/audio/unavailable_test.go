package audio

import (
	"errors"
	"testing"

	"github.com/azvyae/swara/internal/audio/output"
)

func TestPlayWithoutAnAudioSystem(t *testing.T) {
	p, err := NewPlayer(Options{Backend: output.Unavailable(output.ErrNoAudioSystem)})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Play("testdata/a_96_24_2.flac"); !errors.Is(err, output.ErrNoAudioSystem) {
		t.Fatalf("Play = %v, want ErrNoAudioSystem", err)
	}
}
