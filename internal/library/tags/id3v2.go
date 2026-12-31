package tags

import (
	"bytes"
	"compress/zlib"
	"errors"
	"io"
	"strings"
	"unicode/utf16"
)

var errBadID3 = errors.New("malformed ID3v2 tag")

// readID3v2 parses the ID3v2 tag at off and returns the offset just after it.
// Versions 2.2, 2.3 and 2.4 are understood. A tag over maxTagBytes is skipped
// (its end is still returned) rather than loaded.
func readID3v2(s *source, off int64, opt Options) (end int64, t *Tags, err error) {
	h, err := s.view(off, 10)
	if err != nil {
		return 0, nil, err
	}
	if string(h[:3]) != "ID3" || h[3] == 0xFF || h[4] == 0xFF || h[6]|h[7]|h[8]|h[9] >= 0x80 {
		return 0, nil, errBadID3
	}
	version, flags := h[3], h[5]
	size := int64(synchsafe(h[6:10]))
	end = off + 10 + size
	if version == 4 && flags&0x10 != 0 {
		end += 10 // footer
	}
	if off+10+size > s.size {
		return 0, nil, io.ErrUnexpectedEOF
	}
	t = &Tags{}
	if version < 2 || version > 4 || size > maxTagBytes {
		return end, t, nil
	}
	body, err := s.read(off+10, int(size))
	if err != nil {
		return 0, nil, err
	}
	// Before 2.4 unsynchronisation covers the whole tag; 2.4 applies it per
	// frame and the tag flag only says that every frame uses it.
	if flags&0x80 != 0 && version < 4 {
		body = removeUnsync(body)
	}
	if flags&0x40 != 0 && version >= 3 {
		if len(body) < 4 {
			return end, t, nil
		}
		var ext int
		if version == 4 {
			ext = int(synchsafe(body[:4])) // includes its own four bytes
		} else {
			ext = int(be32(body[:4])) + 4
		}
		if ext < 4 || ext > len(body) {
			return end, t, nil
		}
		body = body[ext:]
	}
	parseID3Frames(body, version, flags&0x80 != 0, t, opt)
	return end, t, nil
}

func synchsafe(b []byte) uint32 {
	return uint32(b[0]&0x7F)<<21 | uint32(b[1]&0x7F)<<14 | uint32(b[2]&0x7F)<<7 | uint32(b[3]&0x7F)
}

func removeUnsync(b []byte) []byte {
	if !bytes.Contains(b, []byte{0xFF, 0x00}) {
		return b
	}
	return bytes.ReplaceAll(b, []byte{0xFF, 0x00}, []byte{0xFF})
}

