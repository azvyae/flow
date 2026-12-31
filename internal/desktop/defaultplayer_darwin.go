//go:build cgo

package desktop

/*
#cgo LDFLAGS: -framework UniformTypeIdentifiers
#include <stdint.h>
int flowIsDefaultPlayer(void);
void flowMakeDefaultPlayer(uintptr_t request);
*/
import "C"

import (
	"errors"
	"runtime/cgo"
)

// IsDefaultPlayer reports whether macOS opens every type of file Flow plays with Flow.
func IsDefaultPlayer() (bool, error) {
	var yes bool
	onMain(func() { yes = C.flowIsDefaultPlayer() != 0 })
	return yes, nil
}

// MakeDefaultPlayer asks macOS to open the files Flow plays with Flow. Call it
// only when the user asked for it; macOS may ask them to confirm.
func MakeDefaultPlayer() error {
	result := make(chan error, 1)
	C.flowMakeDefaultPlayer(C.uintptr_t(cgo.NewHandle(result)))
	return <-result
}

//export flowGoDefaultPlayer
func flowGoDefaultPlayer(request C.uintptr_t, message *C.char) {
	handle := cgo.Handle(request)
	defer handle.Delete()
	var err error
	if message != nil {
		err = errors.New(C.GoString(message))
	}
	handle.Value().(chan error) <- err
}
