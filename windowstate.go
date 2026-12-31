package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Wails 3.2 does not remember window geometry, so the shell does: the size,
// the position where the system lets a program choose one, and whether the
// window was maximised.

// maxWindowSide rejects sizes no screen has, such as a corrupted file's.
const maxWindowSide = 16384

// captureDelay lets a resize or move settle before the geometry is read, so
// that a drag costs one read and one small write, not hundreds.
const captureDelay = 400 * time.Millisecond

// windowGeometry is what is stored between runs, in window.json.
type windowGeometry struct {
	Width       int  `json:"width"`
	Height      int  `json:"height"`
	X           int  `json:"x"`
	Y           int  `json:"y"`
	HasPosition bool `json:"hasPosition"`
	Maximised   bool `json:"maximised"`
}

// windowState keeps windowGeometry current while Swara runs.
type windowState struct {
	windowGeometry

	path   string
	logger *slog.Logger

	mu      sync.Mutex
	pending *time.Timer
}

// windowStatePath is <user config dir>/swara/window.json.
func windowStatePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find the configuration folder: %w", err)
	}
	return filepath.Join(dir, "swara", "window.json"), nil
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
	return sanitiseGeometry(geometry, positionRestorable())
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

// track follows the window and stores its geometry when it changes.
func (s *windowState) track(window *application.WebviewWindow) {
	if s.path == "" {
		return
	}
	later := func(*application.WindowEvent) { s.captureSoon(window) }
	for _, event := range []events.WindowEventType{
		events.Common.WindowDidResize,
		events.Common.WindowDidMove,
		events.Common.WindowMaximise,
		events.Common.WindowUnMaximise,
	} {
		window.OnWindowEvent(event, later)
	}

	// A hook runs before the window is destroyed, while it can still be asked.
	window.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		s.capture(window)
	})

	// A position stored for a screen that has since been unplugged would open
	// the window where nobody can reach it.
	var once sync.Once
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		once.Do(func() { s.bringOnScreen(window) })
	})
}

func (s *windowState) captureSoon(window *application.WebviewWindow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil {
		s.pending.Reset(captureDelay)
		return
	}
	s.pending = time.AfterFunc(captureDelay, func() {
		s.mu.Lock()
		s.pending = nil
		s.mu.Unlock()
		s.capture(window)
	})
}

// capture reads the geometry from the window and writes it if it changed.
func (s *windowState) capture(window *application.WebviewWindow) {
	if window.IsMinimised() || window.IsFullscreen() {
		return
	}
	maximised := window.IsMaximised()
	width, height := window.Size()
	x, y := window.Position()

	s.mu.Lock()
	next := s.windowGeometry
	next.Maximised = maximised
	// A maximised window keeps the size and place it returns to.
	if !maximised && width >= minWidth && height >= minHeight {
		next.Width, next.Height = width, height
		next.HasPosition = positionRestorable()
		if next.HasPosition {
			next.X, next.Y = x, y
		}
	}
	changed := next != s.windowGeometry
	s.windowGeometry = next
	s.mu.Unlock()

	if !changed {
		return
	}
	if err := writeGeometry(s.path, next); err != nil {
		s.logger.Warn("store window geometry", "error", err)
	}
}

// bringOnScreen centres the window if no screen shows a usable part of it.
func (s *windowState) bringOnScreen(window *application.WebviewWindow) {
	s.mu.Lock()
	restored := s.HasPosition
	s.mu.Unlock()
	if !restored {
		return
	}
	screens := application.Get().Screen.GetAll()
	if len(screens) == 0 {
		return
	}
	bounds := window.Bounds()
	for _, screen := range screens {
		if visibleEnough(bounds, screen.Bounds) {
			return
		}
	}
	s.logger.Info("stored window position is off screen, centring")
	window.Center()
}

// visibleEnough reports whether enough of the window is on the screen to
// grab it: a strip of its top edge, where the drag region is.
func visibleEnough(window, screen application.Rect) bool {
	const grab = 80
	top := application.Rect{X: window.X, Y: window.Y, Width: window.Width, Height: grab}
	shown := top.Intersect(screen)
	return shown.Width >= grab && shown.Height >= grab/2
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
