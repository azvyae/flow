package output

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	wasapiOLE          = windows.NewLazySystemDLL("ole32.dll")
	wasapiCoInit       = wasapiOLE.NewProc("CoInitializeEx")
	wasapiCoUninit     = wasapiOLE.NewProc("CoUninitialize")
	wasapiCoCreate     = wasapiOLE.NewProc("CoCreateInstance")
	wasapiFree         = wasapiOLE.NewProc("CoTaskMemFree")
	wasapiVariantClear = wasapiOLE.NewProc("PropVariantClear")
)

func wasapiGUID(s string) windows.GUID {
	id, _ := windows.GUIDFromString(s) // all inputs are Windows SDK constants
	return id
}

var (
	wasapiEnumeratorClass = wasapiGUID("{BCDE0395-E52F-467C-8E3D-C4579291692E}")
	wasapiEnumeratorID    = wasapiGUID("{A95664D2-9614-4F35-A746-DE8DB63617E6}")
	wasapiNotificationID  = wasapiGUID("{7991EEC9-7E89-4D85-8390-6C703CEC60C0}")
	wasapiUnknownID       = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	wasapiAudioClientID   = wasapiGUID("{1CB9AD4C-DBFA-4C32-B178-C2F568A703B2}")
	wasapiRenderClientID  = wasapiGUID("{F294ACFC-3146-4483-A7BF-ADDCA7C260E2}")
	wasapiVolumeID        = wasapiGUID("{5CDF2C82-841E-4546-9722-0CF74078229A}")
	wasapiSessionID       = wasapiGUID("{F4B1A599-7266-4319-A8CA-E70ACB11E8CD}")
)

func wasapiApartment() (func(), error) {
	runtime.LockOSThread()
	hr, _, _ := wasapiCoInit.Call(0, 0) // COINIT_MULTITHREADED
	if err := wasapiError("CoInitializeEx", hr); err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	return func() {
		wasapiCoUninit.Call()
		runtime.UnlockOSThread()
	}, nil
}

func wasapiError(op string, hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	return fmt.Errorf("WASAPI %s (0x%08X): %w", op, uint32(hr), syscall.Errno(uint32(hr)))
}

const (
	wasapiNotFound        = 0x80070490
	wasapiInvalidArg      = 0x80070057
	wasapiNotAligned      = 0x88890019
	wasapiUnsupported     = 0x88890008
	wasapiDeviceInUse     = 0x8889000a
	wasapiExclusiveDenied = 0x8889000e
	wasapiAllContexts     = 23 // CLSCTX_ALL
	wasapiRender          = 0  // eRender
	wasapiMultimedia      = 1  // eMultimedia
	wasapiActive          = 1  // DEVICE_STATE_ACTIVE
)

// Explicit vtable indices match the MMDevice and AudioClient SDK interfaces.
// uintptr arguments that refer to Go memory must be passed inline to these
// wrappers so the compiler keeps the objects alive across the syscall.
type wasapiObject struct{ vtable *[32]uintptr }

//go:uintptrescapes
func (o *wasapiObject) call(index int, a ...uintptr) uintptr {
	var args [9]uintptr
	args[0] = uintptr(unsafe.Pointer(o))
	copy(args[1:], a)
	hr, _, _ := syscall.SyscallN(o.vtable[index], args[:len(a)+1]...)
	return hr
}

func (o *wasapiObject) release() {
	if o != nil {
		o.call(2) // IUnknown::Release
	}
}

func wasapiNewEnumerator() (*wasapiObject, error) {
	var o *wasapiObject
	hr, _, _ := wasapiCoCreate.Call(uintptr(unsafe.Pointer(&wasapiEnumeratorClass)), 0, wasapiAllContexts,
		uintptr(unsafe.Pointer(&wasapiEnumeratorID)), uintptr(unsafe.Pointer(&o)))
	if err := wasapiError("create device enumerator", hr); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoAudioSystem, err)
	}
	return o, nil
}

func wasapiEndpoint(enum *wasapiObject, id string) (*wasapiObject, error) {
	var device *wasapiObject
	var hr uintptr
	if id == "" {
		hr = enum.call(4, wasapiRender, wasapiMultimedia, uintptr(unsafe.Pointer(&device))) // GetDefaultAudioEndpoint
	} else {
		wideID, err := windows.UTF16PtrFromString(id)
		if err != nil {
			return nil, fmt.Errorf("%w: %q: %w", ErrDeviceNotFound, id, err)
		}
		hr = enum.call(5, uintptr(unsafe.Pointer(wideID)), uintptr(unsafe.Pointer(&device))) // GetDevice
	}
	if err := wasapiError("get render endpoint", hr); err != nil {
		// GetDevice calls an ID it cannot parse an invalid argument.
		if uint32(hr) == wasapiNotFound || id != "" && uint32(hr) == wasapiInvalidArg {
			return nil, fmt.Errorf("%w: %w", ErrDeviceNotFound, err)
		}
		return nil, err
	}
	return device, nil
}

