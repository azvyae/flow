//go:build cgo

package desktop

/*
#include <stdint.h>
#include <stdlib.h>
void flowOpenURL(uintptr_t request, const char *address);
*/
import "C"

import (
	"context"
	"errors"
	"runtime/cgo"
	"unsafe"
)

// OpenURL activates the default macOS browser for a validated web link.
func OpenURL(ctx context.Context, _ Parent, address string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	result := make(chan error, 1)
	request := cgo.NewHandle(result)
	link := C.CString(address)
	C.flowOpenURL(C.uintptr_t(request), link)
	C.free(unsafe.Pointer(link))
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

//export flowGoOpenURL
func flowGoOpenURL(request C.uintptr_t, message *C.char) {
	handle := cgo.Handle(request)
	defer handle.Delete()
	var err error
	if message != nil {
		err = errors.New(C.GoString(message))
	}
	handle.Value().(chan error) <- err
}
