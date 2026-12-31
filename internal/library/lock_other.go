//go:build !unix && !windows

package library

import "os"

// lockFile has no cross-process lock on this system. Opening the same folder
// twice inside one process is still refused (see Open).
func lockFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
}
