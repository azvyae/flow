//go:build !linux && !darwin && !windows

package spotify

type noHost struct{}

func newAppHost() appHost { return noHost{} }

func (noHost) found() bool   { return false }
func (noHost) running() bool { return false }
func (noHost) start() error  { return ErrAppNotFound }
