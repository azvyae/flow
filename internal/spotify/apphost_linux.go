package spotify

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// linuxHost starts the Spotify app the way the desktop's menu does: through
// its desktop entry, which the snap, the flatpak and the deb each install,
// or else the "spotify" command.
type linuxHost struct{}

func newAppHost() appHost { return linuxHost{} }

func (linuxHost) found() bool { return len(spotifyCommand(desktopFolders())) > 0 }

func (linuxHost) start() error {
	args := spotifyCommand(desktopFolders())
	if len(args) == 0 {
		return ErrAppNotFound
	}
	// Without an activation token the desktop does not bring the window to
	// the front.
	env := make([]string, 0, len(os.Environ()))
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "XDG_ACTIVATION_TOKEN=") && !strings.HasPrefix(v, "DESKTOP_STARTUP_ID=") {
			env = append(env, v)
		}
	}
	return startDetached(args, env, &syscall.SysProcAttr{Setsid: true})
}

// running is only asked when there is no session bus.
func (linuxHost) running() bool {
	names, _ := filepath.Glob("/proc/[0-9]*/comm")
	for _, name := range names {
		if data, err := os.ReadFile(name); err == nil && strings.TrimSpace(string(data)) == "spotify" {
			return true
		}
	}
	return false
}

func desktopFolders() []string {
	home, _ := os.UserHomeDir()
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	system := os.Getenv("XDG_DATA_DIRS")
	if system == "" {
		system = "/usr/local/share:/usr/share"
	}
	folders := append([]string{data}, filepath.SplitList(system)...)
	return append(folders, "/var/lib/snapd/desktop",
		filepath.Join(home, ".local", "share", "flatpak", "exports", "share"), "/var/lib/flatpak/exports/share")
}

// spotifyCommand returns the command line that opens the app, nil for none.
func spotifyCommand(folders []string) []string {
	for _, folder := range folders {
		for _, name := range []string{"spotify.desktop", "spotify_spotify.desktop", "com.spotify.Client.desktop"} {
			if args := desktopExec(filepath.Join(folder, "applications", name)); args != nil {
				return args
			}
		}
	}
	if path, err := exec.LookPath("spotify"); err == nil {
		return []string{path}
	}
	return nil
}

// desktopExec reads the command of a desktop entry, without the places for
// files and links. It is nil when the entry or its program is missing.
func desktopExec(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	section, line := "", ""
	for s := bufio.NewScanner(f); s.Scan(); {
		text := strings.TrimSpace(s.Text())
		switch {
		case strings.HasPrefix(text, "["):
			section = text
		case section != "[Desktop Entry]":
		case text == "Hidden=true":
			return nil
		case strings.HasPrefix(text, "Exec="):
			line = strings.TrimPrefix(text, "Exec=")
		}
	}
	var args []string
	var word strings.Builder
	quoted, started := false, false
	flush := func() {
		w := word.String()
		// "%U" is a place for links; flatpak wraps it in "@@u" and "@@".
		if started && !(strings.HasPrefix(w, "%") && len(w) == 2) && !strings.HasPrefix(w, "@@") {
			args = append(args, w)
		}
		word.Reset()
		started = false
	}
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '"':
			quoted, started = !quoted, true
		case c == '\\' && quoted && i+1 < len(line):
			i++
			word.WriteByte(line[i])
		case c == ' ' && !quoted:
			flush()
		default:
			word.WriteByte(c)
			started = true
		}
	}
	flush()
	if len(args) == 0 {
		return nil
	}
	program, err := exec.LookPath(args[0])
	if err != nil && !errors.Is(err, exec.ErrDot) {
		return nil
	}
	args[0] = program
	return args
}
