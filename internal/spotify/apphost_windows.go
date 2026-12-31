package spotify

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsHost struct{}

func newAppHost() appHost { return windowsHost{} }

// spotifyExe finds the program of the classic installer, or the alias the
// Microsoft Store app puts on the path.
func spotifyExe() string {
	for _, path := range []string{
		filepath.Join(os.Getenv("APPDATA"), "Spotify", "Spotify.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WindowsApps", "Spotify.exe"),
	} {
		// Lstat: the alias is a link that cannot be followed.
		if _, err := os.Lstat(path); err == nil && filepath.IsAbs(path) {
			return path
		}
	}
	return ""
}

func (windowsHost) found() bool {
	if spotifyExe() != "" {
		return true
	}
	packages, _ := filepath.Glob(filepath.Join(os.Getenv("LOCALAPPDATA"), "Packages", "SpotifyAB.SpotifyMusic_*"))
	return len(packages) > 0
}

func (windowsHost) running() bool {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snapshot)
	var own uint32
	_ = windows.ProcessIdToSessionId(uint32(os.Getpid()), &own)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "Spotify.exe") {
			continue
		}
		// Another user signed in to this computer may run it too.
		var session uint32
		if windows.ProcessIdToSessionId(entry.ProcessID, &session) != nil || session == own {
			return true
		}
	}
	return false
}

// start opens the app minimised, or through its link when the program itself
// cannot be started.
func (windowsHost) start() error {
	if exe := spotifyExe(); exe != "" {
		// The switch Spotify itself uses when it starts with Windows.
		if startDetached([]string{exe, "--minimized"}, nil, nil) == nil {
			return nil
		}
	}
	link, err := windows.UTF16PtrFromString("spotify:")
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, nil, link, nil, nil, windows.SW_SHOWMINNOACTIVE); err != nil {
		return fmt.Errorf("spotify: start the Spotify app: %w", err)
	}
	return nil
}
