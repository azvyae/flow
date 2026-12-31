package desktop

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// playerExtensions are the files the installer registers Flow for. The ProgID
// of ".flac" is "Flow.flac", and so on.
var playerExtensions = []string{".flac", ".mp3", ".m4a", ".wav", ".aiff", ".aif", ".aifc", ".ogg"}

var assocQueryString = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")

// IsDefaultPlayer reports whether Windows opens every type of file Flow plays with Flow.
func IsDefaultPlayer() (bool, error) {
	for _, extension := range playerExtensions {
		name, err := windows.UTF16PtrFromString(extension)
		if err != nil {
			return false, err
		}
		const progID = 20 // ASSOCSTR_PROGID
		var value [256]uint16
		size := uint32(len(value))
		// It fails for a type without any default.
		result, _, _ := assocQueryString.Call(0, progID, uintptr(unsafe.Pointer(name)), 0,
			uintptr(unsafe.Pointer(&value[0])), uintptr(unsafe.Pointer(&size)))
		if result != 0 || windows.UTF16ToString(value[:]) != "Flow"+extension {
			return false, nil
		}
	}
	return true, nil
}

// MakeDefaultPlayer opens Flow's page in Settings > Default apps. Windows lets
// only the user change a default.
func MakeDefaultPlayer() error {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\RegisteredApplications`, registry.QUERY_VALUE)
	if err == nil {
		_, _, err = key.GetStringValue("Flow")
		key.Close()
	}
	if err != nil {
		return fmt.Errorf("Flow is not registered with Windows. Run its installer again: %w", err)
	}
	page, err := windows.UTF16PtrFromString("ms-settings:defaultapps?registeredAppUser=Flow")
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, nil, page, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("open the default apps settings: %w", err)
	}
	return nil
}
