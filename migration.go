package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Renaming the directory keeps the database and any SQLite sidecar files
// together. The cache has a separate location and can be rebuilt.
func migrateConfig(config string) (string, error) {
	dir := filepath.Join(config, "flow")
	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		return dir, err
	}
	old := filepath.Join(config, "swara")
	info, err := os.Stat(old)
	if errors.Is(err, fs.ErrNotExist) {
		return dir, nil
	} else if err != nil {
		return dir, err
	}
	if !info.IsDir() {
		return dir, nil
	}
	return dir, os.Rename(old, dir)
}
