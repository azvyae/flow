package tags

import (
	"strings"
)

// readWAV reads a RIFF/WAVE (or RF64) file: the "id3 " chunk when present,
// completed by the LIST/INFO chunk.
func readWAV(s *source, t *Tags, opt Options) error {
	head, err := s.view(0, 12)
	if err != nil {
		return err
	}
	rf64 := string(head[:4]) == "RF64"
	var dataSize64 int64 = -1
	var id3 *Tags
	info := &Tags{}
	for off, n := int64(12), 0; off+8 <= s.size && n < 4096; n++ {
		h, err := s.view(off, 8)
		if err != nil {
			return err
		}
		id := string(h[:4])
		size := int64(le32(h[4:]))
		body := off + 8
		// RF64 stores sizes over 4 GB in the ds64 chunk and puts 0xFFFFFFFF
		// in the chunk header.
		if rf64 && id == "data" && size == 0xFFFFFFFF && dataSize64 >= 0 {
			size = dataSize64
		}
		if size > s.size-body {
			size = s.size - body // a truncated or still growing file
		}
		switch strings.ToLower(id) {
		case "ds64":
			if b, err := s.view(body, int(min(size, 16))); err == nil && len(b) == 16 {
				if v := le64(b[8:]); v < 1<<62 {
					dataSize64 = int64(v)
				}
			}
		case "id3 ":
			if _, tt, err := readID3v2(s, body, opt); err == nil && id3 == nil {
				id3 = tt
			}
		case "list":
			if size >= 4 && size <= maxTagBytes {
				if b, err := s.view(body, int(size)); err == nil && string(b[:4]) == "INFO" {
					parseRIFFInfo(b[4:], info)
				}
			}
		}
		off = body + size + size&1
	}
	t.fillFrom(id3)
	t.fillFrom(info)
	return nil
}

// parseRIFFInfo reads the text chunks of a LIST/INFO chunk.
func parseRIFFInfo(b []byte, t *Tags) {
	for len(b) >= 8 {
		id := string(b[:4])
		n := int(le32(b[4:]))
		b = b[8:]
		if n < 0 || n > len(b) {
			return
		}
		val := strings.TrimSpace(text(b[:n]))
		b = b[n:]
		if n&1 == 1 && len(b) > 0 {
			b = b[1:]
		}
		if val == "" {
			continue
		}
		switch id {
		case "INAM":
			t.Title = val
		case "IART":
			t.Artists = []string{val}
		case "IPRD":
			t.Album = val
		case "ICRD":
			t.Date = val
		case "IGNR":
			t.Genres = []string{val}
		case "ITRK", "IPRT", "TRCK":
			if t.Track == 0 {
				t.Track, t.TrackTotal = parsePair(val)
			}
		}
	}
}

// readAIFF reads an AIFF or AIFF-C file: the "ID3 " chunk when present,
// completed by the NAME and AUTH text chunks.
func readAIFF(s *source, t *Tags, opt Options) error {
	var id3 *Tags
	native := &Tags{}
	for off, n := int64(12), 0; off+8 <= s.size && n < 4096; n++ {
		h, err := s.view(off, 8)
		if err != nil {
			return err
		}
		id := string(h[:4])
		size := int64(be32(h[4:]))
		body := off + 8
		if size > s.size-body {
			size = s.size - body
		}
		switch id {
		case "ID3 ", "id3 ":
			if _, tt, err := readID3v2(s, body, opt); err == nil && id3 == nil {
				id3 = tt
			}
		case "NAME", "AUTH":
			if size > 0 && size <= 4096 {
				if b, err := s.view(body, int(size)); err == nil {
					if val := strings.TrimSpace(text(b)); val != "" {
						if id == "NAME" {
							native.Title = val
						} else {
							native.Artists = []string{val}
						}
					}
				}
			}
		}
		off = body + size + size&1
	}
	t.fillFrom(id3)
	t.fillFrom(native)
	return nil
}
