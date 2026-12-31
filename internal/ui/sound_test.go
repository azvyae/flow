package ui

import (
	"testing"

	"github.com/azvyae/flow/internal/audio/eq"
	"github.com/azvyae/flow/internal/core"
)

func TestSoundSettings(t *testing.T) {
	s := newStage(t, 1)
	s.u.openSettings("sound")
	s.settle()
	saved := s.u.b.Settings.Get

	s.click(388, 360) // the lowest band, while the equalizer is off
	if e := saved().Equalizer; e != (core.Equalizer{}) {
		t.Fatalf("an equalizer that is off changed: %+v", e)
	}
	s.click(858, 233)
	s.click(388, 360)
	if e := saved().Equalizer; !e.On || e.Gains[0] != 6 || e.Preset != "" {
		t.Fatalf("after moving the lowest band to +6: %+v", e)
	}
	s.click(742, 234)
	s.picture("sound-presets")
	s.click(700, 173) // the second preset
	if e := saved().Equalizer; e.Preset != eq.Presets()[1].Name || e.Gains != eq.Presets()[1].Gains {
		t.Fatalf("after choosing the second preset: %+v", e)
	}
	s.click(748, 575) // the middle
	if got := saved().CrossfadeSeconds; got != 6 {
		t.Fatalf("crossfade = %d", got)
	}

	// Many changes in one go: the last one counts.
	for i := range 25 {
		s.u.setSound(core.Equalizer{On: true, Gains: [6]float64{float64(i % 12)}}, i%13)
	}
	s.settle()
	if got := saved(); got.Equalizer.Gains[0] != 0 || got.CrossfadeSeconds != 11 {
		t.Fatalf("after a quick drag: %+v", got)
	}
	if s.u.sound.ahead || s.u.sound.saving {
		t.Error("something is still unsaved")
	}
}
