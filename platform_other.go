//go:build !linux && !windows

package main

// systemPrefersDark is not needed on macOS: the window backdrop is a system
// material, which already follows the appearance.
func systemPrefersDark() bool { return false }

func micaAvailable() bool { return false }

func positionRestorable() bool { return true }
