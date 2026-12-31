//go:build !(linux && cgo)

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// keepTitle is only needed on Linux: Windows and macOS take the title from the
// window options.
func keepTitle(*application.WebviewWindow, string) {}
