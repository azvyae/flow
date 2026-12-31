package app

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const maxSoloistSize = 512 << 20 // unpacked

// FindSoloist looks for the copy of Soloist the user downloaded from Spotify
// and returns its executable. An archive is unpacked into Flow's own folder.
// It returns "" when there is none. Flow never downloads Soloist itself.
func (s *SpotifyService) FindSoloist() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return findSoloist(downloadsFolder(home), filepath.Join(config, "flow", "soloist"))
}

// downloadsFolder reads the localised folder on Linux; elsewhere the name on
// disk is always Downloads.
func downloadsFolder(home string) string {
	data, _ := os.ReadFile(filepath.Join(home, ".config", "user-dirs.dirs"))
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "XDG_DOWNLOAD_DIR="); ok {
			return strings.Replace(strings.Trim(v, `"`), "$HOME", home, 1)
		}
	}
	return filepath.Join(home, "Downloads")
}

func soloistName() string {
	if runtime.GOOS == "windows" {
		return "soloist.exe"
	}
	return "soloist"
}

func findSoloist(downloads, own string) (string, error) {
	entries, err := os.ReadDir(downloads)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var newest fs.FileInfo
	for _, e := range entries {
		if !strings.HasPrefix(strings.ToLower(e.Name()), "soloist") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(downloads, e.Name())
		if !isSoloistArchive(path) && executableIn(path) == "" {
			continue
		}
		if newest == nil || info.ModTime().After(newest.ModTime()) {
			newest = info
		}
	}
	if newest == nil {
		return "", nil
	}
	path := filepath.Join(downloads, newest.Name())
	if found := executableIn(path); found != "" {
		return found, nil
	}
	// The archive was unpacked before.
	if have := executableIn(own); have != "" {
		if info, err := os.Stat(own); err == nil && !newest.ModTime().After(info.ModTime()) {
			return have, nil
		}
	}
	return installSoloist(path, own)
}

func isSoloistArchive(path string) bool {
	name := strings.ToLower(path)
	return strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tgz") || strings.HasSuffix(name, ".zip")
}

// installSoloist unpacks a downloaded archive into Flow's own folder. It does
// so beside the old copy and swaps, so a broken archive harms nothing.
func installSoloist(archive, own string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(own), 0o700); err != nil {
		return "", err
	}
	next, err := os.MkdirTemp(filepath.Dir(own), "soloist-new-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(next)
	name := filepath.Base(archive)
	if err := unpack(archive, next); err != nil {
		return "", &userError{name + " could not be unpacked. Download it from Spotify again.", err}
	}
	if executableIn(next) == "" {
		return "", &userError{name + " does not contain Soloist for this system.", nil}
	}
	if err := os.RemoveAll(own); err != nil {
		return "", err
	}
	if err := os.Rename(next, own); err != nil {
		return "", err
	}
	return executableIn(own), nil
}

// executableIn finds Soloist at path, in it, or one folder down.
func executableIn(path string) string {
	name := soloistName()
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if !info.IsDir() {
		if strings.EqualFold(info.Name(), name) && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0) {
			return path
		}
		return ""
	}
	for _, pattern := range []string{name, "*/" + name} {
		found, _ := filepath.Glob(filepath.Join(path, pattern))
		for _, f := range found {
			if i, err := os.Stat(f); err == nil && !i.IsDir() && (runtime.GOOS == "windows" || i.Mode()&0o111 != 0) {
				return f
			}
		}
	}
	return ""
}

// unpack writes the regular files of a .tar.gz or .zip under dir. Names that
// lead outside, links and oversized archives are refused.
func unpack(archive, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	left := int64(maxSoloistSize)
	write := func(name string, mode fs.FileMode, r io.Reader) error {
		name = filepath.FromSlash(strings.TrimPrefix(name, "./"))
		if !filepath.IsLocal(name) {
			return fmt.Errorf("unsafe name %q", name)
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			return err
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode&0o700|0o600)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, io.LimitReader(r, left+1))
		if left -= n; left < 0 {
			err = errors.New("the archive is too large")
		}
		return errors.Join(err, f.Close())
	}
	if strings.HasSuffix(strings.ToLower(archive), ".zip") {
		z, err := zip.OpenReader(archive)
		if err != nil {
			return err
		}
		defer z.Close()
		for _, f := range z.File {
			if !f.Mode().IsRegular() {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return err
			}
			err = write(f.Name, f.Mode(), r)
			r.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	g, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	for t := tar.NewReader(g); ; {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if err := write(h.Name, h.FileInfo().Mode(), t); err != nil {
			return err
		}
	}
}
