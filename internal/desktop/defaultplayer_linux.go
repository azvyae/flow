package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	desktopFile    = "dev.azvya.flow.desktop"
	xdgMimeTimeout = 10 * time.Second
)

// playerTypes are the types in the desktop entry. audio/ogg is left out on
// purpose: Opus files inherit from it, and Flow cannot play those.
var playerTypes = []string{
	"audio/flac", "audio/x-flac",
	"audio/mpeg", "audio/mp3", "audio/x-mp3", "audio/x-mpeg", "audio/x-mpg",
	"audio/mp4", "audio/m4a", "audio/x-m4a",
	"audio/vnd.wave", "audio/wav", "audio/x-wav",
	"audio/x-aiff", "audio/aiff", "audio/x-aifc", "audio/x-aiffc",
	"audio/x-vorbis+ogg", "audio/vorbis", "audio/x-vorbis",
}

// checkedTypes are the names files really have; the others are aliases.
var checkedTypes = []string{
	"audio/x-vorbis+ogg", "audio/flac", "audio/mpeg", "audio/mp4", "audio/vnd.wave", "audio/x-aiff", "audio/x-aifc",
}

// IsDefaultPlayer reports whether the desktop opens every type of file Flow
// plays with Flow.
func IsDefaultPlayer() (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), xdgMimeTimeout)
	defer cancel()
	for _, mime := range checkedTypes {
		handler, err := xdgMime(ctx, "query", "default", mime)
		if err != nil || handler != desktopFile {
			return false, err
		}
	}
	return true, nil
}

// MakeDefaultPlayer lets the desktop open the files Flow plays with Flow. Call
// it only when the user asked for it.
func MakeDefaultPlayer() error {
	if !desktopEntryInstalled() {
		// xdg-mime would accept it and leave the files without a player.
		return errors.New("Flow is not installed in this system's app list. Install its .deb or .rpm package first.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), xdgMimeTimeout)
	defer cancel()
	if _, err := xdgMime(ctx, append([]string{"default", desktopFile}, playerTypes...)...); err != nil {
		return err
	}
	if ok, err := IsDefaultPlayer(); err != nil {
		return err
	} else if !ok {
		return errors.New("The system did not accept Flow as the default. Choose it under Default Apps in the system settings.")
	}
	return nil
}

func desktopEntryInstalled() bool {
	home := os.Getenv("XDG_DATA_HOME")
	if home == "" {
		if user, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(user, ".local", "share")
		}
	}
	system := os.Getenv("XDG_DATA_DIRS")
	if system == "" {
		system = "/usr/local/share:/usr/share"
	}
	for _, dir := range append([]string{home}, filepath.SplitList(system)...) {
		if dir == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "applications", desktopFile)); err == nil {
			return true
		}
	}
	return false
}

func xdgMime(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "xdg-mime", args...).Output()
	if errors.Is(err, exec.ErrNotFound) {
		return "", fmt.Errorf("This needs xdg-mime from the package xdg-utils: %w", err)
	}
	if err != nil {
		return "", fmt.Errorf("xdg-mime %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}
