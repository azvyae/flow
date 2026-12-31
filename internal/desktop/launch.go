package desktop

import (
	"log/slog"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

// What one start of Flow may hand to another. Both ends keep to it.
const (
	maxLaunchFiles = 10_000
	maxLaunchBytes = 1 << 20
	maxTokenBytes  = 512
)

// Launch is what a start of Flow asks for. A second start hands it to the
// instance that is already running.
type Launch struct {
	Files []string // absolute paths of audio files and folders
	Token string   // lets the window come forward on Wayland, "" = none
}

// NewLaunch reads the command line: paths and file:// URLs. Options are ignored.
func NewLaunch(args []string) Launch {
	launch := Launch{Token: launchToken()}
	size, options := 0, true
	for _, arg := range args {
		if options && strings.HasPrefix(arg, "-") {
			options = arg != "--"
			continue
		}
		path, ok := launchPath(arg)
		if !ok {
			slog.Warn("command line argument ignored", "argument", arg)
			continue
		}
		size += len(path) + 1
		if len(launch.Files) == maxLaunchFiles || size > maxLaunchBytes {
			slog.Warn("too many files on the command line, the rest is ignored", "opened", len(launch.Files))
			break
		}
		launch.Files = append(launch.Files, path)
	}
	return launch
}

func launchPath(arg string) (string, bool) {
	if len(arg) >= 5 && strings.EqualFold(arg[:5], "file:") {
		u, err := url.Parse(arg)
		if err != nil {
			return "", false
		}
		return FilePath(u)
	}
	if arg == "" {
		return "", false
	}
	path, err := filepath.Abs(arg)
	return path, err == nil && validPath(path)
}

// FilePath returns the local path a file URL names.
func FilePath(u *url.URL) (string, bool) {
	if !strings.EqualFold(u.Scheme, "file") || u.Path == "" {
		return "", false
	}
	path := u.Path
	remote := u.Host != "" && !strings.EqualFold(u.Host, "localhost")
	if runtime.GOOS == "windows" {
		if remote {
			path = "//" + u.Host + path
		} else if len(path) > 2 && path[2] == ':' {
			path = path[1:]
		}
	} else if remote {
		return "", false
	}
	path = filepath.Clean(filepath.FromSlash(path))
	return path, validPath(path)
}

func validPath(path string) bool {
	return filepath.IsAbs(path) && !strings.ContainsRune(path, 0)
}

// valid checks what another process sent.
func (l Launch) valid() bool {
	if len(l.Files) > maxLaunchFiles || !validToken(l.Token) {
		return false
	}
	size := 0
	for _, path := range l.Files {
		size += len(path) + 1
		if size > maxLaunchBytes || !validPath(path) {
			return false
		}
	}
	return true
}

func validToken(token string) bool {
	return len(token) <= maxTokenBytes && !strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' })
}
