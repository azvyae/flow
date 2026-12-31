//go:build windows

package main

import "github.com/wailsapp/wails/v3/pkg/w32"

func systemPrefersDark() bool { return w32.IsCurrentlyDarkMode() }

// micaAvailable is true from Windows 11 22H2 (build 22621), the first build
// with the system backdrop API that Wails uses.
func micaAvailable() bool { return w32.SupportsBackdropTypes() }

func positionRestorable() bool { return true }