func validFrameID(id []byte) bool {
	for _, c := range id {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// frameEndsCleanly reports whether a frame ending at pos is followed by the
// end of the tag, padding or another frame header. It decides between the two
// readings of an ambiguous 2.4 frame size.
func frameEndsCleanly(body []byte, pos int) bool {
	if pos == len(body) {
		return true
	}
	if pos < 0 || pos > len(body) {
		return false
	}
	if body[pos] == 0 {
		return true
	}
	return pos+10 <= len(body) && validFrameID(body[pos:pos+4])
}

func parseID3Frames(body []byte, version byte, tagUnsync bool, t *Tags, opt Options) {
	var year, dayMonth string // 2.3 keeps the date in TYER + TDAT
	var userAlbumArtists []string
	idLen, headLen := 4, 10
	if version == 2 {
		idLen, headLen = 3, 6
	}
	for pos := 0; pos+headLen <= len(body); {
		id := body[pos : pos+idLen]
		if id[0] == 0 {
			break // padding
		}
		if !validFrameID(id) {
			break
		}
		var size int
		var fflags uint16
		switch version {
		case 2:
			size = int(be24(body[pos+3:]))
		case 3:
			size = int(be32(body[pos+4:]))
			fflags = be16(body[pos+8:])
		default:
			raw := body[pos+4 : pos+8]
			size = int(synchsafe(raw))
			// Old iTunes versions wrote plain 32-bit sizes into 2.4 tags. The
			// two readings differ only from 128 bytes up; take the one after
			// which the tag still makes sense.
			if plain := int(be32(raw)); plain != size {
				if raw[0]|raw[1]|raw[2]|raw[3] >= 0x80 || (!frameEndsCleanly(body, pos+10+size) && frameEndsCleanly(body, pos+10+plain)) {
					size = plain
				}
			}
			fflags = be16(body[pos+8:])
		}
		if size < 0 || pos+headLen+size > len(body) {
			break
		}
		data := body[pos+headLen : pos+headLen+size]
		pos += headLen + size
		if size == 0 {
			continue
		}

		name := string(id)
		if version == 2 {
			name = id3v22Names[name]
			if name == "" {
				continue
			}
		}
		if !wantedFrame(name) {
			continue
		}
		if name == "APIC" && !t.wantsPicture(opt) {
			continue
		}
		data, ok := decodeFrameBody(data, version, fflags, tagUnsync)
		if !ok || len(data) == 0 {
			continue
		}

		switch name {
		case "APIC":
			readAPIC(data, version, t, opt)
		case "TXXX":
			// User text: a description, then the value. ffmpeg and some
			// taggers keep the compilation flag and the album artist here.
			desc, rest := decodeID3String(data[0], data[1:])
			vals := decodeID3Text(data[0], rest)
			if len(vals) == 0 {
				continue
			}
			switch strings.ToUpper(desc) {
			case "COMPILATION", "ITUNESCOMPILATION", "TCMP": // ffmpeg writes TXXX:TCMP into 2.4 tags
				if isTrue(vals[0]) {
					t.Compilation = true
				}
			case "ALBUM ARTIST", "ALBUMARTIST":
				userAlbumArtists = vals
			}
		default:
			vals := decodeID3Text(data[0], data[1:])
			if len(vals) == 0 {
				continue
			}
			switch name {
			case "TIT2":
				if t.Title == "" {
					t.Title = vals[0]
				}
			case "TPE1":
				if len(t.Artists) == 0 {
					t.Artists = vals
				}
			case "TPE2":
				if len(t.AlbumArtists) == 0 {
					t.AlbumArtists = vals
				}
			case "TALB":
				if t.Album == "" {
					t.Album = vals[0]
				}
			case "TRCK":
				if t.Track == 0 {
					t.Track, t.TrackTotal = parsePair(vals[0])
				}
			case "TPOS":
				if t.Disc == 0 {
					t.Disc, t.DiscTotal = parsePair(vals[0])
				}
			case "TDRC":
				t.Date = vals[0]
			case "TDRL":
				if t.Date == "" {
					t.Date = vals[0]
				}
			case "TYER":
				year = vals[0]
			case "TDAT":
				dayMonth = vals[0]
			case "TDOR", "TORY":
				if t.OriginalDate == "" {
					t.OriginalDate = vals[0]
				}
			case "TCON":
				if len(t.Genres) == 0 {
					for _, v := range vals {
						t.Genres = append(t.Genres, id3Genres(v)...)
					}
				}
			case "TCMP":
				if isTrue(vals[0]) {
					t.Compilation = true
				}
			}
		}
	}
	if len(t.AlbumArtists) == 0 {
		t.AlbumArtists = userAlbumArtists
	}
	if t.Date == "" && year != "" {
		t.Date = year
		// TDAT is DDMM; with a four-digit year it makes a full ISO date.
		if len(dayMonth) == 4 && len(year) == 4 && atoiLoose(dayMonth) > 0 {
			t.Date = year + "-" + dayMonth[2:] + "-" + dayMonth[:2]
		}
	}
}

// id3v22Names maps the three-letter frames of ID3v2.2 to their later names.
var id3v22Names = map[string]string{
	"TT2": "TIT2", "TP1": "TPE1", "TP2": "TPE2", "TAL": "TALB", "TRK": "TRCK",
	"TPA": "TPOS", "TYE": "TYER", "TDA": "TDAT", "TOR": "TORY", "TCO": "TCON",
	"TCP": "TCMP", "TXX": "TXXX", "PIC": "APIC",
}

func wantedFrame(name string) bool {
	switch name {
	case "TIT2", "TPE1", "TPE2", "TALB", "TRCK", "TPOS", "TDRC", "TDRL", "TYER",
		"TDAT", "TDOR", "TORY", "TCON", "TCMP", "TXXX", "APIC":
		return true
	}
	return false
}

// decodeFrameBody undoes the per-frame transformations (unsynchronisation,
// compression, the group and length prefixes). Encrypted frames are dropped.
func decodeFrameBody(data []byte, version byte, fflags uint16, tagUnsync bool) ([]byte, bool) {
	switch version {
	case 3:
		const compressed, encrypted, grouped = 0x0080, 0x0040, 0x0020
		if fflags&encrypted != 0 {
			return nil, false
		}
		var inflated int
		if fflags&compressed != 0 {
			if len(data) < 4 {
				return nil, false
			}
			inflated = int(be32(data))
			data = data[4:]
		}
		if fflags&grouped != 0 {
			if len(data) < 1 {
				return nil, false
			}
			data = data[1:]
		}
		if fflags&compressed != 0 {
			return inflate(data, inflated)
		}
	case 4:
		const grouped, compressed, encrypted, unsync, hasLength = 0x0040, 0x0008, 0x0004, 0x0002, 0x0001
		if fflags&encrypted != 0 {
			return nil, false
		}
		if fflags&grouped != 0 {
			if len(data) < 1 {
				return nil, false
			}
			data = data[1:]
		}
		var inflated int
		if fflags&hasLength != 0 || fflags&compressed != 0 {
			if len(data) < 4 {
				return nil, false
			}
			inflated = int(synchsafe(data))
			data = data[4:]
		}
		if fflags&unsync != 0 || tagUnsync {
			data = removeUnsync(data)
		}
		if fflags&compressed != 0 {
			return inflate(data, inflated)
		}
	}
	return data, true
}

func inflate(data []byte, size int) ([]byte, bool) {
	if size <= 0 || size > maxTagBytes {
		return nil, false
	}
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, int64(size)))
	if err != nil {
		return nil, false
	}
	return out, true
}

