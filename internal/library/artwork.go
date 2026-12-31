package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "image/gif" // decoders for the formats covers come in

	"golang.org/x/image/draw"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"github.com/azvyae/flow/internal/library/tags"
)

const (
	// maxArtPixels rejects images before they are decoded: a decoded image
	// costs up to four bytes per pixel, whatever its file size.
	maxArtPixels = 25_000_000
	// bigArtPixels is where an image counts as big; big images are decoded
	// one at a time so that a few of them cannot add up.
	bigArtPixels = 8_000_000
	// maxArtFileBytes is the largest folder image that is read.
	maxArtFileBytes = 32 << 20
	// defaultArtSize is served when the request names no size.
	defaultArtSize = 512
)

// artSizes are the sizes artwork is served in. A request gets the smallest
// one that is at least as large as it asked for.
var artSizes = [...]int{64, 128, 256, 512, 1024}

var (
	errArtTooLarge = errors.New("library: image has too many pixels")
	errArtBroken   = errors.New("library: image cannot be decoded")
)

// artURL is the URL of an artwork key ("" for no artwork).
func artURL(key string) string {
	if key == "" {
		return ""
	}
	return "/artwork/" + key
}

// isArtKey accepts exactly what contentKey produces. Nothing else from a
// request ever becomes part of a file name.
func isArtKey(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func artBucket(want int) int {
	if want <= 0 {
		want = defaultArtSize
	}
	for _, s := range artSizes {
		if want <= s {
			return s
		}
	}
	return artSizes[len(artSizes)-1]
}

// artwork serves cover images from a disk cache of resized copies. The
// originals are not copied: they stay in the audio files and folders, and a
// missing cache entry is rebuilt from there.
type artwork struct {
	l   *Library
	dir string
	sem chan struct{} // bounds concurrent decoding and resizing
	big sync.Mutex    // one big image at a time

	mu       sync.Mutex
	stopped  bool
	inflight map[string]*artCall
	misses   map[string]error  // keys that could not be served, until the next scan
	outside  map[string]string // key -> file that is not in the library, see DescribeFiles
}

type artCall struct {
	done chan struct{}
	path string
	err  error
}

func newArtwork(l *Library, dir string) *artwork {
	return &artwork{
		l:        l,
		dir:      dir,
		sem:      make(chan struct{}, max(1, min(3, runtime.NumCPU()/2))),
		inflight: map[string]*artCall{},
		misses:   map[string]error{},
		outside:  map[string]string{},
	}
}

// stop refuses new builds. Close calls it before waiting for running ones.
func (a *artwork) stop() {
	a.mu.Lock()
	a.stopped = true
	a.mu.Unlock()
}

// forgetMisses lets keys be tried again; a scan may have found their source.
func (a *artwork) forgetMisses() {
	a.mu.Lock()
	clear(a.misses)
	a.mu.Unlock()
}

// ArtworkHandler serves "/artwork/<key>?s=<pixels>" (any path prefix; the
// last element is the key). The size is rounded up to 64, 128, 256, 512 or
// 1024 and never exceeds the original. Responses can be cached forever: a
// key names its content.
func (l *Library) ArtworkHandler() http.Handler { return l.art }

// ArtworkFile returns the path of a cached image file for key at the given
// size, creating it when needed. It is meant for callers that need a file
// rather than a URL, such as the system's "now playing" display.
func (l *Library) ArtworkFile(ctx context.Context, key string, size int) (string, error) {
	key = strings.TrimPrefix(key, "/artwork/")
	if !isArtKey(key) {
		return "", fmt.Errorf("%w: artwork key %q", ErrBadID, key)
	}
	return l.art.file(ctx, key, artBucket(size))
}

func (a *artwork) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	key := path.Base(r.URL.Path)
	if !isArtKey(key) {
		http.NotFound(w, r)
		return
	}
	want, _ := strconv.Atoi(r.URL.Query().Get("s"))
	bucket := artBucket(want)
	etag := `"` + key + "-" + strconv.Itoa(bucket) + `"`
	const cacheForever = "public, max-age=31536000, immutable"

	// The key is a content hash: if the client has this tag, it has the bytes.
	if match := r.Header.Get("If-None-Match"); match != "" && etagListed(match, etag) {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", cacheForever)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	file, err := a.file(r.Context(), key, bucket)
	if err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			http.NotFound(w, r)
		case errors.Is(err, errArtTooLarge), errors.Is(err, errArtBroken):
			http.Error(w, "unsupported image", http.StatusUnsupportedMediaType)
		case r.Context().Err() != nil:
			// The client went away; there is nobody to answer.
		default:
			a.l.log.Warn("artwork failed", "key", key, "error", err)
			http.Error(w, "artwork unavailable", http.StatusInternalServerError)
		}
		return
	}
	f, err := os.Open(file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	ctype := "image/jpeg"
	if strings.HasSuffix(file, ".png") {
		ctype = "image/png"
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("ETag", etag)
	h.Set("Cache-Control", cacheForever)
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, f)
}

