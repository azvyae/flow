package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver

	"github.com/azvyae/swara/internal/core"
)

// Prober reports the audio properties of a file. The audio engine provides
// it; the library never decodes audio itself. Probe is called from several
// goroutines at once and must be safe for that.
type Prober interface {
	Probe(path string) (core.AudioFormat, time.Duration, error)
}

// Options configures Open. DataDir and CacheDir are required and are created
// when missing.
type Options struct {
	// DataDir holds the index (library.db). It must survive restarts.
	DataDir string
	// CacheDir holds resized artwork. It can be deleted at any time.
	CacheDir string
	// Prober supplies codec, sample rate, bit depth, channels, bitrate and
	// duration. Without one, only the codec is guessed from the file name.
	Prober Prober
	// Logger receives diagnostics. nil means slog.Default().
	Logger *slog.Logger
	// OnScan receives scan progress, at most ten times per second, plus one
	// final status with Running false. OnChange receives the new totals after
	// the index changed. Both are called from library goroutines, never
	// concurrently with themselves, and must not block for long.
	OnScan   func(core.ScanStatus)
	OnChange func(core.LibraryStats)
	// Watch follows the library folders for changes and rescans what changed.
	// It also runs one full scan right after Open, to catch up with whatever
	// happened while the application was closed.
	Watch bool
	// WatchDebounce is how long the folders must be quiet before a change is
	// scanned. 0 means two seconds.
	WatchDebounce time.Duration
	// ScanWorkers bounds how many files are read at once. 0 picks a value
	// from the number of CPUs (at most 8).
	ScanWorkers int
}

// Library is an open index. Its methods are safe for concurrent use.
type Library struct {
	opts Options
	log  *slog.Logger
	dir  string // absolute DataDir, the key in openDirs

	lock *os.File
	wdb  *sql.DB // one connection: the single writer
	rdb  *sql.DB // read-only pool

	stmtMu sync.Mutex
	stmts  map[string]*sql.Stmt // prepared reads, by SQL text

	// ctx ends when Close is called; background work hangs off it.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	closed atomic.Bool

	cbMu     sync.Mutex // serialises the callbacks
	onScan   func(core.ScanStatus)
	onChange func(core.LibraryStats)

	// scanSem is held by whoever scans or restructures the index, so that
	// there is one scan at a time and no folder is removed under one.
	scanSem    chan struct{}
	scanMu     sync.Mutex
	pending    *scanRequest
	scanWake   chan struct{}
	scanCancel context.CancelFunc
	status     atomic.Pointer[core.ScanStatus]

	statsMu  sync.Mutex
	statsGen uint64
	stats    *core.LibraryStats
	statsFor uint64

	art     *artwork
	watcher *watcher

	now func() time.Time // replaced by tests
}

// openDirs holds the data folders open in this process. The file lock covers
// other processes; this gives the same answer on systems without one.
var openDirs sync.Map

