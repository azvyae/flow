package ui

import (
	"context"
	"fmt"
	"image"
	_ "image/jpeg" // artwork formats
	_ "image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/azvyae/flow/internal/core"
)

// artBudget bounds the decoded covers kept in memory.
const artBudget = 24 << 20

type artEntry struct {
	img  paint.ImageOp
	size image.Point
	ok   bool
	seen int
	born time.Time
	cost int
}

// artwork loads covers in the background and forgets the least recently
// shown ones. Spotify's images are only ever held in memory.
type artwork struct {
	u       *UI
	entries map[string]*artEntry
	cost    int
	slots   chan struct{}
	client  http.Client
}

func newArtwork(u *UI) *artwork {
	return &artwork{u: u, entries: map[string]*artEntry{}, slots: make(chan struct{}, 4), client: http.Client{Timeout: 20 * time.Second}}
}

func (a *artwork) clear() {
	a.entries = map[string]*artEntry{}
	a.cost = 0
}

// get returns the cover for url at about px pixels, or nil while it loads.
func (a *artwork) get(url string, px int) *artEntry {
	// A short ladder of sizes lets neighbouring views share covers.
	for _, step := range []int{64, 128, 256, 512, 1024} {
		if px <= step || step == 1024 {
			px = step
			break
		}
	}
	key := fmt.Sprintf("%s@%d", url, px)
	if strings.HasPrefix(url, "http") {
		key = url
	}
	e := a.entries[key]
	if e == nil {
		e = &artEntry{seen: a.u.frame}
		a.entries[key] = e
		go a.fetch(key, url, px, e)
	}
	e.seen = a.u.frame
	if !e.ok {
		return nil
	}
	return e
}

func (a *artwork) fetch(key, url string, px int, e *artEntry) {
	a.slots <- struct{}{}
	defer func() { <-a.slots }()
	img, err := a.read(url, px)
	if err != nil {
		return // the placeholder stays
	}
	op := paint.NewImageOp(img)
	op.Filter = paint.FilterLinear
	a.u.post(func() {
		if a.entries[key] != e {
			return
		}
		e.img, e.size, e.ok, e.born = op, img.Bounds().Size(), true, time.Now()
		e.cost = e.size.X * e.size.Y * 4
		a.cost += e.cost
	})
}

func (a *artwork) read(url string, px int) (image.Image, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var src io.ReadCloser
	if key, ok := strings.CutPrefix(url, "/artwork/"); ok {
		path, err := a.u.b.Artwork(ctx, key, px)
		if err != nil {
			return nil, err
		}
		if src, err = os.Open(path); err != nil {
			return nil, err
		}
	} else {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		res, err := a.client.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			return nil, fmt.Errorf("artwork: %s", res.Status)
		}
		src = res.Body
	}
	defer src.Close()
	img, _, err := image.Decode(io.LimitReader(src, 32<<20))
	return img, err
}

// trim drops covers that were not on screen lately once over budget.
func (a *artwork) trim() {
	for a.cost > artBudget {
		var oldest string
		seen := a.u.frame - 1
		for k, e := range a.entries {
			if e.ok && e.seen < seen {
				oldest, seen = k, e.seen
			}
		}
		if oldest == "" {
			return
		}
		a.cost -= a.entries[oldest].cost
		delete(a.entries, oldest)
	}
}

// cover draws artwork in r. Spotify's covers keep their shape and get the
// small corner radius its guidelines ask for; nothing is drawn over them.
func (u *UI) cover(gtx C, r image.Rectangle, url string, source core.Source, placeholder string) {
	rad := gtx.Dp(radiusS)
	if r.Dx() < gtx.Dp(60) || source == core.SourceSpotify {
		rad = gtx.Dp(4)
	}
	if r.Dx() > gtx.Dp(160) && source == core.SourceSpotify {
		rad = gtx.Dp(8)
	}
	var e *artEntry
	if url != "" {
		e = u.art.get(url, r.Dx())
	}
	if e == nil {
		fillRound(gtx.Ops, u.th.fill2, r, rad)
		size := unit.Dp(float32(r.Dx()) / gtx.Metric.PxPerDp * 0.38)
		u.icon(gtx, r, placeholder, size, u.th.text3)
		return
	}
	k := 1.0
	if d := time.Since(e.born).Seconds(); d < 0.18 && !u.reduced && source != core.SourceSpotify {
		k = d / 0.18
		fillRound(gtx.Ops, u.th.fill2, r, rad)
		gtx.Execute(op.InvalidateCmd{})
	}
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	// Fit inside the square; square covers fill it.
	s := min(float32(r.Dx())/float32(e.size.X), float32(r.Dy())/float32(e.size.Y))
	w, h := int(float32(e.size.X)*s+.5), int(float32(e.size.Y)*s+.5)
	defer op.Offset(image.Pt((r.Dx()-w)/2, (r.Dy()-h)/2)).Push(gtx.Ops).Pop()
	defer clip.UniformRRect(image.Rect(0, 0, w, h), rad).Push(gtx.Ops).Pop()
	defer paint.PushOpacity(gtx.Ops, float32(k)).Pop()
	defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(s, s))).Push(gtx.Ops).Pop()
	e.img.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