// etagListed reports whether an If-None-Match header names etag.
func etagListed(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimPrefix(strings.TrimSpace(part), "W/")
		if part == etag || part == "*" {
			return true
		}
	}
	return false
}

// cachePath is where the copy of key at bucket lives. Both parts are checked
// values (hex key, one of artSizes), never raw request text.
func (a *artwork) cachePath(key string, bucket int, ext string) string {
	return filepath.Join(a.dir, key[:2], key+"-"+strconv.Itoa(bucket)+ext)
}

func (a *artwork) cached(key string, bucket int) string {
	for _, ext := range [...]string{".jpg", ".png"} {
		p := a.cachePath(key, bucket, ext)
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p
		}
	}
	return ""
}

// file returns the cached file for key at bucket, building it when missing.
// Concurrent requests for the same image share one build.
func (a *artwork) file(ctx context.Context, key string, bucket int) (string, error) {
	if a.l.closed.Load() {
		return "", ErrClosed
	}
	if p := a.cached(key, bucket); p != "" {
		return p, nil
	}
	id := key + "-" + strconv.Itoa(bucket)
	a.mu.Lock()
	if err, missed := a.misses[key]; missed {
		a.mu.Unlock()
		return "", err
	}
	call, running := a.inflight[id]
	if !running {
		if a.stopped {
			a.mu.Unlock()
			return "", ErrClosed
		}
		call = &artCall{done: make(chan struct{})}
		a.inflight[id] = call
		a.l.wg.Add(1) // under a.mu, so Close cannot be waiting yet (see stop)
		go func() {
			defer a.l.wg.Done()
			// The build belongs to every waiter, so it must not die with the
			// request that happened to start it.
			call.path, call.err = a.build(a.l.ctx, key, bucket)
			a.mu.Lock()
			delete(a.inflight, id)
			if call.err != nil && (errors.Is(call.err, ErrNotFound) || errors.Is(call.err, errArtTooLarge) || errors.Is(call.err, errArtBroken)) {
				a.misses[key] = call.err
			}
			a.mu.Unlock()
			close(call.done)
		}()
	}
	a.mu.Unlock()
	select {
	case <-call.done:
		return call.path, call.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// build makes the cached copy of key at bucket.
func (a *artwork) build(ctx context.Context, key string, bucket int) (string, error) {
	select {
	case a.sem <- struct{}{}:
		defer func() { <-a.sem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	// Another build may have finished while this one waited for a slot.
	if p := a.cached(key, bucket); p != "" {
		return p, nil
	}
	data, err := a.original(ctx, key)
	if err != nil {
		return "", err
	}
	// The size is read from the header first: an image that claims a huge
	// canvas is refused before any pixel buffer exists.
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("%w: %v", errArtBroken, err)
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if cfg.Width <= 0 || cfg.Height <= 0 || pixels > maxArtPixels {
		return "", fmt.Errorf("%w: %dx%d", errArtTooLarge, cfg.Width, cfg.Height)
	}

	longest := max(cfg.Width, cfg.Height)
	if longest <= bucket && (format == "jpeg" || format == "png") {
		// Small enough already: the original bytes are the best quality
		// there is, and they are never enlarged.
		ext := ".jpg"
		if format == "png" {
			ext = ".png"
		}
		return a.store(key, bucket, ext, data)
	}

	if pixels > bigArtPixels {
		a.big.Lock()
		defer a.big.Unlock()
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("%w: %v", errArtBroken, err)
	}
	data = nil // let the encoded bytes go while the pixels are worked on
	w, h := cfg.Width, cfg.Height
	if longest > bucket {
		w = max(1, (w*bucket+longest/2)/longest)
		h = max(1, (h*bucket+longest/2)/longest)
	}
	opaque := true
	if o, ok := src.(interface{ Opaque() bool }); ok {
		opaque = o.Opaque()
	}
	var out bytes.Buffer
	ext := ".jpg"
	if opaque {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		// Catmull-Rom is a bicubic filter whose kernel widens with the
		// reduction, so shrinking averages instead of skipping pixels.
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: 88})
	} else {
		ext = ".png"
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, dst)
	}
	if err != nil {
		return "", fmt.Errorf("library: encode artwork: %w", err)
	}
	return a.store(key, bucket, ext, out.Bytes())
}

// store writes a cache file through a temporary file and a rename, so a
// reader never sees half a file.
func (a *artwork) store(key string, bucket int, ext string, data []byte) (string, error) {
	final := a.cachePath(key, bucket, ext)
	if err := os.MkdirAll(filepath.Dir(final), 0o700); err != nil {
		return "", fmt.Errorf("library: artwork cache: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(final), key+"-*.tmp")
	if err != nil {
		return "", fmt.Errorf("library: artwork cache: %w", err)
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), final)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		// Someone else may have put the file there in the meantime (on
		// Windows a file being read cannot be replaced): that is as good.
		if st, err := os.Stat(final); err == nil && st.Size() > 0 {
			return final, nil
		}
		return "", fmt.Errorf("library: artwork cache: %w", werr)
	}
	return final, nil
}

// original finds the image bytes for key: in a track that embeds the picture
// or in a folder image file. The bytes are hashed again, because files can
// change after a scan; only bytes that really have this key are returned.
func (a *artwork) original(ctx context.Context, key string) ([]byte, error) {
	paths, err := a.sources(ctx, `SELECT path FROM tracks WHERE artwork_key = ? AND art_source = 1 LIMIT 4`, key)
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		t, err := tags.ReadFile(p, tags.Options{Picture: true})
		if err == nil && t.Picture != nil && contentKey(t.Picture.Data) == key {
			return t.Picture.Data, nil
		}
	}
	paths, err = a.sources(ctx, `SELECT image_path FROM folder_art WHERE artwork_key = ? LIMIT 4`, key)
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		if data, err := readImageFile(p); err == nil && contentKey(data) == key {
			return data, nil
		}
	}
	if data := a.outsideOriginal(key); data != nil {
		return data, nil
	}
	return nil, fmt.Errorf("%w: artwork %s", ErrNotFound, key)
}

