package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/library/tags"
)

const (
	// scanEmitInterval caps progress events at ten per second.
	scanEmitInterval = 100 * time.Millisecond
	// batchSize and batchAge bound one write transaction of the scanner.
	batchSize = 256
	batchAge  = 250 * time.Millisecond
	// changeEmitInterval spaces the "library changed" events of a long scan.
	changeEmitInterval = 2 * time.Second
)

// scanStart is one place a scan begins: a folder, with or without the
// folders below it.
type scanStart struct {
	dir       string
	recursive bool
}

// scanRequest is the work waiting for the background scanner: everything, or
// the places the watcher saw change.
type scanRequest struct {
	full   bool
	starts map[scanStart]struct{}
}

// Rescan asks for an incremental scan of every folder and returns at once.
// Requests made while a scan runs are merged into one follow-up scan.
// Progress arrives through OnScan and ScanStatus.
func (l *Library) Rescan() {
	l.requestScan(true)
}

func (l *Library) requestScan(full bool, starts ...scanStart) {
	if l.closed.Load() {
		return
	}
	l.scanMu.Lock()
	if l.pending == nil {
		l.pending = &scanRequest{starts: map[scanStart]struct{}{}}
	}
	l.pending.full = l.pending.full || full
	for _, s := range starts {
		l.pending.starts[s] = struct{}{}
	}
	l.scanMu.Unlock()
	select {
	case l.scanWake <- struct{}{}:
	default:
	}
}

// ScanStatus returns the progress of the running scan, or the result of the
// last one.
func (l *Library) ScanStatus() core.ScanStatus {
	return *l.status.Load()
}

// CancelScan stops the scan that is running, if any. What it already wrote
// stays; the next scan continues from there.
func (l *Library) CancelScan() {
	l.scanMu.Lock()
	cancel := l.scanCancel
	l.pending = nil
	l.scanMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Scan runs an incremental scan of every folder and waits for it. It returns
// the final status. Cancelling ctx stops the scan; what was written so far
// stays and the next scan picks up the rest.
func (l *Library) Scan(ctx context.Context) (core.ScanStatus, error) {
	if l.closed.Load() {
		return core.ScanStatus{}, ErrClosed
	}
	select {
	case l.scanSem <- struct{}{}:
	case <-ctx.Done():
		return core.ScanStatus{}, ctx.Err()
	case <-l.ctx.Done():
		return core.ScanStatus{}, ErrClosed
	}
	defer func() { <-l.scanSem }()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(l.ctx, cancel)
	defer stop()
	return l.runScan(ctx, scanRequest{full: true})
}

// scanLoop runs the scans asked for with Rescan and by the watcher, one at a
// time, until the library closes.
func (l *Library) scanLoop() {
	defer l.wg.Done()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-l.scanWake:
		}
		for {
			l.scanMu.Lock()
			req := l.pending
			l.pending = nil
			l.scanMu.Unlock()
			if req == nil {
				break
			}
			select {
			case l.scanSem <- struct{}{}:
			case <-l.ctx.Done():
				return
			}
			ctx, cancel := context.WithCancel(l.ctx)
			l.scanMu.Lock()
			l.scanCancel = cancel
			l.scanMu.Unlock()
			_, err := l.runScan(ctx, *req)
			l.scanMu.Lock()
			l.scanCancel = nil
			l.scanMu.Unlock()
			cancel()
			<-l.scanSem
			if err != nil && !errors.Is(err, context.Canceled) {
				l.log.Error("scan failed", "error", err)
			}
		}
	}
}

// progress owns the status of a running scan and limits how often it is
// published.
type progress struct {
	l    *Library
	mu   sync.Mutex
	st   core.ScanStatus
	last time.Time
}

// update changes the status and publishes it when the last publication is
// old enough, or always with force.
func (p *progress) update(force bool, fn func(*core.ScanStatus)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if fn != nil {
		fn(&p.st)
	}
	now := p.l.now()
	if force || now.Sub(p.last) >= scanEmitInterval {
		p.last = now
		p.l.emitScan(p.st)
	}
}

func (p *progress) snapshot() core.ScanStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.st
}

// foundFile is an audio file seen by the walk.
type foundFile struct {
	path, dir string
	root      string
	folderID  int64
	size      int64
	mtimeNs   int64
}