// decodeID3Text decodes the content of a text frame. One frame can hold
// several values separated by the encoding's null terminator: ID3v2.4 defines
// that, and writers do the same in 2.3 tags. The "/" that ID3v2.3 names as a
// separator is not split: readers such as Mutagen and TagLib do not either,
// because it cannot be told from the "/" in "AC/DC".
func decodeID3Text(enc byte, b []byte) []string {
	var out []string
	add := func(v string) {
		v = strings.TrimSpace(strings.TrimPrefix(v, "\uFEFF"))
		if v != "" {
			out = append(out, v)
		}
	}
	switch enc {
	case 1, 2:
		bigEndian := enc == 2
		for len(b) >= 2 {
			// Values end at a 16-bit null on an even offset.
			n := 0
			for n+1 < len(b) && !(b[n] == 0 && b[n+1] == 0) {
				n += 2
			}
			part := b[:min(n, len(b))]
			if n+2 <= len(b) {
				b = b[n+2:]
			} else {
				b = nil
			}
			// Each value may carry its own byte order mark.
			if len(part) >= 2 {
				switch {
				case part[0] == 0xFF && part[1] == 0xFE:
					bigEndian, part = false, part[2:]
				case part[0] == 0xFE && part[1] == 0xFF:
					bigEndian, part = true, part[2:]
				}
			}
			u := make([]uint16, len(part)/2)
			for i := range u {
				if bigEndian {
					u[i] = uint16(part[2*i])<<8 | uint16(part[2*i+1])
				} else {
					u[i] = uint16(part[2*i]) | uint16(part[2*i+1])<<8
				}
			}
			add(string(utf16.Decode(u)))
		}
	default:
		for _, part := range bytes.Split(b, []byte{0}) {
			if len(part) == 0 {
				continue
			}
			// Encoding 0 is ISO-8859-1, but many writers put UTF-8 there.
			// Text that is valid multi-byte UTF-8 is almost never meant as
			// Latin-1, so both encodings go through the same rule: UTF-8
			// when valid, else Latin-1.
			add(text(part))
		}
	}
	return out
}

