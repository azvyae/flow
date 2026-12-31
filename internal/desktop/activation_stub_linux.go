//go:build !cgo || nowayland

package desktop

import "unsafe"

// WaylandParent returns an empty parent when Wayland support is unavailable.
func WaylandParent(_, _ unsafe.Pointer, _ func()) Parent { return Parent{} }
