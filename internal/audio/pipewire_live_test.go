//go:build linux && cgo

package audio

import (
	"os"
	"testing"
	"time"
)

// TestPipeWireSink plays into a real PipeWire sink, which simulated devices
// cannot stand in for. It is opt-in so that no test ever makes a sound:
//
//	SWARA_TEST_SINK=<node.name of a null sink> go test -run PipeWireSink ./internal/audio
func TestPipeWireSink(t *testing.T) {
	sink := os.Getenv("SWARA_TEST_SINK")
	if sink == "" {
		t.Skip("SWARA_TEST_SINK is not set")
	}
	for _, exclusive := range []bool{false, true} {
		p, err := NewPlayer(Options{Device: sink, Exclusive: exclusive})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Play("testdata/a_96_24_2.flac"); err != nil {
			t.Fatalf("exclusive %v: %v", exclusive, err)
		}
		timeout := time.After(5 * time.Second)
		for done := false; !done; {
			select {
			case ev := <-p.Events():
				done = ev.Kind == EventTrackFinished
			case <-timeout:
				t.Fatalf("exclusive %v: the track never finished", exclusive)
			}
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
