package app

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/core"
)

type filterLog struct {
	mu    sync.Mutex
	calls []string
	gone  chan struct{}
}

func (f *filterLog) add(format string, args ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
	return nil
}
func (f *filterLog) Set(e core.Equalizer) error { return f.add("set %g", e.Gains[0]) }
func (f *filterLog) Target(id string) error     { return f.add("target %s", id) }
func (f *filterLog) Attach(pid int) error       { return f.add("attach %d", pid) }
func (f *filterLog) Detach() error              { return f.add("detach") }
func (f *filterLog) Close() error               { return f.add("close") }
func (f *filterLog) Done() <-chan struct{}      { return f.gone }

func (f *filterLog) expect(t *testing.T, want ...string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.mu.Lock()
		got := slices.Clone(f.calls)
		f.mu.Unlock()
		if slices.Equal(got, want) {
			f.mu.Lock()
			f.calls = nil
			f.mu.Unlock()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("calls %q, want %q", got, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSpotifySoundFollowsSoloistAndSettings(t *testing.T) {
	log := &filterLog{}
	var mu sync.Mutex
	var set core.Settings
	pid := 0
	shaped := false
	ctx, cancel := context.WithCancel(t.Context())
	changes := make(chan core.SpotifyStatus)
	s := newSpotifySound(ctx, func() (soundFilter, error) { return log, log.add("open") },
		func() int { mu.Lock(); defer mu.Unlock(); return pid },
		func() core.Settings { mu.Lock(); defer mu.Unlock(); return set },
		func(on bool) { mu.Lock(); defer mu.Unlock(); shaped = on }, changes, func() {})
	edit := func(fn func()) { mu.Lock(); fn(); mu.Unlock(); s.Refresh() }

	changes <- core.SpotifyStatus{} // off: nothing is opened
	log.expect(t)
	edit(func() { set.Equalizer.On, set.Equalizer.Gains[0] = true, 3 })
	changes <- core.SpotifyStatus{}
	log.expect(t) // no Soloist yet
	mu.Lock()
	pid = 7
	mu.Unlock()
	changes <- core.SpotifyStatus{}
	log.expect(t, "open", "set 3", "target ", "attach 7")
	edit(func() { set.Equalizer.Gains[0] = 5 })
	log.expect(t, "set 5")
	edit(func() { set.OutputDeviceID = "dac" })
	log.expect(t, "target dac")
	edit(func() { pid = 8 })
	log.expect(t, "attach 8")
	mu.Lock()
	if !shaped {
		t.Error("the signal path was not told")
	}
	mu.Unlock()
	edit(func() { set.Equalizer.On = false })
	log.expect(t, "detach")
	edit(func() { set.Equalizer.On, set.Exclusive = true, true }) // Soloist gives up the device then
	log.expect(t, "attach 8")
	cancel()
	_ = s.Wait()
	log.expect(t, "detach", "close")
}

func TestSpotifySoundGivesUpWhereItCannotWork(t *testing.T) {
	s := newSpotifySound(t.Context(), func() (soundFilter, error) { return nil, output.ErrUnsupported },
		func() int { return 1 }, func() core.Settings { return core.Settings{Equalizer: core.Equalizer{On: true}} },
		func(bool) { t.Error("nothing is shaped") }, nil, func() {})
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("still trying")
	}
}

func TestSettingsKeepSoundInRange(t *testing.T) {
	s := NewSettingsService(t.TempDir()+"/settings.json", core.Settings{Appearance: "auto"}, nil, nil, nil)
	got, err := s.Update(core.Settings{Appearance: "auto", CrossfadeSeconds: 99, Equalizer: core.Equalizer{On: true, Gains: [6]float64{40, -40}}})
	if err != nil || got.CrossfadeSeconds != core.MaxCrossfade || got.Equalizer.Gains != [6]float64{12, -12} {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSoloistSharesTheDeviceForTheEqualizer(t *testing.T) {
	for _, exclusive := range []bool{false, true} {
		for _, on := range []bool{false, true} {
			got := spotifyExclusive(core.Settings{Exclusive: exclusive, Equalizer: core.Equalizer{On: on}})
			if want := exclusive && !(on && runtime.GOOS == "linux"); got != want {
				t.Errorf("exclusive %v, equalizer %v: Soloist exclusive %v", exclusive, on, got)
			}
		}
	}
}