// Open opens (and when needed creates or migrates) the index in
// opts.DataDir. A second Open of the same folder fails with ErrLocked until
// the first Library is closed.
func Open(ctx context.Context, opts Options) (*Library, error) {
	if opts.DataDir == "" || opts.CacheDir == "" {
		return nil, errors.New("library: Options.DataDir and Options.CacheDir are required")
	}
	dir, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return nil, fmt.Errorf("library: data folder: %w", err)
	}
	cache, err := filepath.Abs(opts.CacheDir)
	if err != nil {
		return nil, fmt.Errorf("library: cache folder: %w", err)
	}
	for _, d := range []string{dir, cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("library: create folder: %w", err)
		}
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	opts.DataDir, opts.CacheDir = dir, cache

	l := &Library{
		opts:     opts,
		log:      opts.Logger,
		dir:      dir,
		stmts:    make(map[string]*sql.Stmt),
		onScan:   opts.OnScan,
		onChange: opts.OnChange,
		scanSem:  make(chan struct{}, 1),
		scanWake: make(chan struct{}, 1),
		now:      time.Now,
	}
	if l.log == nil {
		l.log = slog.Default()
	}
	l.log = l.log.With("component", "library")
	l.status.Store(&core.ScanStatus{})

	if _, loaded := openDirs.LoadOrStore(dir, l); loaded {
		return nil, fmt.Errorf("%w: %s", ErrLocked, dir)
	}
	ok := false
	defer func() {
		if !ok {
			l.release()
		}
	}()

	if l.lock, err = lockFile(filepath.Join(dir, "library.lock")); err != nil {
		if errors.Is(err, ErrLocked) {
			return nil, fmt.Errorf("%w: %s", ErrLocked, dir)
		}
		return nil, fmt.Errorf("library: lock data folder: %w", err)
	}

	dbPath := filepath.Join(dir, "library.db")
	// The writer takes the write lock when a transaction begins (immediate),
	// so two writers can never deadlock upgrading read locks.
	l.wdb, err = sql.Open("sqlite", dsn(dbPath,
		"_txlock=immediate",
		"_pragma=busy_timeout(10000)",
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(NORMAL)",
		"_pragma=foreign_keys(1)",
		"_pragma=temp_store(MEMORY)",
		"_pragma=cache_size(-8192)",
	))
	if err != nil {
		return nil, fmt.Errorf("library: open index: %w", err)
	}
	l.wdb.SetMaxOpenConns(1)
	l.wdb.SetMaxIdleConns(1)
	if err := l.wdb.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("library: open index: %w", err)
	}
	if err := migrate(ctx, l.wdb); err != nil {
		return nil, err
	}

	// Readers cannot write (query_only) and, thanks to WAL, are never blocked
	// by the writer: they see the last committed state.
	l.rdb, err = sql.Open("sqlite", dsn(dbPath,
		"_pragma=busy_timeout(10000)",
		"_pragma=query_only(1)",
		"_pragma=temp_store(MEMORY)",
		"_pragma=cache_size(-4096)",
	))
	if err != nil {
		return nil, fmt.Errorf("library: open index for reading: %w", err)
	}
	readers := min(4, max(2, runtime.NumCPU()))
	l.rdb.SetMaxOpenConns(readers)
	l.rdb.SetMaxIdleConns(readers)
	if err := l.rdb.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("library: open index for reading: %w", err)
	}

	l.art = newArtwork(l, filepath.Join(cache, "artwork"))
	l.ctx, l.cancel = context.WithCancel(context.Background())

	l.wg.Add(1)
	go l.scanLoop()
	if opts.Watch {
		if err := l.startWatcher(); err != nil {
			// The library works without live updates; say so and carry on.
			l.log.Warn("folder watching is off", "error", err)
		} else {
			l.Rescan()
		}
	}
	ok = true
	return l, nil
}

// dsn builds a SQLite URI for path. The URI form escapes characters such as
// "?" and "#" that a plain name would let through into the query.
func dsn(path string, params ...string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // "C:/dir" becomes "/C:/dir", as SQLite expects
	}
	u := url.URL{Scheme: "file", Path: p}
	return u.String() + "?" + strings.Join(params, "&")
}

// Close stops scanning and watching, flushes the index and releases the data
// folder. It waits for background work to end. Calling it twice is harmless.
func (l *Library) Close() error {
	if l.closed.Swap(true) {
		return nil
	}
	l.cancel()
	if l.watcher != nil {
		l.watcher.close()
	}
	l.art.stop()
	l.wg.Wait()
	// Wait for a scan that a caller runs directly (Scan) to let go.
	l.scanSem <- struct{}{}
	defer func() { <-l.scanSem }()
	return l.release()
}

// release closes whatever Open managed to set up.
func (l *Library) release() error {
	var errs []error
	l.stmtMu.Lock()
	for k, s := range l.stmts {
		_ = s.Close()
		delete(l.stmts, k)
	}
	l.stmtMu.Unlock()
	if l.rdb != nil {
		errs = append(errs, l.rdb.Close())
	}
	if l.wdb != nil {
		// Fold the write-ahead log back into the main file so the folder is
		// left with one tidy database file.
		if _, err := l.wdb.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			l.log.Debug("checkpoint on close failed", "error", err)
		}
		errs = append(errs, l.wdb.Close())
	}
	if l.lock != nil {
		errs = append(errs, l.lock.Close())
	}
	openDirs.Delete(l.dir)
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("library: close: %w", err)
	}
	return nil
}