func (a *artwork) sources(ctx context.Context, query, key string) ([]string, error) {
	rows, err := a.l.query(ctx, query, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("library: artwork source: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// readImageFile reads a folder image, refusing files over maxArtFileBytes.
func readImageFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxArtFileBytes {
		return nil, fmt.Errorf("library: %s is not a usable image file", path)
	}
	return io.ReadAll(io.LimitReader(f, maxArtFileBytes))
}

// artResolver works out the folder image of each folder during a scan and
// keeps the folder_art table in step with the disk.
type artResolver struct {
	l   *Library
	res *walkResult

	mu     sync.Mutex
	stored map[string]storedArt   // folder -> what the last scan recorded
	looked map[string]folderImage // folders outside this walk that were listed for an image
	keys   map[string]string      // image path -> key, hashed during this scan
}

type storedArt struct {
	img folderImage
	key string
}

func newArtResolver(l *Library, res *walkResult) *artResolver {
	return &artResolver{l: l, res: res, stored: map[string]storedArt{}, looked: map[string]folderImage{}, keys: map[string]string{}}
}

func (r *artResolver) loadStored(ctx context.Context) error {
	rows, err := r.l.query(ctx, `SELECT dir, image_path, size, mtime_ns, artwork_key FROM folder_art`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var dir string
		var s storedArt
		if err := rows.Scan(&dir, &s.img.path, &s.img.size, &s.img.mtimeNs, &s.key); err != nil {
			return fmt.Errorf("library: read folder images: %w", err)
		}
		r.stored[dir] = s
	}
	return rows.Err()
}

// image returns the image that applies to tracks in dir: the folder's own,
// or for a disc folder ("Album/CD1") the one of the album folder above it.
func (r *artResolver) image(dir string) folderImage {
	if img, ok := r.res.images[dir]; ok {
		return img
	}
	if !discFolder.MatchString(filepath.Base(dir)) {
		return folderImage{}
	}
	parent := filepath.Dir(dir)
	if img, ok := r.res.images[parent]; ok {
		return img
	}
	if _, walked := r.res.listed[parent]; walked {
		return folderImage{}
	}
	// A scan of only the disc folder did not list the album folder.
	r.mu.Lock()
	defer r.mu.Unlock()
	if img, ok := r.looked[parent]; ok {
		return img
	}
	img := findFolderImage(parent)
	r.looked[parent] = img
	return img
}

// findFolderImage lists dir and returns its best folder image, if any.
func findFolderImage(dir string) folderImage {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return folderImage{}
	}
	best := -1
	var out folderImage
	for _, e := range entries {
		rank := folderImageRank(e.Name())
		if rank < 0 || (best >= 0 && rank >= best) {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, e.Name()))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		best = rank
		out = folderImage{path: filepath.Join(dir, e.Name()), size: info.Size(), mtimeNs: info.ModTime().UnixNano()}
	}
	return out
}

