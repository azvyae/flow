package tags

import (
	"encoding/base64"
	"errors"
	"strings"
)

var errBadVorbis = errors.New("malformed Vorbis comment")

// parseVorbisComment reads a Vorbis comment block (FLAC, Ogg Vorbis, Opus).
// A field that appears several times has several values: that is how the
// format defines multiple artists.
func parseVorbisComment(b []byte, t *Tags, opt Options) error {
	if len(b) < 8 {
		return errBadVorbis
	}
	vendor := int(le32(b))
	if vendor < 0 || vendor > len(b)-8 {
		return errBadVorbis
	}
	b = b[4+vendor:]
	count := le32(b)
	b = b[4:]
	var coverArt, coverMIME string
	var date, year string
	for i := uint32(0); i < count; i++ {
		if len(b) < 4 {
			break // truncated list: keep what was read
		}
		n := int(le32(b))
		if n < 0 || n > len(b)-4 {
			break
		}
		entry := b[4 : 4+n]
		b = b[4+n:]
		eq := -1
		for j, c := range entry {
			if c == '=' {
				eq = j
				break
			}
		}
		if eq <= 0 {
			continue
		}
		key := strings.ToUpper(string(entry[:eq]))
		raw := entry[eq+1:]
		switch key {
		case "METADATA_BLOCK_PICTURE":
			if !t.wantsPicture(opt) || base64.StdEncoding.DecodedLen(len(raw)) > opt.maxPicture()+1024 {
				continue
			}
			block, err := decodeBase64(raw)
			if err != nil {
				continue
			}
			if p, front := parseFLACPicture(block, opt); p != nil {
				t.setPicture(p, front)
			}
			continue
		case "COVERART": // the older, unofficial form: a bare base64 image
			if t.wantsPicture(opt) && base64.StdEncoding.DecodedLen(len(raw)) <= opt.maxPicture() {
				coverArt = string(raw)
			}
			continue
		}
		val := strings.TrimSpace(text(raw))
		if val == "" {
			continue
		}
		switch key {
		case "TITLE":
			if t.Title == "" {
				t.Title = val
			}
		case "ARTIST":
			t.Artists = append(t.Artists, val)
		case "ALBUM":
			if t.Album == "" {
				t.Album = val
			}
		case "ALBUMARTIST", "ALBUM ARTIST", "ALBUM_ARTIST":
			t.AlbumArtists = append(t.AlbumArtists, val)
		case "TRACKNUMBER":
			n, total := parsePair(val)
			if t.Track == 0 {
				t.Track = n
			}
			if t.TrackTotal == 0 {
				t.TrackTotal = total
			}
		case "TRACKTOTAL", "TOTALTRACKS":
			if n := atoiLoose(val); n > 0 {
				t.TrackTotal = n
			}
		case "DISCNUMBER":
			n, total := parsePair(val)
			if t.Disc == 0 {
				t.Disc = n
			}
			if t.DiscTotal == 0 {
				t.DiscTotal = total
			}
		case "DISCTOTAL", "TOTALDISCS":
			if n := atoiLoose(val); n > 0 {
				t.DiscTotal = n
			}
		case "DATE":
			if date == "" {
				date = val
			}
		case "YEAR":
			if year == "" {
				year = val
			}
		case "ORIGINALDATE", "ORIGINALYEAR":
			if t.OriginalDate == "" {
				t.OriginalDate = val
			}
		case "GENRE":
			t.Genres = append(t.Genres, val)
		case "COMPILATION":
			if isTrue(val) {
				t.Compilation = true
			}
		case "COVERARTMIME":
			coverMIME = strings.ToLower(val)
		}
	}
	if t.Date == "" {
		if t.Date = date; t.Date == "" {
			t.Date = year
		}
	}
	if coverArt != "" && t.Picture == nil {
		if data, err := decodeBase64([]byte(coverArt)); err == nil && len(data) > 0 {
			mime := sniffImage(data)
			if mime == "" && strings.HasPrefix(coverMIME, "image/") {
				mime = coverMIME
			}
			t.setPicture(&Picture{MIME: mime, Data: data}, false)
		}
	}
	return nil
}

// decodeBase64 accepts padded and unpadded input, as writers produce both.
func decodeBase64(raw []byte) ([]byte, error) {
	for len(raw) > 0 && (raw[len(raw)-1] == '=' || raw[len(raw)-1] == '\n' || raw[len(raw)-1] == '\r' || raw[len(raw)-1] == ' ') {
		raw = raw[:len(raw)-1]
	}
	out := make([]byte, base64.RawStdEncoding.DecodedLen(len(raw)))
	n, err := base64.RawStdEncoding.Decode(out, raw)
	if err != nil {
		return nil, err
	}
	return out[:n], nil
}

// parseFLACPicture reads a FLAC PICTURE block, which Ogg files embed too.
func parseFLACPicture(b []byte, opt Options) (p *Picture, front bool) {
	if len(b) < 32 {
		return nil, false
	}
	picType := be32(b)
	mimeLen := int(be32(b[4:]))
	if mimeLen < 0 || mimeLen > len(b)-8 {
		return nil, false
	}
	mime := strings.ToLower(string(b[8 : 8+mimeLen]))
	b = b[8+mimeLen:]
	if len(b) < 4 {
		return nil, false
	}
	descLen := int(be32(b))
	if descLen < 0 || descLen > len(b)-4 {
		return nil, false
	}
	b = b[4+descLen:]
	if len(b) < 20 {
		return nil, false
	}
	dataLen := int(be32(b[16:]))
	b = b[20:]
	if dataLen <= 0 || dataLen > len(b) || dataLen > opt.maxPicture() || mime == "-->" {
		return nil, false
	}
	// Both callers pass a buffer of their own, so the picture can share it.
	data := b[:dataLen:dataLen]
	if sniffed := sniffImage(data); sniffed != "" {
		mime = sniffed
	} else if !strings.HasPrefix(mime, "image/") {
		mime = ""
	}
	return &Picture{MIME: mime, Data: data}, picType == 3
}
