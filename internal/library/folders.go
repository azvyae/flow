package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/azvyae/swara/internal/core"
)

// Folders lists the library folders with their track counts. Missing is
// checked now, not taken from the last scan.
func (l *Library) Folders(ctx context.Context) ([]core.Folder, error) {
	rows, err := l.query(ctx, `SELECT f.path, f.last_scan_at, (SELECT COUNT(*) FROM tracks t WHERE t.folder_id = f.id)
		FROM folders f ORDER BY f.path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.Folder{}
	for rows.Next() {
		var f core.Folder
		if err := rows.Scan(&f.Path, &f.LastScanAt, &f.TrackCount); err != nil {
			return nil, fmt.Errorf("library: read folders: %w", err)
		}
		st, err := os.Stat(f.Path)
		f.Missing = err != nil || !st.IsDir()
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: read folders: %w", err)
	}
	return out, nil
}

// AddFolder adds a folder to the library and starts scanning it in the
// background. Adding a folder that is already covered (itself or a folder
// above it is in the library) changes nothing and returns the covering
// folder. Adding a folder above existing ones replaces them: their tracks
// keep their IDs.
func (l *Library) AddFolder(ctx context.Context, path string) (core.Folder, error) {
	if path == "" {
		return core.Folder{}, fmt.Errorf("%w: no folder given", ErrInvalid)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return core.Folder{}, fmt.Errorf("library: add folder: %w", err)
	}
	abs = filepath.Clean(abs)
	st, err := os.Stat(abs)
	if err != nil {
		return core.Folder{}, fmt.Errorf("library: add folder: %w", err)
	}
	if !st.IsDir() {
		return core.Folder{}, fmt.Errorf("%w: %s is not a folder", ErrInvalid, abs)
	}

	existing, err := l.folderRows(ctx)
	if err != nil {
		return core.Folder{}, err
	}
	for _, f := range existing {
		if f.path == abs || isUnder(abs, f.path) {
			return l.folder(ctx, f.path)
		}
	}
	// Folders below the new one are absorbed. That moves tracks between
	// folders, so a running scan is stopped first (it is restarted below).
	absorbs := false
	for _, f := range existing {
		absorbs = absorbs || isUnder(f.path, abs)
	}
	if absorbs {
		if err := l.holdScans(ctx); err != nil {
			return core.Folder{}, err
		}
		defer func() { <-l.scanSem }()
	}
	err = l.write(ctx, func(w *wtx) error {
		res, err := w.exec(`INSERT INTO folders (path, added_at) VALUES (?, ?)`, abs, l.now().UnixMilli())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for _, f := range existing {
			if !isUnder(f.path, abs) {
				continue
			}
			if _, err := w.exec(`UPDATE tracks SET folder_id = ? WHERE folder_id = ?`, id, f.id); err != nil {
				return err
			}
			if _, err := w.exec(`DELETE FROM folders WHERE id = ?`, f.id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return core.Folder{}, err
	}
	l.Rescan()
	return l.folder(ctx, abs)
}

func (l *Library) folder(ctx context.Context, path string) (core.Folder, error) {
	f := core.Folder{Path: path}
	if err := l.row(ctx, `SELECT f.last_scan_at, (SELECT COUNT(*) FROM tracks t WHERE t.folder_id = f.id) FROM folders f WHERE f.path = ?`,
		[]any{path}, &f.LastScanAt, &f.TrackCount); err != nil {
		return f, err
	}
	st, err := os.Stat(path)
	f.Missing = err != nil || !st.IsDir()
	return f, nil
}

// holdScans stops the running scan and takes the scan slot, so the caller
// can restructure the index. The caller releases it with <-l.scanSem.
func (l *Library) holdScans(ctx context.Context) error {
	if l.closed.Load() {
		return ErrClosed
	}
	l.scanMu.Lock()
	if l.scanCancel != nil {
		l.scanCancel()
	}
	l.scanMu.Unlock()
	select {
	case l.scanSem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-l.ctx.Done():
		return ErrClosed
	}
}

// RemoveFolder takes a folder out of the library: its tracks leave the
// index and the playlists. No file is touched. A running scan is stopped
// first and started again afterwards.
func (l *Library) RemoveFolder(ctx context.Context, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("library: remove folder: %w", err)
	}
	abs = filepath.Clean(abs)
	var id int64
	if err := l.row(ctx, `SELECT id FROM folders WHERE path = ?`, []any{abs}, &id); err != nil {
		return fmt.Errorf("%w: folder %s", err, abs)
	}
	l.scanMu.Lock()
	interrupted := l.scanCancel != nil
	l.scanMu.Unlock()
	if err := l.holdScans(ctx); err != nil {
		return err
	}
	defer func() {
		<-l.scanSem
		if interrupted {
			l.Rescan()
		}
	}()

	cs := newChangeSet()
	for {
		// In batches, so that readers and the interface are not held up by
		// one huge transaction when a large folder goes.
		done := false
		err := l.write(ctx, func(w *wtx) error {
			rows, err := w.query(`SELECT id FROM tracks WHERE folder_id = ? LIMIT ?`, id, batchSize*4)
			if err != nil {
				return err
			}
			var ids []int64
			for rows.Next() {
				var t int64
				if err := rows.Scan(&t); err != nil {
					rows.Close()
					return err
				}
				ids = append(ids, t)
			}
			if err := rows.Close(); err != nil {
				return err
			}
			for _, t := range ids {
				if err := w.deleteTrack(t, cs); err != nil {
					return err
				}
			}
			if len(ids) > 0 {
				return w.refresh(cs)
			}
			done = true
			lo, hi := prefixRange(abs)
			if _, err := w.exec(`DELETE FROM folder_art WHERE dir = ? OR (dir >= ? AND dir < ?)`, abs, lo, hi); err != nil {
				return err
			}
			if _, err := w.exec(`DELETE FROM folders WHERE id = ?`, id); err != nil {
				return err
			}
			return w.sweep(cs)
		})
		if err != nil {
			return err
		}
		if done {
			break
		}
	}
	if l.watcher != nil {
		l.watcher.forget(abs)
	}
	l.art.forgetMisses()
	l.emitChange(ctx)
	return nil
}

// folderUsable reports whether a library folder can be scanned. A folder
// that cannot be listed is not usable, and neither is an empty folder that
// the index has tracks for: that is what the mount point of a drive that is
// not plugged in looks like, and scanning it would wipe the tracks (and
// their playlist entries) from the index.
func (l *Library) folderUsable(ctx context.Context, f folderRow) bool {
	d, err := os.Open(f.path)
	if err != nil {
		return false
	}
	defer d.Close()
	_, err = d.Readdirnames(1)
	if err == nil {
		return true
	}
	if !errors.Is(err, io.EOF) {
		return false
	}
	var one int
	err = l.row(ctx, `SELECT 1 FROM tracks WHERE folder_id = ? LIMIT 1`, []any{f.id}, &one)
	return errors.Is(err, ErrNotFound) // empty, and nothing indexed: just an empty folder
}
