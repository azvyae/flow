package desktop

import (
	"context"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
)

var (
	fileDialogClass = ole.NewGUID("{DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7}")
	fileDialogIID   = ole.NewGUID("{D57C7288-D4AD-4768-BE02-9D969532D960}")
	ole32           = windows.NewLazySystemDLL("ole32.dll")
	coInitializeEx  = ole32.NewProc("CoInitializeEx")
)

const (
	coinitApartmentThreaded = 0x2
	fosNoChangeDir          = 0x8
	fosPickFolders          = 0x20
	fosForceFilesystem      = 0x40
	fosPathMustExist        = 0x800
	fosFileMustExist        = 0x1000
	hresultCancelled        = 0x800704C7
	sigdnFilesystemPath     = 0x80058000

	modalWindowShow      = 3
	fileDialogOptions    = 9
	fileDialogSetTitle   = 17
	fileDialogGetResult  = 20
	shellItemDisplayName = 5
)

// PickPath runs an IFileOpenDialog on the caller's worker goroutine, in its
// own COM apartment so the Gio event loop can continue.
func PickPath(ctx context.Context, parent Parent, folder bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := coInitializeEx.Call(0, coinitApartmentThreaded)
	if err := pickerHRESULT("initialize picker COM apartment", hr); err != nil {
		return "", err
	}
	defer ole.CoUninitialize()
	dialog, err := ole.CreateInstance(fileDialogClass, fileDialogIID)
	if err != nil {
		return "", fmt.Errorf("create file picker: %w", err)
	}
	defer dialog.Release()
	vtable := (*[27]uintptr)(unsafe.Pointer(dialog.RawVTable))
	flags := uintptr(fosNoChangeDir | fosForceFilesystem | fosPathMustExist | fosFileMustExist)
	if folder {
		flags |= fosPickFolders
	}
	hr, _, _ = syscall.SyscallN(vtable[fileDialogOptions], uintptr(unsafe.Pointer(dialog)), flags)
	if err := pickerHRESULT("set file picker options", hr); err != nil {
		return "", err
	}
	title, err := windows.UTF16PtrFromString(pickerTitle(folder))
	if err != nil {
		return "", err
	}
	hr, _, _ = syscall.SyscallN(vtable[fileDialogSetTitle], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(title)))
	if err := pickerHRESULT("set file picker title", hr); err != nil {
		return "", err
	}
	hr, _, _ = syscall.SyscallN(vtable[modalWindowShow], uintptr(unsafe.Pointer(dialog)), parent.Handle)
	if uint32(hr) == hresultCancelled {
		return "", nil
	}
	if err := pickerHRESULT("show file picker", hr); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var item *ole.IUnknown
	hr, _, _ = syscall.SyscallN(vtable[fileDialogGetResult], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item)))
	if err := pickerHRESULT("read file picker selection", hr); err != nil {
		return "", err
	}
	defer item.Release()
	var name *uint16
	shellVtable := (*[8]uintptr)(unsafe.Pointer(item.RawVTable))
	hr, _, _ = syscall.SyscallN(shellVtable[shellItemDisplayName], uintptr(unsafe.Pointer(item)), sigdnFilesystemPath, uintptr(unsafe.Pointer(&name)))
	if err := pickerHRESULT("read selected path", hr); err != nil {
		return "", err
	}
	defer ole.CoTaskMemFree(uintptr(unsafe.Pointer(name)))
	return windows.UTF16PtrToString(name), nil
}

func pickerHRESULT(operation string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s: %w", operation, ole.NewError(hr))
	}
	return nil
}

// OpenURL opens a validated web link with the default Windows browser.
func OpenURL(address string) error {
	link, err := windows.UTF16PtrFromString(address)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, link, nil, nil, windows.SW_SHOWNORMAL)
}