// SetListeners replaces the callbacks given in Options. Either may be nil.
func (l *Library) SetListeners(onScan func(core.ScanStatus), onChange func(core.LibraryStats)) {
	l.cbMu.Lock()
	l.onScan, l.onChange = onScan, onChange
	l.cbMu.Unlock()
}

// prepared returns the cached prepared statement for a read query.
func (l *Library) prepared(ctx context.Context, query string) (*sql.Stmt, error) {
	if l.closed.Load() {
		return nil, ErrClosed
	}
	l.stmtMu.Lock()
	defer l.stmtMu.Unlock()
	if s, ok := l.stmts[query]; ok {
		return s, nil
	}
	s, err := l.rdb.PrepareContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("library: prepare: %w", err)
	}
	l.stmts[query] = s
	return s, nil
}

// query runs a read on the reader pool with a cached prepared statement.
func (l *Library) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	s, err := l.prepared(ctx, query)
	if err != nil {
		return nil, err
	}
	rows, err := s.QueryContext(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("library: query: %w", err)
	}
	return rows, nil
}

// row runs a read that gives one row and scans it into dest. No row is
// reported as ErrNotFound.
func (l *Library) row(ctx context.Context, query string, args []any, dest ...any) error {
	s, err := l.prepared(ctx, query)
	if err != nil {
		return err
	}
	if err := s.QueryRowContext(ctx, args...).Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("library: query: %w", err)
	}
	return nil
}

// wtx is a write transaction. Its statements are prepared once per
// transaction, on the transaction's own connection: the writer has a single
// connection, so preparing on the pool while a transaction is open would
// wait for that connection forever.
type wtx struct {
	l     *Library
	ctx   context.Context
	tx    *sql.Tx
	stmts map[string]*sql.Stmt
}

func (w *wtx) stmt(query string) (*sql.Stmt, error) {
	if s, ok := w.stmts[query]; ok {
		return s, nil
	}
	s, err := w.tx.PrepareContext(w.ctx, query)
	if err != nil {
		return nil, fmt.Errorf("library: prepare: %w", err)
	}
	w.stmts[query] = s // closed by the transaction when it ends
	return s, nil
}

func (w *wtx) exec(query string, args ...any) (sql.Result, error) {
	s, err := w.stmt(query)
	if err != nil {
		return nil, err
	}
	res, err := s.ExecContext(w.ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("library: write: %w", err)
	}
	return res, nil
}

func (w *wtx) query(query string, args ...any) (*sql.Rows, error) {
	s, err := w.stmt(query)
	if err != nil {
		return nil, err
	}
	rows, err := s.QueryContext(w.ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("library: query: %w", err)
	}
	return rows, nil
}

// row runs a query that gives one row and scans it into dest. sql.ErrNoRows
// is returned as it is, for callers that expect "none".
func (w *wtx) row(query string, args []any, dest ...any) error {
	s, err := w.stmt(query)
	if err != nil {
		return err
	}
	if err := s.QueryRowContext(w.ctx, args...).Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return err
		}
		return fmt.Errorf("library: query: %w", err)
	}
	return nil
}

// write runs fn in one write transaction. Writers queue for the single
// writer connection; readers are not held up.
func (l *Library) write(ctx context.Context, fn func(*wtx) error) error {
	if l.closed.Load() {
		return ErrClosed
	}
	tx, err := l.wdb.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("library: begin: %w", err)
	}
	if err := fn(&wtx{l: l, ctx: ctx, tx: tx, stmts: map[string]*sql.Stmt{}}); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("library: commit: %w", err)
	}
	l.statsMu.Lock()
	l.statsGen++
	l.statsMu.Unlock()
	return nil
}

// emitScan publishes a scan status. emitChange publishes new totals.
func (l *Library) emitScan(st core.ScanStatus) {
	l.status.Store(&st)
	l.cbMu.Lock()
	defer l.cbMu.Unlock()
	if l.onScan != nil {
		l.onScan(st)
	}
}

func (l *Library) emitChange(ctx context.Context) {
	stats, err := l.Stats(ctx)
	if err != nil {
		if ctx.Err() == nil && !l.closed.Load() {
			l.log.Warn("cannot read totals after a change", "error", err)
		}
		return
	}
	l.cbMu.Lock()
	defer l.cbMu.Unlock()
	if l.onChange != nil {
		l.onChange(stats)
	}
}
