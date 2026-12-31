//go:build windows

package mediakeys

import (
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The little of WinRT the media controls need, called through COM vtables
// without cgo. Method numbers come from the SDK's IDL files (the order of
// methods in an interface is its vtable order); every WinRT interface starts
// with the three methods of IUnknown and the three of IInspectable, so its
// own methods start at 6.

var (
	combase                    = windows.NewLazySystemDLL("combase.dll")
	procRoInitialize           = combase.NewProc("RoInitialize")
	procRoUninitialize         = combase.NewProc("RoUninitialize")
	procRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	procRoActivateInstance     = combase.NewProc("RoActivateInstance")
	procWindowsCreateString    = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString    = combase.NewProc("WindowsDeleteString")
)

const (
	roInitMultiThreaded = 1
	sOK                 = 0
	sFalse              = 1
	eNoInterface        = 0x80004002
	rpcEChangedMode     = 0x80010106
)

// hresultError is a failed COM call.
type hresultError uint32

func (e hresultError) Error() string { return fmt.Sprintf("HRESULT 0x%08X", uint32(e)) }

// check turns an HRESULT into an error (negative values are failures).
func check(hr uintptr) error {
	if int32(hr) < 0 {
		return hresultError(uint32(hr))
	}
	return nil
}

func guid(id string) windows.GUID {
	b := parseIID(id)
	return guidOf(b)
}

// guidOf lays an interface ID out the way Windows keeps it in memory.
func guidOf(b iid) windows.GUID {
	g := windows.GUID{
		Data1: binary.BigEndian.Uint32(b[0:4]),
		Data2: binary.BigEndian.Uint16(b[4:6]),
		Data3: binary.BigEndian.Uint16(b[6:8]),
	}
	copy(g.Data4[:], b[8:16])
	return g
}

// comObject is a COM interface pointer: memory owned by Windows that starts
// with a pointer to the table of methods.
type comObject struct {
	vtbl *[64]uintptr // longer than any interface used here (the longest has 36 methods)
}

// call invokes method number index with the object as first argument.
//
// The directive below makes the compiler keep everything whose address is
// passed as a uintptr alive, and in one place, until the call returns. Every
// pointer argument must therefore be written as uintptr(unsafe.Pointer(&x))
// directly in the call.
//
//go:uintptrescapes
func (o *comObject) call(index int, args ...uintptr) uintptr {
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, uintptr(unsafe.Pointer(o)))
	all = append(all, args...)
	hr, _, _ := syscall.SyscallN(o.vtbl[index], all...)
	return hr
}

func (o *comObject) release() {
	if o != nil {
		o.call(2) // IUnknown::Release
	}
}

// query asks for another interface of the same object (IUnknown::QueryInterface).
func (o *comObject) query(id string) (*comObject, error) {
	g := guid(id)
	var out *comObject
	if err := check(o.call(0, uintptr(unsafe.Pointer(&g)), uintptr(unsafe.Pointer(&out)))); err != nil {
		return nil, err
	}
	return out, nil
}

// wide64 passes a 64-bit value (an event token, a TimeSpan) by value: one
// machine word on 64-bit Windows, two on 32-bit.
func wide64(v int64) []uintptr {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		return []uintptr{uintptr(v)}
	}
	return []uintptr{uintptr(uint32(v)), uintptr(uint32(v >> 32))}
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// hstring is a WinRT string handle. Zero is the empty string.
type hstring uintptr

func newHString(s string) (hstring, error) {
	s = strings.ReplaceAll(s, "\x00", "")
	if s == "" {
		return 0, nil
	}
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h hstring
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	return h, check(hr)
}

func (h hstring) free() {
	if h != 0 {
		procWindowsDeleteString.Call(uintptr(h))
	}
}

// activationFactory returns the "static" interface id of a runtime class.
func activationFactory(class, id string) (*comObject, error) {
	name, err := newHString(class)
	if err != nil {
		return nil, err
	}
	defer name.free()
	g := guid(id)
	var out *comObject
	hr, _, _ := procRoGetActivationFactory.Call(uintptr(name), uintptr(unsafe.Pointer(&g)), uintptr(unsafe.Pointer(&out)))
	if err := check(hr); err != nil {
		return nil, fmt.Errorf("%s: %w", class, err)
	}
	return out, nil
}

// activate creates an object of a runtime class and returns its interface id.
func activate(class, id string) (*comObject, error) {
	name, err := newHString(class)
	if err != nil {
		return nil, err
	}
	defer name.free()
	var inspectable *comObject
	hr, _, _ := procRoActivateInstance.Call(uintptr(name), uintptr(unsafe.Pointer(&inspectable)))
	if err := check(hr); err != nil {
		return nil, fmt.Errorf("%s: %w", class, err)
	}
	defer inspectable.release()
	return inspectable.query(id)
}

// delegate is a COM object implemented in Go: the event handler Windows
// calls when a media button is pressed. It answers to IUnknown, IAgileObject
// (it may be called from any thread) and its own handler interface, and to
// nothing else: claiming more makes Windows call methods it does not have.
type delegate struct {
	vtbl   *delegateVtbl // must stay the first field: this is the COM object
	refs   atomic.Int32
	id     windows.GUID
	invoke func(args *comObject)
}

type delegateVtbl struct {
	queryInterface, addRef, release, invoke uintptr
}

var (
	delegateTable     *delegateVtbl
	delegateTableOnce sync.Once

	// Windows holds delegates by address only, which the garbage collector
	// does not see; this set keeps them alive until Windows lets go.
	delegatesMu sync.Mutex
	delegates   = map[*delegate]struct{}{}

	guidUnknown     = guid(iidUnknown)
	guidAgileObject = guid(iidAgileObject)
)

// newDelegate makes a handler with one reference, owned by the caller.
func newDelegate(id iid, invoke func(args *comObject)) *delegate {
	delegateTableOnce.Do(func() {
		// Callbacks are a limited resource of the Go runtime and are never
		// freed, so all delegates share these four.
		delegateTable = &delegateVtbl{
			queryInterface: windows.NewCallback(delegateQueryInterface),
			addRef:         windows.NewCallback(delegateAddRef),
			release:        windows.NewCallback(delegateRelease),
			invoke:         windows.NewCallback(delegateInvoke),
		}
	})
	d := &delegate{vtbl: delegateTable, id: guidOf(id), invoke: invoke}
	d.refs.Store(1)
	delegatesMu.Lock()
	delegates[d] = struct{}{}
	delegatesMu.Unlock()
	return d
}

// release drops the caller's reference.
func (d *delegate) release() { delegateRelease(d) }

func delegateQueryInterface(d *delegate, id *windows.GUID, out *unsafe.Pointer) uintptr {
	if out == nil || id == nil {
		return uintptr(0x80004003) // E_POINTER
	}
	if *id == guidUnknown || *id == guidAgileObject || *id == d.id {
		d.refs.Add(1)
		*out = unsafe.Pointer(d)
		return sOK
	}
	*out = nil
	return uintptr(eNoInterface)
}

func delegateAddRef(d *delegate) uintptr {
	return uintptr(d.refs.Add(1))
}

func delegateRelease(d *delegate) uintptr {
	n := d.refs.Add(-1)
	if n == 0 {
		delegatesMu.Lock()
		delete(delegates, d)
		delegatesMu.Unlock()
	}
	return uintptr(n)
}

// delegateInvoke is TypedEventHandler::Invoke(sender, args). Windows calls it
// on one of its own threads.
func delegateInvoke(d *delegate, _ *comObject, args *comObject) uintptr {
	if args != nil {
		d.invoke(args)
	}
	return sOK
}