// folderImage is the cover image file of a folder.
type folderImage struct {
	path    string
	size    int64
	mtimeNs int64
}

// walkResult is everything the walk learned.
type walkResult struct {
	files   []foundFile
	audio   map[string]struct{}    // folders that hold audio files
	listed  map[string]struct{}    // folders that were listed
	images  map[string]folderImage // folder -> its own image file
	covered []scanStart            // what was walked completely
	failed  []string               // folders that could not be read
	visited map[string]struct{}    // real paths, against symlink loops
	errors  int
}

type folderRow struct {
	id   int64
	path string
}

// indexRow is what the index knows about a file before the scan.
type indexRow struct {
	id      int64
	path    string
	dir     string
	size    int64
	mtimeNs int64
	seen    bool
}

// runScan does one scan. The caller holds scanSem.
func (l *Library) runScan(ctx context.Context, req scanRequest) (st core.ScanStatus, err error) {
	p := &progress{l: l}
	p.update(true, func(s *core.ScanStatus) { *s = core.ScanStatus{Running: true} })
	changed := false
	defer func() {
		p.update(true, func(s *core.ScanStatus) { s.Running = false; s.Current = "" })
		st = p.snapshot()
		if changed {
			// The totals are worth reading even if the scan was cancelled.
			l.emitChange(context.WithoutCancel(ctx))
		}
		l.art.forgetMisses()
	}()

	folders, err := l.folderRows(ctx)
	if err != nil {
		return st, err
	}
	starts := l.resolveStarts(req, folders)
	if len(starts) == 0 {
		return st, nil
	}

	// 1. Walk: list the folders and collect the audio files.
	res := &walkResult{
		audio:   map[string]struct{}{},
		listed:  map[string]struct{}{},
		images:  map[string]folderImage{},
		visited: map[string]struct{}{},
	}
	missing := map[int64]bool{}
	usable := map[int64]bool{}
	for _, s := range starts {
		if ctx.Err() != nil {
			return st, ctx.Err()
		}
		ok, checked := usable[s.folder.id]
		if !checked {
			ok = l.folderUsable(ctx, s.folder)
			usable[s.folder.id] = ok
			if !ok {
				// The whole library folder is gone, unreadable or (with
				// tracks in the index) suddenly empty, as when a drive is
				// not plugged in. Its tracks are kept.
				missing[s.folder.id] = true
				res.failed = append(res.failed, s.folder.path)
				res.errors++
				l.log.Warn("library folder cannot be read; its tracks are kept", "path", s.folder.path)
			}
		}
		if !ok {
			continue
		}
		l.walk(ctx, s.folder, s.dir, s.recursive, true, res, p)
	}
	if ctx.Err() != nil {
		return st, ctx.Err()
	}
	p.update(false, func(s *core.ScanStatus) { s.Total = len(res.files); s.Errors = res.errors })

	// 2. Compare with the index.
	index, err := l.loadIndex(ctx, req.full, starts)
	if err != nil {
		return st, err
	}
	var work []job
	unchanged := 0
	var fresh []int // positions in work of files the index does not know
	for _, f := range res.files {
		row, known := index[f.path]
		switch {
		case known && row.size == f.size && row.mtimeNs == f.mtimeNs:
			row.seen = true
			unchanged++
		case known:
			row.seen = true
			work = append(work, job{file: f, existingID: row.id})
		default:
			fresh = append(fresh, len(work))
			work = append(work, job{file: f})
		}
	}
	covered := res.coverage()
	var vanished []*indexRow
	for _, row := range index {
		if !row.seen && covered(row.dir) {
			vanished = append(vanished, row)
		}
	}
	vanished = matchMoved(work, fresh, vanished)
	p.update(false, func(s *core.ScanStatus) { s.Done = unchanged })

	// 3. Read the new and changed files and write them in batches.
	scanTime := l.now()
	firstScan := map[int64]bool{}
	for _, f := range folders {
		firstScan[f.id] = f.lastScanAt == 0
	}
	arts := newArtResolver(l, res)
	if err := arts.loadStored(ctx); err != nil {
		return st, err
	}
	cs := newChangeSet()
	wrote, err := l.readAndWrite(ctx, work, scanTime, firstScan, arts, cs, p)
	changed = changed || wrote
	if err != nil {
		return st, err
	}

	// 4. Remove what is gone, settle folder images, tidy up.
	for len(vanished) > 0 {
		if ctx.Err() != nil {
			return st, ctx.Err()
		}
		n := min(len(vanished), batchSize)
		batch := vanished[:n]
		vanished = vanished[n:]
		if err := l.write(ctx, func(w *wtx) error {
			for _, row := range batch {
				if err := w.deleteTrack(row.id, cs); err != nil {
					return err
				}
			}
			return w.refresh(cs)
		}); err != nil {
			cs.forget()
			return st, err
		}
		changed = true
		p.update(false, func(s *core.ScanStatus) { s.Removed += n })
	}
	artChanged, err := arts.reconcile(ctx, cs, covered)
	changed = changed || artChanged
	if err != nil {
		return st, err
	}
	now := scanTime.UnixMilli()
	err = l.write(ctx, func(w *wtx) error {
		if err := w.adoptRenamedAlbums(cs); err != nil {
			return err
		}
		if err := w.sweep(cs); err != nil {
			return err
		}
		for _, f := range folders {
			if missing[f.id] {
				if _, err := w.exec(`UPDATE folders SET missing = 1 WHERE id = ?`, f.id); err != nil {
					return err
				}
			} else if req.full {
				if _, err := w.exec(`UPDATE folders SET missing = 0, last_scan_at = ? WHERE id = ?`, now, f.id); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		cs.forget()
		return st, err
	}
	return st, nil
}

// job is one file to read.
type job struct {
	file       foundFile
	existingID int64
}

// resolved is a start with the library folder it belongs to.
type resolvedStart struct {
	scanStart
	folder folderRow
}

type folderInfo struct {
	folderRow
	lastScanAt int64
}

func (l *Library) folderRows(ctx context.Context) ([]folderInfo, error) {
	rows, err := l.query(ctx, `SELECT id, path, last_scan_at FROM folders ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []folderInfo
	for rows.Next() {
		var f folderInfo
		if err := rows.Scan(&f.id, &f.path, &f.lastScanAt); err != nil {
			return nil, fmt.Errorf("library: read folders: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// resolveStarts turns a request into walks: every folder for a full scan,
// else the requested places that still lie inside a library folder.
func (l *Library) resolveStarts(req scanRequest, folders []folderInfo) []resolvedStart {
	var out []resolvedStart
	if req.full {
		for _, f := range folders {
			out = append(out, resolvedStart{scanStart{f.path, true}, f.folderRow})
		}
		return out
	}
	for s := range req.starts {
		for _, f := range folders {
			if s.dir == f.path || isUnder(s.dir, f.path) {
				out = append(out, resolvedStart{s, f.folderRow})
				break
			}
		}
	}
	return out
}

// isUnder reports whether path lies below dir (not dir itself).
func isUnder(path, dir string) bool {
	dir = strings.TrimSuffix(dir, string(os.PathSeparator))
	return len(path) > len(dir)+1 && path[len(dir)] == os.PathSeparator && path[:len(dir)] == dir
}

// coverage returns the test "would the walk have seen a file in this
// folder?". Only files in covered folders are removed when they were not
// seen: a folder that could not be read keeps its tracks.
func (r *walkResult) coverage() func(dir string) bool {
	memo := map[string]bool{}
	return func(dir string) bool {
		if v, ok := memo[dir]; ok {
			return v
		}
		v := false
		for _, c := range r.covered {
			if dir == c.dir || (c.recursive && isUnder(dir, c.dir)) {
				v = true
				break
			}
		}
		for _, f := range r.failed {
			if dir == f || isUnder(dir, f) {
				v = false
				break
			}
		}
		memo[dir] = v
		return v
	}
}

// walk lists dir, records its audio files and image, and descends when
// recursive. Symbolic links are followed; a folder whose real path was
// already walked is skipped, which also ends loops. top marks the place the
// scan was asked to start at.
func (l *Library) walk(ctx context.Context, folder folderRow, dir string, recursive, top bool, res *walkResult, p *progress) {
	if ctx.Err() != nil {
		return
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err == nil {
		if _, seen := res.visited[realDir]; seen {
			if top {
				res.covered = append(res.covered, scanStart{dir, recursive})
			}
			return
		}
	}
	// Watch before listing: whatever appears after the listing is then
	// reported by the watcher, so nothing falls between the two.
	if l.watcher != nil && err == nil {
		l.watcher.add(dir)
	}
	entries, rerr := os.ReadDir(dir)
	if err == nil {
		err = rerr
	}
	if err != nil {
		if top && dir != folder.path && errors.Is(err, fs.ErrNotExist) {
			// A place the watcher reported that no longer exists: it was
			// walked, and it is empty.
			res.covered = append(res.covered, scanStart{dir, recursive})
			return
		}
		res.failed = append(res.failed, dir)
		res.errors++
		l.log.Debug("folder cannot be read", "path", dir, "error", err)
		p.update(false, func(s *core.ScanStatus) { s.Errors = res.errors })
		return
	}
	res.visited[realDir] = struct{}{}
	res.listed[dir] = struct{}{}
	if top {
		res.covered = append(res.covered, scanStart{dir, recursive})
	}
	if l.watcher != nil {
		l.watcher.charge(len(entries))
	}

	bestImage := -1
	var subdirs []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue // hidden files, and the "._" resource forks macOS leaves on other file systems
		}
		path := filepath.Join(dir, name)
		isDir := e.IsDir()
		var info fs.FileInfo
		if e.Type()&fs.ModeSymlink != 0 {
			info, err = os.Stat(path) // follows the link
			if err != nil {
				l.log.Debug("dangling link skipped", "path", path)
				continue
			}
			isDir = info.IsDir()
		}
		if isDir {
			subdirs = append(subdirs, path)
			continue
		}
		audio := isAudioFile(name)
		rank := -1
		if !audio {
			if rank = folderImageRank(name); rank < 0 {
				continue
			}
		}
		if info == nil {
			if info, err = e.Info(); err != nil {
				if audio {
					res.errors++
				}
				continue
			}
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if audio {
			res.files = append(res.files, foundFile{
				path: path, dir: dir, root: folder.path, folderID: folder.id,
				size: info.Size(), mtimeNs: info.ModTime().UnixNano(),
			})
			res.audio[dir] = struct{}{}
		} else if bestImage < 0 || rank < bestImage {
			bestImage = rank
			res.images[dir] = folderImage{path: path, size: info.Size(), mtimeNs: info.ModTime().UnixNano()}
		}
	}
	p.update(false, func(s *core.ScanStatus) { s.Total = len(res.files); s.Current = dir })
	if recursive {
		for _, sub := range subdirs {
			l.walk(ctx, folder, sub, true, false, res, p)
		}
	}
}

// folderImageRank orders the folder image names: cover, folder, front, each
// as .jpg, .jpeg or .png, whatever the case. -1 means "not a folder image".
func folderImageRank(name string) int {
	lower := strings.ToLower(name)
	ext := filepath.Ext(lower)
	e := -1
	switch ext {
	case ".jpg":
		e = 0
	case ".jpeg":
		e = 1
	case ".png":
		e = 2
	default:
		return -1
	}
	switch strings.TrimSuffix(lower, ext) {
	case "cover":
		return e
	case "folder":
		return 3 + e
	case "front":
		return 6 + e
	}
	return -1
}

// loadIndex reads what the index knows about the files the scan covers.
func (l *Library) loadIndex(ctx context.Context, full bool, starts []resolvedStart) (map[string]*indexRow, error) {
	index := map[string]*indexRow{}
	load := func(query string, args ...any) error {
		rows, err := l.query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r := &indexRow{}
			if err := rows.Scan(&r.id, &r.path, &r.dir, &r.size, &r.mtimeNs); err != nil {
				return fmt.Errorf("library: read index: %w", err)
			}
			index[r.path] = r
		}
		return rows.Err()
	}
	if full {
		return index, load(`SELECT id, path, dir, size, mtime_ns FROM tracks`)
	}
	for _, s := range starts {
		var err error
		if s.recursive {
			lo, hi := prefixRange(s.dir)
			err = load(`SELECT id, path, dir, size, mtime_ns FROM tracks WHERE dir = ? OR (dir >= ? AND dir < ?)`, s.dir, lo, hi)
		} else {
			err = load(`SELECT id, path, dir, size, mtime_ns FROM tracks WHERE dir = ?`, s.dir)
		}
		if err != nil {
			return nil, err
		}
	}
	return index, nil
}

// prefixRange returns the bounds [lo, hi) of every path below dir.
func prefixRange(dir string) (lo, hi string) {
	dir = strings.TrimSuffix(dir, string(os.PathSeparator))
	return dir + string(os.PathSeparator), dir + string(rune(os.PathSeparator+1))
}

// matchMoved pairs files the index lost with files that appeared, so that a
// renamed or moved file keeps its track ID (and its place in playlists)
// instead of being removed and added again. A file is taken to be the same
// when size and modification time are equal and nothing else competes for
// the match, or when it sits in the same folder under the same name with
// another extension (an album converted to another format). The vanished
// rows that found no partner are returned.
func matchMoved(work []job, fresh []int, vanished []*indexRow) []*indexRow {
	if len(fresh) == 0 || len(vanished) == 0 {
		return vanished
	}
	type stamp struct{ size, mtime int64 }
	byStamp := map[stamp][]*indexRow{}
	byStem := map[string][]*indexRow{}
	for _, v := range vanished {
		byStamp[stamp{v.size, v.mtimeNs}] = append(byStamp[stamp{v.size, v.mtimeNs}], v)
		byStem[stemOf(v.path)] = append(byStem[stemOf(v.path)], v)
	}
	freshByStamp := map[stamp]int{}
	for _, i := range fresh {
		f := work[i].file
		freshByStamp[stamp{f.size, f.mtimeNs}]++
	}
	used := map[*indexRow]bool{}
	for _, i := range fresh {
		f := work[i].file
		k := stamp{f.size, f.mtimeNs}
		if c := byStamp[k]; len(c) == 1 && freshByStamp[k] == 1 && !used[c[0]] {
			work[i].existingID = c[0].id
			used[c[0]] = true
		}
	}
	for _, i := range fresh {
		if work[i].existingID != 0 {
			continue
		}
		if c := byStem[stemOf(work[i].file.path)]; len(c) == 1 && !used[c[0]] {
			work[i].existingID = c[0].id
			used[c[0]] = true
		}
	}
	rest := vanished[:0]
	for _, v := range vanished {
		if !used[v] {
			rest = append(rest, v)
		}
	}
	return rest
}

// stemOf is the path without its extension.
func stemOf(path string) string {
	return strings.TrimSuffix(path, filepath.Ext(path))
}

// readAndWrite reads the jobs with a bounded number of workers and writes
// the results in batched transactions. It reports whether anything was
// written.
func (l *Library) readAndWrite(ctx context.Context, work []job, scanTime time.Time, firstScan map[int64]bool, arts *artResolver, cs *changeSet, p *progress) (wrote bool, err error) {
	if len(work) == 0 {
		return false, nil
	}
	workers := l.opts.ScanWorkers
	if workers <= 0 {
		workers = min(8, max(2, runtime.NumCPU()))
	}
	workers = min(workers, len(work))
	// Whatever way this function returns, the workers must stop.
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		s    *scanned
		path string
		err  error
	}
	jobs := make(chan job)
	results := make(chan result, workers*2)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				s, err := l.readFile(j, scanTime, firstScan[j.file.folderID], arts)
				select {
				case results <- result{s, j.file.path, err}:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, j := range work {
			select {
			case jobs <- j:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	var batch []*scanned
	var batchStart, lastChange time.Time
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		added, updated, failed, err := l.writeBatch(ctx, batch, cs)
		batch = batch[:0]
		if err != nil {
			return err
		}
		wrote = wrote || added+updated > 0
		p.update(false, func(s *core.ScanStatus) { s.Added += added; s.Updated += updated; s.Errors += failed })
		// Let the interface fill in while a long first scan runs.
		if now := l.now(); wrote && now.Sub(lastChange) >= changeEmitInterval {
			lastChange = now
			l.emitChange(ctx)
		}
		return nil
	}
	lastChange = l.now()
	for r := range results {
		if r.err != nil {
			l.log.Debug("file skipped", "path", r.path, "error", r.err)
			p.update(false, func(s *core.ScanStatus) { s.Done++; s.Errors++; s.Current = r.path })
			continue
		}
		if len(batch) == 0 {
			batchStart = l.now()
		}
		batch = append(batch, r.s)
		p.update(false, func(s *core.ScanStatus) { s.Done++; s.Current = r.path })
		if len(batch) >= batchSize || l.now().Sub(batchStart) >= batchAge {
			if err := flush(); err != nil {
				return wrote, err
			}
		}
	}
	if err := flush(); err != nil {
		return wrote, err
	}
	return wrote, parent.Err()
}

// writeBatch writes the files in one transaction. If that fails (one bad
// row would otherwise cost the whole batch) each file is written on its own
// and only the ones that fail are dropped.
func (l *Library) writeBatch(ctx context.Context, batch []*scanned, cs *changeSet) (added, updated, failed int, err error) {
	put := func(w *wtx, items []*scanned) (a, u int, err error) {
		for _, s := range items {
			isNew, err := w.putTrack(s, cs)
			if err != nil {
				return 0, 0, fmt.Errorf("%s: %w", s.path, err)
			}
			if isNew {
				a++
			} else {
				u++
			}
		}
		return a, u, w.refresh(cs)
	}
	err = l.write(ctx, func(w *wtx) error {
		var err error
		added, updated, err = put(w, batch)
		return err
	})
	if err == nil {
		return added, updated, 0, nil
	}
	cs.forget()
	if ctx.Err() != nil {
		return 0, 0, 0, ctx.Err()
	}
	l.log.Debug("batch failed, writing files one by one", "error", err)
	added, updated = 0, 0
	for _, s := range batch {
		var a, u int
		err := l.write(ctx, func(w *wtx) error {
			var err error
			a, u, err = put(w, []*scanned{s})
			return err
		})
		if err != nil {
			cs.forget()
			if ctx.Err() != nil {
				return added, updated, failed, ctx.Err()
			}
			failed++
			l.log.Warn("file could not be indexed", "error", err)
			continue
		}
		added, updated = added+a, updated+u
	}
	return added, updated, failed, nil
}

// readFile reads one file: tags, audio properties and artwork.
func (l *Library) readFile(j job, scanTime time.Time, firstScan bool, arts *artResolver) (*scanned, error) {
	f := j.file
	t, tagErr := tags.ReadFile(f.path, tags.Options{Picture: true})
	var pathErr *fs.PathError
	if tagErr != nil && errors.As(tagErr, &pathErr) {
		return nil, tagErr // cannot be opened: unreadable, or gone since the walk
	}

	format := audioExtensions[strings.ToLower(filepath.Ext(f.path))]
	var duration time.Duration
	playable := true
	if l.opts.Prober != nil {
		pf, d, err := l.opts.Prober.Probe(f.path)
		switch {
		case err == nil:
			if pf.Codec == "" {
				pf.Codec = format.Codec
			}
			format, duration = pf, d
		case tagErr != nil:
			// Neither the tag reader nor the audio engine understands the
			// file: it is not audio, whatever its name says.
			return nil, fmt.Errorf("not a readable audio file: %w", err)
		default:
			// Tags are fine but the engine cannot play it. It is listed, so
			// the user sees the file, and marked as not playable.
			playable = false
			l.log.Debug("file cannot be played", "path", f.path, "error", err)
		}
	} else if tagErr != nil {
		return nil, tagErr
	}

	s := &scanned{
		existingID: j.existingID,
		folderID:   f.folderID,
		path:       f.path,
		dir:        f.dir,
		size:       f.size,
		mtimeNs:    f.mtimeNs,
		meta:       buildMeta(t, f.path, f.root),
		format:     format,
		duration:   duration,
		playable:   playable,
		addedAt:    scanTime.UnixMilli(),
	}
	// On the first scan of a folder everything would be "added now". The
	// file dates give "recently added" a meaningful order instead.
	if firstScan {
		if mt := f.mtimeNs / int64(time.Millisecond); mt > 0 && mt < s.addedAt {
			s.addedAt = mt
		}
	}
	if t != nil && t.Picture != nil {
		s.artKey, s.artSource = contentKey(t.Picture.Data), artEmbedded
	} else if key := arts.folderKey(f.dir); key != "" {
		s.artKey, s.artSource = key, artFolder
	}
	return s, nil
}

// contentKey is the artwork key: the first 128 bits of the SHA-256 of the
// image bytes, in hex. Equal pictures get equal keys wherever they come from.
func contentKey(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}
