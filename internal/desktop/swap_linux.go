//go:build linux && cgo

package desktop

// See swap_linux.c.

// #cgo LDFLAGS: -lEGL -ldl
import "C"
