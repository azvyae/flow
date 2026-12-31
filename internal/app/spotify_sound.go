package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/spotify"
)

// soundFilter is output.EqualizerSink.
type soundFilter interface {
	Set(core.Equalizer) error
	Target(deviceID string) error
	Attach(pid int) error
	Detach() error
	Close() error
	Done() <-chan struct{} // closed when the audio system went away
}

// SpotifySound sends what Soloist plays through the equalizer. Soloist plays
// to the system by itself, so this works only where Flow can put a filter
// between the two, which is on Linux. The filter exists from the first use on.
type SpotifySound struct {
	open     func() (soundFilter, error)
	pid      func() int
	settings func() core.Settings
	shaped   func(bool) // told whether the equalizer is in the way

	wake chan struct{}
	done chan struct{}
}

// NewSpotifySound follows Soloist and the settings until ctx ends. Refresh
// makes it look at the settings again.
func NewSpotifySound(ctx context.Context, s *spotify.Service, settings func() core.Settings, shaped func(bool)) *SpotifySound {
	open := func() (soundFilter, error) {
		sink, err := output.NewEqualizerSink()
		if err != nil {
			return nil, err // not a nil *EqualizerSink in an interface
		}
		return sink, nil
	}
	changes, unsubscribe := s.StatusChanges()
	return newSpotifySound(ctx, open, s.SoloistPID, settings, shaped, changes, unsubscribe)
}

func newSpotifySound(ctx context.Context, open func() (soundFilter, error), pid func() int, settings func() core.Settings,
	shaped func(bool), changes <-chan core.SpotifyStatus, unsubscribe func()) *SpotifySound {
	s := &SpotifySound{open: open, pid: pid, settings: settings, shaped: shaped, wake: make(chan struct{}, 1), done: make(chan struct{})}
	s.Refresh()
	go func() {
		defer close(s.done)
		defer unsubscribe()
		s.run(ctx, changes)
	}()
	return s
}

// retryFilter gives a restarted PipeWire time to come up.
const retryFilter = 2 * time.Second

// Refresh applies changed settings. It does not wait.
func (s *SpotifySound) Refresh() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Wait returns once ctx has ended and the filter is gone.
func (s *SpotifySound) Wait() error {
	<-s.done
	return nil
}

func (s *SpotifySound) run(ctx context.Context, changes <-chan core.SpotifyStatus) {
	var filter soundFilter
	var curve core.Equalizer
	var device string
	var attached int
	defer func() {
		if filter != nil {
			if err := errors.Join(filter.Detach(), filter.Close()); err != nil {
				slog.Warn("close the equalizer for Spotify", "error", err)
			}
		}
	}()
	var warned string
	var retry <-chan time.Time
	apply := func() error {
		set, pid := s.settings(), s.pid()
		if !set.Equalizer.On || set.Exclusive || pid == 0 {
			if attached == 0 {
				return nil
			}
			attached = 0
			s.shaped(false)
			return filter.Detach()
		}
		if filter == nil {
			f, err := s.open()
			if err != nil {
				return err
			}
			if err := errors.Join(f.Set(set.Equalizer), f.Target(set.OutputDeviceID)); err != nil {
				return errors.Join(err, f.Close())
			}
			filter, curve, device = f, set.Equalizer, set.OutputDeviceID
		}
		if curve != set.Equalizer {
			if err := filter.Set(set.Equalizer); err != nil {
				return err
			}
			curve = set.Equalizer
		}
		if device != set.OutputDeviceID {
			if err := filter.Target(set.OutputDeviceID); err != nil {
				return err
			}
			device = set.OutputDeviceID
		}
		if attached != pid {
			if err := filter.Attach(pid); err != nil {
				return err
			}
			attached = pid
			s.shaped(true)
		}
		return nil
	}
	for {
		var gone <-chan struct{}
		if filter != nil {
			gone = filter.Done()
		}
		select {
		case <-ctx.Done():
			return
		case <-gone:
			// PipeWire restarted. The next change, or the one below, opens a
			// new filter.
			_ = filter.Close()
			filter, attached = nil, 0
			s.shaped(false)
			retry = time.After(retryFilter)
			continue
		case <-retry:
		case _, ok := <-changes:
			if !ok {
				changes = nil
				continue
			}
		case <-s.wake:
		}
		err := apply()
		if errors.Is(err, output.ErrUnsupported) {
			return // Spotify stays as it is on this system
		}
		text := ""
		if err != nil {
			if text = err.Error(); text != warned {
				slog.Warn("equalizer for Spotify", "error", err)
			}
		}
		warned = text
	}
}
