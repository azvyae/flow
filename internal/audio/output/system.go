package output

import "sync"

var (
	systemOnce    sync.Once
	systemBackend Backend
	systemErr     error
)

// System returns the backend of the operating system: PipeWire on Linux,
// WASAPI on Windows, Core Audio on macOS. It is created on first use and
// shared by every caller; do not Close it.
func System() (Backend, error) {
	systemOnce.Do(func() { systemBackend, systemErr = newSystem() })
	return systemBackend, systemErr
}
