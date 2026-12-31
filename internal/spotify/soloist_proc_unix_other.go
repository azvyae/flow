//go:build unix && !linux

package spotify

import "syscall"

// setParentDeathSignal does nothing here: macOS and the BSDs have no
// equivalent of Linux's parent death signal. Soloist is stopped by Close;
// if Swara is killed outright, the user's Soloist keeps running until it is
// stopped or Swara starts again and finds its data directory in use.
func setParentDeathSignal(*syscall.SysProcAttr) {}

func lockChildThread() (unlock func()) { return func() {} }
