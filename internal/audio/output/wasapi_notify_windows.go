package output

import (
	"math/bits"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IMMNotificationClient methods run on COM threads and must not block or
// call the device enumerator. All work is coalesced on the backend thread.
type wasapiNotification struct {
	vtbl    *wasapiNotifyTable
	refs    atomic.Int32
	changed chan struct{}
}

type wasapiNotifyTable struct {
	query, addRef, release                      uintptr
	state, added, removed, defaultChanged, prop uintptr
}

var (
	wasapiNotifyOnce sync.Once
	wasapiNotifyVT   wasapiNotifyTable
	wasapiNotifyPins sync.Map // native COM references are invisible to the Go collector
)

func newWasapiNotification(ch chan struct{}) *wasapiNotification {
	wasapiNotifyOnce.Do(func() {
		wasapiNotifyVT = wasapiNotifyTable{
			query: windows.NewCallback(wasapiNotifyQuery), addRef: windows.NewCallback(wasapiNotifyAddRef),
			release: windows.NewCallback(wasapiNotifyRelease), state: windows.NewCallback(wasapiNotifyState),
			added: windows.NewCallback(wasapiNotifyEndpoint), removed: windows.NewCallback(wasapiNotifyEndpoint),
			defaultChanged: windows.NewCallback(wasapiNotifyDefault),
		}
		// PROPERTYKEY is a 20-byte by-value argument. On 32-bit Windows
		// it occupies five stack slots. On 64-bit it is passed indirectly.
		if bits.UintSize == 32 {
			wasapiNotifyVT.prop = windows.NewCallback(wasapiNotifyProperty32)
		} else {
			wasapiNotifyVT.prop = windows.NewCallback(wasapiNotifyProperty64)
		}
	})
	n := &wasapiNotification{vtbl: &wasapiNotifyVT, changed: ch}
	n.refs.Store(1)
	wasapiNotifyPins.Store(n, struct{}{})
	return n
}

func wasapiNotifyQuery(n *wasapiNotification, id *windows.GUID, result *unsafe.Pointer) uintptr {
	if result == nil || id == nil {
		return 0x80004003 // E_POINTER
	}
	*result = nil
	if *id != wasapiUnknownID && *id != wasapiNotificationID {
		return 0x80004002 // E_NOINTERFACE
	}
	wasapiNotifyAddRef(n)
	*result = unsafe.Pointer(n)
	return 0
}

func wasapiNotifyAddRef(n *wasapiNotification) uintptr { return uintptr(n.refs.Add(1)) }

func wasapiNotifyRelease(n *wasapiNotification) uintptr {
	refs := n.refs.Add(-1)
	if refs == 0 {
		wasapiNotifyPins.Delete(n)
	}
	return uintptr(refs)
}

func wasapiNotifyEndpoint(n *wasapiNotification, _ *uint16) uintptr {
	wasapiSignal(n.changed)
	return 0
}

func wasapiNotifyState(n *wasapiNotification, _ *uint16, _ uint32) uintptr {
	wasapiSignal(n.changed)
	return 0
}

func wasapiNotifyDefault(n *wasapiNotification, flow, role uint32, _ *uint16) uintptr {
	if flow == wasapiRender && role == wasapiMultimedia {
		wasapiSignal(n.changed)
	}
	return 0
}

func wasapiNotifyProperty32(n *wasapiNotification, _ *uint16, _, _, _, _, _ uintptr) uintptr {
	wasapiSignal(n.changed)
	return 0
}

func wasapiNotifyProperty64(n *wasapiNotification, _ *uint16, _ uintptr) uintptr {
	wasapiSignal(n.changed)
	return 0
}