// folderKey returns the artwork key of the folder image for dir, "" when
// there is none. The image is hashed at most once per scan, and not at all
// when the last scan saw the same file.
func (r *artResolver) folderKey(dir string) string {
	return r.keyOf(dir, r.image(dir))
}

func (r *artResolver) keyOf(dir string, img folderImage) string {
	if img.path == "" {
		return ""
	}
	if s, ok := r.stored[dir]; ok && s.img == img {
		return s.key
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if key, ok := r.keys[img.path]; ok {
		return key
	}
	key := ""
	if data, err := readImageFile(img.path); err == nil && len(data) > 0 {
		key = contentKey(data)
	} else if err != nil {
		r.l.log.Debug("folder image cannot be read", "path", img.path, "error", err)
	}
	r.keys[img.path] = key
	return key
}

// reconcile brings folder_art, and the artwork of tracks without embedded
// picture, in line with the folder images the walk found: a cover.jpg that
// was added, replaced or deleted shows up without the tracks being reread.
func (r *artResolver) reconcile(ctx context.Context, cs *changeSet, covered func(string) bool) (changed bool, err error) {
	type change struct {
		dir string
		img folderImage
		key string
	}
	var changes []change
	for dir := range r.res.audio {
		img := r.image(dir)
		s, had := r.stored[dir]
		if (had && s.img == img) || (!had && img.path == "") {
			continue
		}
		key := r.keyOf(dir, img)
		if key == "" {
			img = folderImage{}
			if !had {
				continue
			}
		}
		changes = append(changes, change{dir, img, key})
	}
	// Folders that lost all their tracks no longer need a row.
	for dir := range r.stored {
		if _, ok := r.res.audio[dir]; !ok && covered(dir) {
			changes = append(changes, change{dir: dir})
		}
	}
	for len(changes) > 0 {
		n := min(len(changes), batchSize)
		batch := changes[:n]
		changes = changes[n:]
		err := r.l.write(ctx, func(w *wtx) error {
			for _, c := range batch {
				source := artFolder
				if c.key == "" {
					source = artNone
				}
				res, err := w.exec(`UPDATE tracks SET artwork_key = ?, art_source = ? WHERE dir = ? AND art_source != 1 AND artwork_key != ?`,
					c.key, source, c.dir, c.key)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					changed = true
					rows, err := w.query(`SELECT DISTINCT album_id FROM tracks WHERE dir = ?`, c.dir)
					if err != nil {
						return err
					}
					for rows.Next() {
						var id int64
						if err := rows.Scan(&id); err != nil {
							rows.Close()
							return err
						}
						cs.albums[id] = struct{}{}
					}
					if err := rows.Close(); err != nil {
						return err
					}
				}
				if c.key == "" {
					_, err = w.exec(`DELETE FROM folder_art WHERE dir = ?`, c.dir)
				} else {
					_, err = w.exec(`INSERT INTO folder_art (dir, image_path, size, mtime_ns, artwork_key) VALUES (?, ?, ?, ?, ?)
						ON CONFLICT (dir) DO UPDATE SET image_path = excluded.image_path, size = excluded.size,
							mtime_ns = excluded.mtime_ns, artwork_key = excluded.artwork_key`,
						c.dir, c.img.path, c.img.size, c.img.mtimeNs, c.key)
				}
				if err != nil {
					return err
				}
			}
			return w.refresh(cs)
		})
		if err != nil {
			return changed, err
		}
	}
	return changed, nil
}
