//go:build !(linux && cgo) && !windows && !(darwin && cgo)

package output

// newSystem covers builds without a native audio backend.
func newSystem() (Backend, error) { return nil, ErrNotSupported }
