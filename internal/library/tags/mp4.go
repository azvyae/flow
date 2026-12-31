package tags

import (
	"errors"
	"unicode/utf16"
)

var errBadMP4 = errors.New("malformed MP4 atom")

// atom is one MP4 box: its type and where its content starts and ends.
type atom struct {
	kind      string
	body, end int64
}

// atomAt reads the box header at off inside a parent that ends at limit.
func (s *source) atomAt(off, limit int64) (atom, error) {
	if off+8 > limit {
		return atom{}, errBadMP4
	}
	h, err := s.view(off, 8)
	if err != nil {
		return atom{}, err
	}
	size := int64(be32(h))
	a := atom{kind: string(h[4:8]), body: off + 8}
	switch size {
	case 0: // runs to the end of the parent
		a.end = limit
	case 1: // 64-bit size follows
		if off+16 > limit {
			return atom{}, errBadMP4
		}
		h, err = s.view(off+8, 8)
		if err != nil {
			return atom{}, err
		}
		big := be64(h)
		if big < 16 || big > uint64(limit-off) {
			return atom{}, errBadMP4
		}
		a.body, a.end = off+16, off+int64(big)
	default:
		if size < 8 || size > limit-off {
			return atom{}, errBadMP4
		}
		a.end = off + size
	}
	return a, nil
}

// children calls fn for each box between from and to until fn returns false.
// A broken box ends the walk quietly: what was read before it still counts.
func (s *source) children(from, to int64, fn func(atom) bool) {
	for off, n := from, 0; off+8 <= to && n < 100000; n++ {
		a, err := s.atomAt(off, to)
		if err != nil {
			return
		}
		if !fn(a) {
			return
		}
		off = a.end
	}
}

// readMP4 finds the iTunes metadata list (moov/udta/meta/ilst, or moov/meta)
// and reads its items. The audio data and sample tables are never loaded.
func readMP4(s *source, t *Tags, opt Options) error {
	found := false
	var walk func(from, to int64, depth int)
	walk = func(from, to int64, depth int) {
		s.children(from, to, func(a atom) bool {
			switch a.kind {
			case "moov", "udta":
				if depth < 4 {
					walk(a.body, a.end, depth+1)
				}
			case "meta":
				// "meta" is a full box (four bytes of version and flags) in
				// MP4 but a plain box in some QuickTime files. A box header
				// right at the start means the plain form.
				body := a.body
				if h, err := s.view(body, int(min(a.end-body, 8))); err == nil && len(h) == 8 {
					if k := string(h[4:8]); k != "hdlr" && k != "ilst" && k != "free" && k != "keys" {
						body += 4
					}
				}
				if depth < 4 {
					walk(body, a.end, depth+1)
				}
			case "ilst":
				found = true
				readIlst(s, a, t, opt)
			}
			return !found
		})
	}
	// Top level: every box header is checked, so a file that only looks like
	// MP4 at the start fails here instead of being read as tagless.
	sawMoov := false
	for off := int64(0); off+8 <= s.size; {
		a, err := s.atomAt(off, s.size)
		if err != nil {
			if sawMoov {
				return nil
			}
			return err
		}
		if a.kind == "moov" {
			sawMoov = true
			walk(a.body, a.end, 1)
			if found {
				return nil
			}
		}
		off = a.end
	}
	return nil
}

// readIlst reads the metadata items. Each item holds one or more "data"
// boxes; several of them are several values.
func readIlst(s *source, ilst atom, t *Tags, opt Options) {
	s.children(ilst.body, ilst.end, func(item atom) bool {
		switch item.kind {
		case "\xa9nam", "\xa9ART", "aART", "\xa9alb", "\xa9day", "\xa9gen", "gnre", "trkn", "disk", "cpil":
			var vals [][]byte
			var kinds []uint32
			s.children(item.body, item.end, func(d atom) bool {
				n := d.end - d.body
				if d.kind != "data" || n < 8 || n > 1<<20 {
					return true
				}
				b, err := s.read(d.body, int(n))
				if err != nil {
					return false
				}
				kinds = append(kinds, be32(b)&0x00FFFFFF)
				vals = append(vals, b[8:])
				return true
			})
			if len(vals) > 0 {
				applyMP4Item(item.kind, kinds, vals, t)
			}
		case "covr":
			s.children(item.body, item.end, func(d atom) bool {
				n := d.end - d.body
				if d.kind != "data" || n <= 8 || !t.wantsPicture(opt) || n-8 > int64(opt.maxPicture()) {
					return true
				}
				b, err := s.read(d.body+8, int(n-8))
				if err != nil {
					return false
				}
				// MP4 has no picture types: the first cover is the front.
				t.setPicture(&Picture{MIME: sniffImage(b), Data: b}, true)
				return false
			})
		}
		return true
	})
}

func applyMP4Item(kind string, kinds []uint32, vals [][]byte, t *Tags) {
	str := func(i int) string {
		if kinds[i] == 2 { // UTF-16, rare
			u := make([]uint16, len(vals[i])/2)
			for j := range u {
				u[j] = be16(vals[i][2*j:])
			}
			return string(utf16.Decode(u))
		}
		return text(vals[i])
	}
	all := func() []string {
		out := make([]string, 0, len(vals))
		for i := range vals {
			out = append(out, str(i))
		}
		return out
	}
	v := vals[0]
	switch kind {
	case "\xa9nam":
		t.Title = str(0)
	case "\xa9ART":
		t.Artists = all()
	case "aART":
		t.AlbumArtists = all()
	case "\xa9alb":
		t.Album = str(0)
	case "\xa9day":
		t.Date = str(0)
	case "\xa9gen":
		t.Genres = all()
	case "gnre": // ID3v1 genre number plus one
		if len(t.Genres) == 0 && len(v) >= 2 {
			if g := genreName(int(be16(v)) - 1); g != "" {
				t.Genres = []string{g}
			}
		}
	case "trkn":
		if len(v) >= 6 {
			t.Track, t.TrackTotal = int(be16(v[2:])), int(be16(v[4:]))
		} else if len(v) >= 4 {
			t.Track = int(be16(v[2:]))
		}
	case "disk":
		if len(v) >= 6 {
			t.Disc, t.DiscTotal = int(be16(v[2:])), int(be16(v[4:]))
		} else if len(v) >= 4 {
			t.Disc = int(be16(v[2:]))
		}
	case "cpil":
		t.Compilation = len(v) >= 1 && v[len(v)-1] != 0
	}
}
