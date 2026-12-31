package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	gio "gioui.org/app"
	"gioui.org/unit"
)

// maxWindowSide rejects sizes no screen has, such as a corrupted file's.
const maxWindowSide = 16384

// windowGeometry is what is stored between runs, in window.json.
type windowGeometry struct {
	Width       int  `json:"width"`
	Height      int  `json:"height"`
	X           int  `json:"x"`
	Y           int  `json:"y"`
	HasPosition bool `json:"hasPosition"`
	Maximised   bool `json:"maximised"`
}

// windowState keeps windowGeometry current while Flow runs.
type windowState struct {
	windowGeometry

	path   string
	logger *slog.Logger

	saved windowGeometry
}

// windowStatePath is <user config dir>/flow/window.json.
func windowStatePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find the configuration folder: %w", err)
	}
	return filepath.Join(dir, "flow", "window.json"), nil
}

// loadWindowState returns the stored geometry, or the default size centred
// when there is none or it cannot be used.
func loadWindowState(logger *slog.Logger) *windowState {
	state := &windowState{logger: logger}
	path, err := windowStatePath()
	if err != nil {
		logger.Warn("window geometry will not be remembered", "error", err)
	}
	state.path = path
	state.windowGeometry = readGeometry(path, logger)
	state.saved = state.windowGeometry
	return state
}

func defaultGeometry() windowGeometry {
	return windowGeometry{Width: defaultWidth, Height: defaultHeight}
}

func readGeometry(path string, logger *slog.Logger) windowGeometry {
	if path == "" {
		return defaultGeometry()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("read window geometry", "path", path, "error", err)
		}
		return defaultGeometry()
	}
	var geometry windowGeometry
	if err := json.Unmarshal(data, &geometry); err != nil {
		logger.Warn("parse window geometry", "path", path, "error", err)
		return defaultGeometry()
	}
	return sanitiseGeometry(geometry, false)
}

// sanitiseGeometry makes stored values safe to open a window with.
func sanitiseGeometry(geometry windowGeometry, positionRestorable bool) windowGeometry {
	if geometry.Width < minWidth || geometry.Height < minHeight ||
		geometry.Width > maxWindowSide || geometry.Height > maxWindowSide {
		geometry.Width, geometry.Height = defaultWidth, defaultHeight
		geometry.Maximised = false
	}
	if !positionRestorable {
		geometry.HasPosition = false
	}
	if !geometry.HasPosition {
		geometry.X, geometry.Y = 0, 0
	}
	return geometry
}

// capture remembers the windowed size independently of the current mode.
func (s *windowState) capture(mode gio.WindowMode, width, height int, metric unit.Metric) {
	if mode != gio.Windowed && mode != gio.Maximized {
		return
	}
	s.Maximised = mode == gio.Maximized
	if s.Maximised {
		return
	}
	width, height = int(metric.PxToDp(width)+0.5), int(metric.PxToDp(height)+0.5)
	if width >= minWidth && height >= minHeight {
		s.Width, s.Height = width, height
	}
}

func (s *windowState) save() {
	if s.path == "" || s.windowGeometry == s.saved {
		return
	}
	if err := writeGeometry(s.path, s.windowGeometry); err != nil {
		s.logger.Warn("store window geometry", "error", err)
		return
	}
	s.saved = s.windowGeometry
}

func writeGeometry(path string, geometry windowGeometry) error {
	data, err := json.Marshal(geometry)
	if err != nil {
		return fmt.Errorf("encode window geometry: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create the configuration folder: %w", err)
	}
	// Written beside the target and renamed, so a crash never leaves half a file.
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return fmt.Errorf("write window geometry: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("replace window geometry: %w", err)
	}
	return nil
}
