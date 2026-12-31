package spotify

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const spotifyBundle = "com.spotify.client"

type darwinHost struct{}

func newAppHost() appHost { return darwinHost{} }

func (darwinHost) found() bool {
	home, _ := os.UserHomeDir()
	for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
		if info, err := os.Stat(filepath.Join(dir, "Spotify.app")); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

func (darwinHost) running() bool {
	list, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return false
	}
	for i := range list {
		if unix.ByteSliceToString(list[i].Proc.P_comm[:]) == "Spotify" {
			return true
		}
	}
	return false
}

// start opens the app behind the other windows (-g) and hidden (-j).
func (darwinHost) start() error {
	return startDetached([]string{"/usr/bin/open", "-g", "-j", "-b", spotifyBundle}, nil, nil)
}
