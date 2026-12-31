package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/azvyae/swara/internal/core"
)

// Only local IDs are persisted. The library supplies fresh metadata on restore.
type resumePoint struct {
	IDs      []string `json:"ids"`
	Index    int      `json:"index"`
	Position int64    `json:"positionMs"`
}

func (r resumePoint) valid() bool {
	if r.Index < 0 || r.Index >= len(r.IDs) || r.Position < 0 {
		return false
	}
	for _, id := range r.IDs {
		if !strings.HasPrefix(id, "local:track:") {
			return false
		}
	}
	return true
}

func readResume(path string) (resumePoint, error) {
	var r resumePoint
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(data, &r); err != nil {
		return resumePoint{}, err
	}
	if !r.valid() {
		return resumePoint{}, errors.New("invalid local playback session")
	}
	return r, nil
}

func saveResume(path string, q core.Queue, position int64) error {
	var r resumePoint
	if q.Source == core.SourceLocal && q.Current != nil {
		r.Index = len(q.Previous)
		r.Position = position
		for _, item := range q.Previous {
			r.IDs = append(r.IDs, item.Track.ID)
		}
		r.IDs = append(r.IDs, q.Current.Track.ID)
		for _, item := range q.Upcoming {
			r.IDs = append(r.IDs, item.Track.ID)
		}
	}
	if !r.valid() {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".resume-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = errors.Join(json.NewEncoder(f).Encode(r), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
