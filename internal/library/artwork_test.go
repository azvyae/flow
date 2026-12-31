package library

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/library/tags/tagtest"
)

// gradient returns a w by h image with detail in it, so that resizing has
// something to get wrong.
func gradient(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8((x ^ y) & 0xFF), 255})
		}
	}
	return img
}

func encodePNG(img image.Image) []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func get(t *testing.T, h http.Handler, url string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, url, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeSize(t *testing.T, body []byte) (int, int, string) {
	t.Helper()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("response is not an image: %v", err)
	}
	return cfg.Width, cfg.Height, format
}

func TestArtworkHandler(t *testing.T) {
	e := newEnv(t)
	// Put the fine detail in luminance so the check measures resizing without
	// the color loss from JPEG's 4:2:0 chroma subsampling.
	src := image.NewGray(image.Rect(0, 0, 1500, 1000))
	for y := range src.Bounds().Dy() {
		for x := range src.Bounds().Dx() {
			src.SetGray(x, y, color.Gray{Y: uint8((x ^ y) & 0xFF)})
		}
	}
	big := encodePNG(src)
	e.album("A/Big", "A", "Big", 3, func(i int, s *tagtest.Spec) { s.Picture = big })
	e.album("A/Small", "A", "Small", 1, func(i int, s *tagtest.Spec) { s.Picture = red }) // 40x40 JPEG
	// Transparent picture: must stay a PNG.
	alpha := image.NewNRGBA(image.Rect(0, 0, 300, 300))
	for i := 0; i < 300; i++ {
		alpha.Set(i, i, color.NRGBA{255, 0, 0, 128})
	}
	e.album("A/Alpha", "A", "Alpha", 1, func(i int, s *tagtest.Spec) { s.Picture = encodePNG(alpha) })
	// No embedded picture: the folder image is used, whatever its case.
	e.album("A/Folder", "A", "Folder", 2)
	e.put("A/Folder/Cover.JPG", blue)
	e.put("A/Folder/front.png", encodePNG(gradient(10, 10))) // lower priority than cover
	// No picture at all.
	e.album("A/None", "A", "None", 1)
	e.scan()
	h := e.lib.ArtworkHandler()

	bigAlbum := e.albumByTitle("Big")
	url := bigAlbum.ArtworkURL
	if !strings.HasPrefix(url, "/artwork/") || len(url) != len("/artwork/")+32 {
		t.Fatalf("artwork URL %q", url)
	}
	// One picture, one key: the tracks of an album share it.
	for _, tr := range bigAlbum.Tracks {
		if tr.ArtworkURL != url {
			t.Fatalf("track artwork %q, album %q", tr.ArtworkURL, url)
		}
	}
	if none := e.albumByTitle("None"); none.ArtworkURL != "" || none.Tracks[0].ArtworkURL != "" {
		t.Fatalf("album without picture has URL %q", none.ArtworkURL)
	}

	// Sizes are rounded up to 64, 128, 256, 512, 1024; the long side gets
	// the size and the shape is kept.
	for _, c := range []struct {
		s    string
		w, h int
	}{
		{"1", 64, 43}, {"64", 64, 43}, {"65", 128, 85}, {"200", 256, 171}, {"256", 256, 171},
		{"400", 512, 341}, {"1000", 1024, 683}, {"99999", 1024, 683}, {"", 512, 341}, {"abc", 512, 341}, {"-5", 512, 341},
	} {
		rec := get(t, h, url+"?s="+c.s)
		if rec.Code != http.StatusOK {
			t.Fatalf("s=%s: status %d: %s", c.s, rec.Code, rec.Body.String())
		}
		w, hgt, format := decodeSize(t, rec.Body.Bytes())
		if w != c.w || hgt != c.h || format != "jpeg" {
			t.Errorf("s=%s: %dx%d %s, want %dx%d jpeg", c.s, w, hgt, format, c.w, c.h)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Errorf("s=%s: Cache-Control %q", c.s, got)
		}
		if rec.Header().Get("Content-Type") != "image/jpeg" || rec.Header().Get("ETag") == "" {
			t.Errorf("s=%s: headers %v", c.s, rec.Header())
		}
	}

	// Good downscaling: the 64-pixel copy must look like the original, not
	// like every twentieth pixel of it. Compare against a box average.
	small, _, err := image.Decode(bytes.NewReader(get(t, h, url+"?s=64").Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var diff int
	for y := 0; y < 43; y++ {
		for x := 0; x < 64; x++ {
			var sum, count int
			for sy := y * 1000 / 43; sy < (y+1)*1000/43; sy++ {
				for sx := x * 1500 / 64; sx < (x+1)*1500/64; sx++ {
					sum += int(src.GrayAt(sx, sy).Y)
					count++
				}
			}
			gray := color.GrayModel.Convert(small.At(x, y)).(color.Gray)
			diff += abs(int(gray.Y) - sum/count)
		}
	}
	if avg := float64(diff) / (64 * 43); avg > 6 {
		t.Errorf("downscaled picture differs from the area average by %.1f gray levels", avg)
	}

	// Never upscaled: a 40x40 picture stays 40x40 at every size, and its
	// bytes are passed through untouched.
	smallURL := e.albumByTitle("Small").ArtworkURL
	for _, s := range []string{"64", "1024"} {
		rec := get(t, h, smallURL+"?s="+s)
		if w, hgt, _ := decodeSize(t, rec.Body.Bytes()); w != 40 || hgt != 40 {
			t.Errorf("small picture at s=%s is %dx%d", s, w, hgt)
		}
		if !bytes.Equal(rec.Body.Bytes(), red) {
			t.Errorf("small picture at s=%s was re-encoded", s)
		}
	}

	// Transparency survives as PNG.
	rec := get(t, h, e.albumByTitle("Alpha").ArtworkURL+"?s=128")
	if w, _, format := decodeSize(t, rec.Body.Bytes()); format != "png" || w != 128 || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("transparent picture: %d px %s (%s)", w, format, rec.Header().Get("Content-Type"))
	}

	// Folder image, found whatever the case of its name.
	folderAlbum := e.albumByTitle("Folder")
	if folderAlbum.ArtworkURL == "" || folderAlbum.Tracks[1].ArtworkURL != folderAlbum.ArtworkURL {
		t.Fatalf("folder image not used: %q", folderAlbum.ArtworkURL)
	}
	if rec := get(t, h, folderAlbum.ArtworkURL+"?s=64"); !bytes.Equal(rec.Body.Bytes(), blue) {
		t.Errorf("folder image: status %d, %d bytes", rec.Code, rec.Body.Len())
	}

	// ETag and conditional requests.
	rec = get(t, h, url+"?s=256")
	etag := rec.Header().Get("ETag")
	if not := get(t, h, url+"?s=256", "If-None-Match", etag); not.Code != http.StatusNotModified || not.Body.Len() != 0 {
		t.Errorf("conditional request: status %d, %d bytes", not.Code, not.Body.Len())
	}
	if other := get(t, h, url+"?s=64", "If-None-Match", etag); other.Code != http.StatusOK {
		t.Errorf("another size with the tag of this one: status %d", other.Code)
	}
	if get(t, h, url+"?s=64").Header().Get("ETag") == etag {
		t.Error("two sizes share an ETag")
	}
	// Range requests work (the webview uses them for large media).
	if part := get(t, h, url+"?s=256", "Range", "bytes=0-9"); part.Code != http.StatusPartialContent || part.Body.Len() != 10 {
		t.Errorf("range request: status %d, %d bytes", part.Code, part.Body.Len())
	}
	// Any prefix in front of the key is fine: the app mounts the handler.
	if rec := get(t, h, "/assets"+url+"?s=64"); rec.Code != http.StatusOK {
		t.Errorf("prefixed path: status %d", rec.Code)
	}
	head := httptest.NewRecorder()
	h.ServeHTTP(head, httptest.NewRequest(http.MethodHead, url+"?s=64", nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
		t.Errorf("HEAD: status %d, %d bytes", head.Code, head.Body.Len())
	}
	post := httptest.NewRecorder()
	h.ServeHTTP(post, httptest.NewRequest(http.MethodPost, url, nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", post.Code)
	}

	// The cache: files in CacheDir, reused afterwards even when the source
	// is gone, and rebuilt from the source when the cache is wiped.
	cached, _ := filepath.Glob(filepath.Join(e.cache, "artwork", "*", "*"))
	if len(cached) < 8 {
		t.Fatalf("only %d files in the cache", len(cached))
	}
	for _, f := range cached {
		if strings.HasSuffix(f, ".tmp") {
			t.Errorf("temporary file left behind: %s", f)
		}
	}
	if err := os.RemoveAll(filepath.Join(e.cache, "artwork")); err != nil {
		t.Fatal(err)
	}
	if rec := get(t, h, url+"?s=64"); rec.Code != http.StatusOK {
		t.Fatalf("after wiping the cache: status %d", rec.Code)
	}
	if err := os.RemoveAll(filepath.Join(e.music, "A", "Big")); err != nil {
		t.Fatal(err)
	}
	if rec := get(t, h, url+"?s=64"); rec.Code != http.StatusOK {
		t.Errorf("cached size without source: status %d", rec.Code)
	}
	if rec := get(t, h, url+"?s=128"); rec.Code != http.StatusNotFound {
		t.Errorf("uncached size without source: status %d", rec.Code)
	}
	if rec := get(t, h, url+"?s=128"); rec.Header().Get("Cache-Control") != "" {
		t.Errorf("an error response is cacheable: %q", rec.Header().Get("Cache-Control"))
	}

	// ArtworkFile gives the same cache file to callers that need a path.
	path, err := e.lib.ArtworkFile(context.Background(), smallURL, 300)
	if err != nil || !strings.HasPrefix(path, e.cache) || !strings.HasSuffix(path, "-512.jpg") {
		t.Errorf("ArtworkFile: %q, %v", path, err)
	}
}

func TestArtworkRejectsBadRequestsAndImages(t *testing.T) {
	e := newEnv(t)
	// A PNG header that claims 30000 x 30000 pixels with no data behind it:
	// it must be refused from the header, before anything is decoded.
	huge := fakePNGHeader(30000, 30000)
	e.album("A/Huge", "A", "Huge", 1, func(i int, s *tagtest.Spec) { s.Picture = huge })
	e.album("A/Broken", "A", "Broken", 1, func(i int, s *tagtest.Spec) { s.Picture = []byte("\x89PNG\r\n\x1a\nthis is not a picture") })
	secret := filepath.Join(filepath.Dir(e.music), "secret.jpg")
	e.put(secret, red)
	e.scan()
	h := e.lib.ArtworkHandler()

	for _, title := range []string{"Huge", "Broken"} {
		url := e.albumByTitle(title).ArtworkURL
		if url == "" {
			t.Fatalf("%s: no artwork key", title)
		}
		for i := 0; i < 2; i++ { // the second time comes from the list of known failures
			if rec := get(t, h, url+"?s=64"); rec.Code != http.StatusUnsupportedMediaType {
				t.Errorf("%s: status %d", title, rec.Code)
			}
		}
	}

	// Nothing but a 32-digit hex key reaches the file system.
	key := contentKey(red)
	for _, path := range []string{
		"/artwork/", "/artwork", "/", "/artwork/..", "/artwork/../../secret.jpg", "/artwork/..%2f..%2fsecret.jpg",
		"/artwork/%2e%2e/%2e%2e/secret.jpg", "/artwork/" + key + "/../../secret.jpg", "/artwork/" + strings.ToUpper(key),
		"/artwork/" + key + ".jpg", "/artwork/" + key[:31], "/artwork/" + key + "0", "/artwork/" + key[:30] + "/x",
		"/artwork/" + strings.Repeat("z", 32), "/artwork/" + key[:16] + "%00" + key[17:], "/artwork/..\\..\\secret.jpg",
		"/artwork/" + strings.Repeat("0", 32), // well-formed, unknown
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = path
		if i := strings.Index(path, "%"); i >= 0 {
			req.URL.RawPath = path
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%q: status %d, want 404", path, rec.Code)
		}
		if bytes.Contains(rec.Body.Bytes(), red[:20]) {
			t.Errorf("%q: served a file from outside the cache", path)
		}
	}
	// Nothing was written outside the cache folder either.
	if entries, _ := os.ReadDir(filepath.Dir(e.music)); len(entries) != 4 {
		t.Errorf("unexpected files next to the cache: %v", entries)
	}
	if _, err := e.lib.ArtworkFile(context.Background(), "../../secret", 64); err == nil {
		t.Error("ArtworkFile accepted a path")
	}
}

// fakePNGHeader builds the signature and IHDR chunk of a PNG of the given
// size, with a correct checksum, and nothing else.
func fakePNGHeader(w, h uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6 // 8 bits, RGBA
	out := []byte("\x89PNG\r\n\x1a\n")
	out = binary.BigEndian.AppendUint32(out, 13)
	chunk := append([]byte("IHDR"), ihdr...)
	out = append(out, chunk...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(chunk))
}

// Many requests for the same uncached picture must build it once, and
// requests for different pictures must all be answered.
func TestArtworkConcurrentRequests(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 6; i++ {
		pic := encodePNG(gradient(600+i*10, 600))
		e.album("A/"+string(rune('a'+i)), "A", "Album "+string(rune('a'+i)), 1, func(_ int, s *tagtest.Spec) { s.Picture = pic })
	}
	e.scan()
	h := e.lib.ArtworkHandler()
	var urls []string
	for _, a := range e.albums(core.ListQuery{}) {
		urls = append(urls, a.ArtworkURL)
	}
	var wg sync.WaitGroup
	for i := 0; i < 48; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := get(t, h, urls[i%len(urls)]+"?s=128"); rec.Code != http.StatusOK {
				t.Errorf("status %d", rec.Code)
			}
		}()
	}
	wg.Wait()
	files, _ := filepath.Glob(filepath.Join(e.cache, "artwork", "*", "*"))
	if len(files) != len(urls) {
		t.Errorf("%d cache files for %d pictures", len(files), len(urls))
	}
}

// A cover.jpg that is added, replaced or deleted after the tracks were
// indexed is picked up by the next scan without rereading a single track.
func TestFolderImageChanges(t *testing.T) {
	e := newEnv(t)
	e.album("A/Album", "A", "Album", 2)
	e.album("A/Box/CD1", "A", "Box", 1)
	e.scan()
	if url := e.albumByTitle("Album").ArtworkURL; url != "" {
		t.Fatalf("artwork before any image: %q", url)
	}
	probes := e.prober.calls.Load()

	e.put("A/Album/folder.jpg", red)
	e.put("A/Box/cover.png", encodePNG(gradient(20, 20))) // the album folder above the disc folder
	e.scan()
	first := e.albumByTitle("Album")
	if first.ArtworkURL != "/artwork/"+contentKey(red) || first.Tracks[0].ArtworkURL != first.ArtworkURL {
		t.Fatalf("after adding folder.jpg: %q", first.ArtworkURL)
	}
	if e.albumByTitle("Box").ArtworkURL == "" {
		t.Fatal("disc folder did not get the album folder's image")
	}

	e.put("A/Album/cover.jpg", blue) // outranks folder.jpg
	e.scan()
	if got := e.albumByTitle("Album").ArtworkURL; got != "/artwork/"+contentKey(blue) {
		t.Fatalf("after adding cover.jpg: %q", got)
	}

	_ = removeFile(e, "A/Album/cover.jpg")
	_ = removeFile(e, "A/Album/folder.jpg")
	e.scan()
	if got := e.albumByTitle("Album").ArtworkURL; got != "" {
		t.Fatalf("after deleting the images: %q", got)
	}
	if got := e.prober.calls.Load(); got != probes {
		t.Fatalf("%d tracks were reread for image changes", got-probes)
	}

	// An embedded picture wins over the folder image.
	e.put("A/Album/cover.jpg", blue)
	e.write("A/Album/01.flac", tagtest.Spec{Title: "Album Song 1", Artists: []string{"A"}, Album: "Album", AlbumArtists: []string{"A"}, Track: 1, Picture: red})
	e.scan()
	a := e.albumByTitle("Album")
	if a.Tracks[0].ArtworkURL != "/artwork/"+contentKey(red) || a.Tracks[1].ArtworkURL != "/artwork/"+contentKey(blue) || a.ArtworkURL != a.Tracks[0].ArtworkURL {
		t.Fatalf("embedded %q, folder %q, album %q", a.Tracks[0].ArtworkURL, a.Tracks[1].ArtworkURL, a.ArtworkURL)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
