package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/azvyae/flow/internal/audio"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/spotify"
)

type settingsFile struct {
	core.Settings
	Spotify core.SpotifyConfig `json:"spotify"`
}

// LoadSettings reads the user's settings, using defaults for missing fields or files.
func LoadSettings(path string) (core.Settings, error) {
	file, err := readSettingsFile(path)
	return file.Settings, err
}

// LoadSpotifyConfig reads the user's Soloist configuration from the settings file.
func LoadSpotifyConfig(path string) (core.SpotifyConfig, error) {
	file, err := readSettingsFile(path)
	return file.Spotify, err
}

func readSettingsFile(path string) (settingsFile, error) {
	file := settingsFile{Settings: core.Settings{Appearance: "auto", ResumeOnStart: true, CloseToTray: true}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return file, fmt.Errorf("read settings: %w", err)
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return settingsFile{}, fmt.Errorf("decode settings: %w", err)
	}
	if err := validateAppearance(file.Appearance); err != nil {
		return settingsFile{}, err
	}
	return file, nil
}

func validateAppearance(appearance string) error {
	switch appearance {
	case "auto", "light", "dark":
		return nil
	default:
		return fmt.Errorf("unknown appearance %q", appearance)
	}
}

// SettingsService coordinates settings on disk and in the playback engines.
type SettingsService struct {
	path   string
	local  *audio.Player
	remote *spotify.Service
	emit   func(string, any)

	writeMu sync.Mutex
	mu      sync.RWMutex
	current core.Settings
	changed func()
}

// OnChange registers a function that is called after every change. It must not
// wait.
func (s *SettingsService) OnChange(fn func()) {
	s.mu.Lock()
	s.changed = fn
	s.mu.Unlock()
}

// NewSettingsService applies initial Soloist options. The local player should
// be constructed with the initial output device and exclusive mode.
func NewSettingsService(path string, initial core.Settings, local *audio.Player, remote *spotify.Service, emit func(string, any)) *SettingsService {
	s := &SettingsService{path: path, local: local, remote: remote, emit: emit, current: initial}
	s.applySpotifyOptions(initial)
	return s
}

// Get returns the currently committed settings.
func (s *SettingsService) Get() core.Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// Update validates, applies and persists the requested settings.
func (s *SettingsService) Update(next core.Settings) (core.Settings, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	current, err := s.update(next)
	return current, plain(err)
}

func (s *SettingsService) setOutputDevice(id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	next := s.Get()
	next.OutputDeviceID = id
	_, err := s.update(next)
	return err
}

func (s *SettingsService) update(next core.Settings) (core.Settings, error) {
	before := s.Get()
	if err := validateAppearance(next.Appearance); err != nil {
		return before, err
	}
	next.CrossfadeSeconds = min(max(next.CrossfadeSeconds, 0), core.MaxCrossfade)
	for i, gain := range next.Equalizer.Gains {
		if math.IsNaN(gain) {
			gain = 0
		}
		next.Equalizer.Gains[i] = min(max(gain, -core.MaxEqualizerGain), core.MaxEqualizerGain)
	}
	if before == next {
		return before, nil
	}
	file, err := readSettingsFile(s.path)
	if err != nil {
		return before, err
	}
	file.Settings = next
	if err := s.applyLocal(before, next); err != nil {
		return before, err
	}
	if err := writeSettingsFile(s.path, file); err != nil {
		return before, errors.Join(err, s.restoreLocal(before, next))
	}
	if before.OutputDeviceID != next.OutputDeviceID || spotifyExclusive(before) != spotifyExclusive(next) || before.Normalization != next.Normalization {
		s.applySpotifyOptions(next)
	}
	s.mu.Lock()
	s.current = next
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	if s.emit != nil {
		s.emit(core.EventSettings, next)
	}
	return next, nil
}

func (s *SettingsService) applyLocal(before, next core.Settings) error {
	if s.local == nil {
		return nil
	}
	if before.OutputDeviceID != next.OutputDeviceID {
		if err := s.local.SetDevice(next.OutputDeviceID); err != nil {
			return fmt.Errorf("set output device: %w", err)
		}
	}
	if before.Exclusive != next.Exclusive {
		if err := s.local.SetExclusive(next.Exclusive); err != nil {
			return errors.Join(fmt.Errorf("set exclusive mode: %w", err), s.restoreLocal(before, next))
		}
	}
	if before.Equalizer != next.Equalizer {
		if err := s.local.SetEqualizer(next.Equalizer); err != nil {
			return errors.Join(fmt.Errorf("set the equalizer: %w", err), s.restoreLocal(before, next))
		}
	}
	if before.CrossfadeSeconds != next.CrossfadeSeconds {
		if err := s.local.SetCrossfade(Crossfade(next)); err != nil {
			return errors.Join(fmt.Errorf("set the crossfade: %w", err), s.restoreLocal(before, next))
		}
	}
	return nil
}

// Crossfade is the crossfade as the engine takes it.
func Crossfade(s core.Settings) time.Duration { return time.Duration(s.CrossfadeSeconds) * time.Second }

func (s *SettingsService) restoreLocal(before, next core.Settings) error {
	if s.local == nil {
		return nil
	}
	var err error
	if before.Equalizer != next.Equalizer {
		err = errors.Join(err, s.local.SetEqualizer(before.Equalizer))
	}
	if before.CrossfadeSeconds != next.CrossfadeSeconds {
		err = errors.Join(err, s.local.SetCrossfade(Crossfade(before)))
	}
	if before.Exclusive != next.Exclusive {
		if restoreErr := s.local.SetExclusive(before.Exclusive); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore exclusive mode: %w", restoreErr))
		}
	}
	if before.OutputDeviceID != next.OutputDeviceID {
		if restoreErr := s.local.SetDevice(before.OutputDeviceID); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore output device: %w", restoreErr))
		}
	}
	return err
}

// spotifyExclusive reports whether Soloist gets the device for itself. With the
// equalizer on it plays through Flow's filter instead, which nothing can do
// that has the device to itself.
func spotifyExclusive(s core.Settings) bool {
	return s.Exclusive && !(runtime.GOOS == "linux" && s.Equalizer.On)
}

func (s *SettingsService) applySpotifyOptions(next core.Settings) {
	if s.remote != nil {
		// Like local music, Spotify starts at full volume. Soloist's own
		// default of 40 makes it sound weak beside every other player.
		full := 100
		s.remote.SetOptions(spotify.Options{
			InitialVolume: &full,
			AudioDevice:   next.OutputDeviceID,
			Exclusive:     spotifyExclusive(next),
			Normalization: spotify.NormalizationFor(next.Normalization),
		})
	}
}

// SaveSpotify persists the user's client ID, Soloist path and device name.
// SpotifyService controls when the new configuration is applied.
func (s *SettingsService) SaveSpotify(cfg core.SpotifyConfig) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return writeSettingsFile(s.path, settingsFile{Settings: s.Get(), Spotify: cfg})
}

func writeSettingsFile(path string, file settingsFile) error {
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("encode settings: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create settings directory: %w", err)
	}
	temp, err := os.CreateTemp(dir, ".flow-settings-*")
	if err != nil {
		return fmt.Errorf("create settings file: %w", err)
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(append(data, '\n'))
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return fmt.Errorf("replace settings: %w", err)
	}
	return nil
}