// decodeID3String decodes one terminated string and returns the rest.
func decodeID3String(enc byte, b []byte) (string, []byte) {
	if enc == 1 || enc == 2 {
		n := 0
		for n+1 < len(b) && !(b[n] == 0 && b[n+1] == 0) {
			n += 2
		}
		if n+2 > len(b) {
			return "", nil
		}
		vals := decodeID3Text(enc, b[:n])
		rest := b[n+2:]
		if len(vals) == 0 {
			return "", rest
		}
		return vals[0], rest
	}
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return "", nil
	}
	return text(b[:i]), b[i+1:]
}

// readAPIC reads an attached picture frame (PIC in 2.2).
func readAPIC(data []byte, version byte, t *Tags, opt Options) {
	if len(data) < 6 {
		return
	}
	enc := data[0]
	rest := data[1:]
	var mime string
	if version == 2 {
		switch strings.ToUpper(string(rest[:3])) {
		case "JPG":
			mime = "image/jpeg"
		case "PNG":
			mime = "image/png"
		}
		rest = rest[3:]
	} else {
		i := bytes.IndexByte(rest, 0)
		if i < 0 {
			return
		}
		mime = strings.ToLower(strings.TrimSpace(string(rest[:i])))
		rest = rest[i+1:]
	}
	if mime == "-->" || len(rest) < 2 { // "-->" is a link, not a picture
		return
	}
	picType := rest[0]
	_, rest = decodeID3String(enc, rest[1:])
	if len(rest) == 0 || len(rest) > opt.maxPicture() {
		return
	}
	if sniffed := sniffImage(rest); sniffed != "" {
		mime = sniffed
	} else if !strings.HasPrefix(mime, "image/") {
		mime = ""
	}
	// The frame body is a view into the tag buffer; copy so the picture does
	// not keep the whole tag alive.
	t.setPicture(&Picture{MIME: mime, Data: bytes.Clone(rest)}, picType == 3)
}

// id3Genres resolves the forms of TCON: a name, a number ("17"), references
// in brackets ("(17)", "(17)(18)", "(17)Rock") and the keywords RX and CR.
func id3Genres(v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	var out []string
	for strings.HasPrefix(v, "(") && !strings.HasPrefix(v, "((") {
		end := strings.IndexByte(v, ')')
		if end < 0 {
			break
		}
		ref := v[1:end]
		name := genreRef(ref)
		if name == "" {
			break // "(text)" that is not a reference is part of the name
		}
		out = append(out, name)
		v = strings.TrimSpace(v[end+1:])
	}
	if strings.HasPrefix(v, "((") { // "((" escapes a bracket
		v = v[1:]
	}
	if v != "" {
		if name := genreRef(v); name != "" {
			v = name
		}
		// "(17)Rock" repeats the reference as text.
		if len(out) == 0 || !strings.EqualFold(out[len(out)-1], v) {
			out = append(out, v)
		}
	}
	return out
}

func genreRef(ref string) string {
	switch ref {
	case "RX":
		return "Remix"
	case "CR":
		return "Cover"
	case "":
		return ""
	}
	n := 0
	for _, c := range []byte(ref) {
		if c < '0' || c > '9' {
			return ""
		}
		if n = n*10 + int(c-'0'); n > 255 {
			return ""
		}
	}
	return genreName(n)
}