func wasapiEndpointID(device *wasapiObject) (string, error) {
	var id *uint16
	hr := device.call(5, uintptr(unsafe.Pointer(&id))) // IMMDevice::GetId
	if err := wasapiError("get endpoint ID", hr); err != nil {
		return "", err
	}
	defer wasapiFree.Call(uintptr(unsafe.Pointer(id)))
	return windows.UTF16PtrToString(id), nil
}

func wasapiActivate(device *wasapiObject) (*wasapiObject, error) {
	var client *wasapiObject
	hr := device.call(3, uintptr(unsafe.Pointer(&wasapiAudioClientID)), wasapiAllContexts, 0,
		uintptr(unsafe.Pointer(&client))) // IMMDevice::Activate
	return client, wasapiError("activate audio client", hr)
}

// wasapiHardwareVolume returns the endpoint's volume control if the device
// itself implements it, which makes it act on exclusive streams too. Windows'
// software volume does not, so there is nothing to return for it.
func wasapiHardwareVolume(device *wasapiObject) (*wasapiObject, error) {
	var volume *wasapiObject
	hr := device.call(3, uintptr(unsafe.Pointer(&wasapiVolumeID)), wasapiAllContexts, 0, uintptr(unsafe.Pointer(&volume)))
	if err := wasapiError("activate endpoint volume", hr); err != nil {
		return nil, err
	}
	var support uint32
	hr = volume.call(19, uintptr(unsafe.Pointer(&support))) // IAudioEndpointVolume::QueryHardwareSupport
	err := wasapiError("query hardware volume", hr)
	if err != nil || support&3 == 0 { // ENDPOINT_HARDWARE_SUPPORT_VOLUME | _MUTE
		volume.release()
		return nil, err
	}
	return volume, nil
}

// wasapiUnity reports whether a hardware volume leaves samples alone.
func wasapiUnity(volume *wasapiObject) bool {
	if volume == nil {
		return true
	}
	var muted int32
	if int32(volume.call(15, uintptr(unsafe.Pointer(&muted)))) < 0 || muted != 0 { // GetMute
		return false
	}
	var channels uint32
	if int32(volume.call(5, uintptr(unsafe.Pointer(&channels)))) < 0 { // GetChannelCount
		return false
	}
	for i := uint32(0); i < channels; i++ {
		var level float32
		hr := volume.call(12, uintptr(i), uintptr(unsafe.Pointer(&level))) // GetChannelVolumeLevel, in dB
		if int32(hr) < 0 || level < -0.01 || level > 0.01 {
			return false
		}
	}
	return true
}

func wasapiService(client *wasapiObject, id *windows.GUID) (*wasapiObject, error) {
	var service *wasapiObject
	hr := client.call(14, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&service))) // IAudioClient::GetService
	return service, wasapiError("get audio client service", hr)
}

type wasapiKey struct {
	format windows.GUID
	id     uint32
}

var (
	wasapiFriendlyName = wasapiKey{wasapiGUID("{A45C254E-DF1C-4EFD-8020-67D146A850E0}"), 14}
	wasapiEnumerator   = wasapiKey{wasapiGUID("{A45C254E-DF1C-4EFD-8020-67D146A850E0}"), 24}
	wasapiFormFactor   = wasapiKey{wasapiGUID("{1DA5D803-D492-4EDD-8C23-E0C0FFEE7F0E}"), 0}
	wasapiDeviceFormat = wasapiKey{wasapiGUID("{F19F064D-082C-4E27-BC73-6882A1BB8E4C}"), 0}
)

// PROPVARIANT's union can contain a BLOB (a count and a native pointer).
// This representation has the right union size and alignment on 32/64-bit.
type wasapiProperty struct {
	kind uint16
	_    [3]uint16
	blob struct {
		size uint32
		data unsafe.Pointer
	}
}

func wasapiGetProperty(store *wasapiObject, key *wasapiKey, value *wasapiProperty) bool {
	return int32(store.call(5, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(value)))) >= 0
}

func (v *wasapiProperty) clear() {
	wasapiVariantClear.Call(uintptr(unsafe.Pointer(v)))
}

func wasapiPropertyString(store *wasapiObject, key *wasapiKey) string {
	var v wasapiProperty
	if !wasapiGetProperty(store, key, &v) {
		return ""
	}
	defer v.clear()
	if v.kind != 31 { // VT_LPWSTR overlays the start of the union
		return ""
	}
	return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&v.blob)))
}
