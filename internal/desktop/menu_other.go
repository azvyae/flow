//go:build !darwin || !cgo

package desktop

import "github.com/azvyae/flow/internal/core"

// InstallMenu has no work on this platform.
func InstallMenu(func(string)) {}

// UpdateMenu has no work on this platform.
func UpdateMenu(core.PlaybackState) {}

// MenuFullscreen has no work on this platform.
func MenuFullscreen(bool) {}
