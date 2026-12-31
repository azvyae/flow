// Package tagtest builds tiny, valid tagged audio containers in memory for
// tests: a few hundred bytes each, with no real audio in them. It lets tests
// create whole libraries without ffmpeg and without files in the repository.
package tagtest

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Spec is the tag content of a generated file. Zero fields are left out.
type Spec struct {
	Title        string
	Artists      []string
	Album        string
	AlbumArtists []string
	Track        int
	TrackTotal   int
	Disc         int
	DiscTotal    int
	Date         string
	Genre        string
	Compilation  bool
	Picture      []byte // an encoded JPEG or PNG
	// Filler is the number of zero bytes written where the audio would be.
	// Changing it changes the file size without touching the tags.
	Filler int
}

// Extensions lists the file extensions Build understands.
var Extensions = []string{".flac", ".mp3", ".m4a", ".ogg", ".opus", ".wav", ".aiff", ".aif"}

// Build returns a file of the type that ext (".flac", ".mp3", ...) names.
func Build(ext string, s Spec) ([]byte, error) {
	switch strings.ToLower(ext) {
	case ".flac":
		return FLAC(s), nil
	case ".mp3":
		return MP3(s, 4), nil
	case ".m4a":
		return M4A(s), nil
	case ".ogg":
		return Ogg(s, false), nil
	case ".opus":
		return Ogg(s, true), nil
	case ".wav":
		return WAV(s), nil
	case ".aiff", ".aif":
		return AIFF(s), nil
	}
	return nil, fmt.Errorf("tagtest: no builder for %q", ext)
}

// JPEG returns a w by h JPEG filled with one colour.
func JPEG(w, h int, c color.Color) []byte {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, fill(w, h, c), &jpeg.Options{Quality: 80})
	return buf.Bytes()
}

// PNG returns a w by h PNG filled with one colour.
func PNG(w, h int, c color.Color) []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, fill(w, h, c))
	return buf.Bytes()
}

func fill(w, h int, c color.Color) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	return img
}

func pair(n, total int) string {
	if n == 0 && total == 0 {
		return ""
	}
	if total == 0 {
		return strconv.Itoa(n)
	}
	return strconv.Itoa(n) + "/" + strconv.Itoa(total)
}

func be32(v int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(v)) }
func le32(v int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(v)) }

// ---- Vorbis comments (FLAC, Ogg) ----

func vorbisComment(s Spec, pictureAsComment bool) []byte {
	var fields []string
	add := func(k, v string) {
		if v != "" {
			fields = append(fields, k+"="+v)
		}
	}
	add("TITLE", s.Title)
	for _, a := range s.Artists {
		add("ARTIST", a)
	}
	add("ALBUM", s.Album)
	for _, a := range s.AlbumArtists {
		add("ALBUMARTIST", a)
	}
	if s.Track > 0 {
		add("TRACKNUMBER", strconv.Itoa(s.Track))
	}
	if s.TrackTotal > 0 {
		add("TRACKTOTAL", strconv.Itoa(s.TrackTotal))
	}
	if s.Disc > 0 {
		add("DISCNUMBER", strconv.Itoa(s.Disc))
	}
	if s.DiscTotal > 0 {
		add("DISCTOTAL", strconv.Itoa(s.DiscTotal))
	}
	add("DATE", s.Date)
	add("GENRE", s.Genre)
	if s.Compilation {
		add("COMPILATION", "1")
	}
	if pictureAsComment && len(s.Picture) > 0 {
		add("METADATA_BLOCK_PICTURE", base64.StdEncoding.EncodeToString(flacPicture(s.Picture)))
	}
	vendor := "swara tagtest"
	out := append(le32(len(vendor)), vendor...)
	out = append(out, le32(len(fields))...)
	for _, f := range fields {
		out = append(out, le32(len(f))...)
		out = append(out, f...)
	}
	return out
}

func mimeOf(pic []byte) string {
	if bytes.HasPrefix(pic, []byte("\x89PNG")) {
		return "image/png"
	}
	return "image/jpeg"
}

func flacPicture(pic []byte) []byte {
	mime := mimeOf(pic)
	out := be32(3) // front cover
	out = append(out, be32(len(mime))...)
	out = append(out, mime...)
	out = append(out, be32(0)...)          // description
	out = append(out, make([]byte, 16)...) // width, height, depth, colours
	out = append(out, be32(len(pic))...)
	return append(out, pic...)
}

// FLAC returns a FLAC stream with STREAMINFO, a Vorbis comment and, when the
// spec has one, a PICTURE block.
func FLAC(s Spec) []byte {
	block := func(kind byte, last bool, body []byte) []byte {
		h := []byte{kind, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
		if last {
			h[0] |= 0x80
		}
		return append(h, body...)
	}
	info := make([]byte, 34)
	binary.BigEndian.PutUint16(info[0:], 4096)
	binary.BigEndian.PutUint16(info[2:], 4096)
	// 44100 Hz (20 bits), 2 channels (3 bits), 16 bits (5 bits), then the
	// 36-bit sample count.
	binary.BigEndian.PutUint64(info[10:], uint64(44100)<<44|uint64(1)<<41|uint64(15)<<36|uint64(44100))
	out := []byte("fLaC")
	out = append(out, block(0, false, info)...)
	out = append(out, block(4, len(s.Picture) == 0, vorbisComment(s, false))...)
	if len(s.Picture) > 0 {
		out = append(out, block(6, true, flacPicture(s.Picture))...)
	}
	return append(out, make([]byte, s.Filler)...)
}

// ---- Ogg ----

var oggCRC = func() (t [256]uint32) {
	for i := range t {
		r := uint32(i) << 24
		for j := 0; j < 8; j++ {
			if r&0x80000000 != 0 {
				r = r<<1 ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return
}()

// oggPages wraps packets into pages, at most one packet start per page, and
// splits packets over several pages when they need more than 255 segments.
func oggPages(packets [][]byte) []byte {
	var out []byte
	seq := 0
	for pi, p := range packets {
		var lacing []byte
		for n := len(p); ; n -= 255 {
			if n < 255 {
				lacing = append(lacing, byte(n))
				break
			}
			lacing = append(lacing, 255)
		}
		continued := false
		for len(lacing) > 0 {
			segs := lacing
			if len(segs) > 255 {
				segs = segs[:255]
			}
			lacing = lacing[len(segs):]
			size := 0
			for _, l := range segs {
				size += int(l)
			}
			var flags byte
			if continued {
				flags |= 1
			}
			if pi == 0 {
				flags |= 2 // beginning of stream
			}
			page := []byte("OggS\x00")
			page = append(page, flags)
			page = append(page, make([]byte, 8)...)     // granule position
			page = append(page, 0x53, 0x57, 0x41, 0x52) // stream serial
			page = append(page, le32(seq)...)
			page = append(page, 0, 0, 0, 0) // checksum, filled below
			page = append(page, byte(len(segs)))
			page = append(page, segs...)
			page = append(page, p[:size]...)
			p = p[size:]
			var crc uint32
			for _, b := range page {
				crc = crc<<8 ^ oggCRC[byte(crc>>24)^b]
			}
			binary.LittleEndian.PutUint32(page[22:], crc)
			out = append(out, page...)
			seq++
			continued = true
		}
	}
	return out
}

// Ogg returns an Ogg Vorbis file, or an Opus file when opus is set, holding
// the identification and comment headers.
func Ogg(s Spec, opus bool) []byte {
	var id, comment []byte
	if opus {
		id = append([]byte("OpusHead"), 1, 2, 0, 0)
		id = append(id, le32(48000)...)
		id = append(id, 0, 0, 0)
		comment = append([]byte("OpusTags"), vorbisComment(s, true)...)
	} else {
		id = append([]byte("\x01vorbis"), 0, 0, 0, 0, 2)
		id = append(id, le32(44100)...)
		id = append(id, make([]byte, 12)...)
		id = append(id, 0xB8, 1)
		comment = append([]byte("\x03vorbis"), vorbisComment(s, true)...)
		comment = append(comment, 1) // framing bit
	}
	return append(oggPages([][]byte{id, comment}), make([]byte, s.Filler)...)
}

// ---- ID3v2 (MP3, WAV, AIFF) ----

func synchsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7F), byte(n >> 14 & 0x7F), byte(n >> 7 & 0x7F), byte(n & 0x7F)}
}

// ID3v2 returns an ID3v2.3 or ID3v2.4 tag. Version 4 writes UTF-8 with
// null-separated values; version 3 writes UTF-16 with a byte order mark.
func ID3v2(s Spec, version int) []byte {
	var frames []byte
	frame := func(id string, body []byte) {
		frames = append(frames, id...)
		if version == 4 {
			frames = append(frames, synchsafe(len(body))...)
		} else {
			frames = append(frames, be32(len(body))...)
		}
		frames = append(frames, 0, 0)
		frames = append(frames, body...)
	}
	textFrame := func(id string, vals ...string) {
		var kept []string
		for _, v := range vals {
			if v != "" {
				kept = append(kept, v)
			}
		}
		if len(kept) == 0 {
			return
		}
		if version == 4 {
			frame(id, append([]byte{3}, strings.Join(kept, "\x00")...))
			return
		}
		body := []byte{1}
		for i, v := range kept {
			if i > 0 {
				body = append(body, 0, 0)
			}
			body = append(body, 0xFF, 0xFE)
			for _, u := range utf16.Encode([]rune(v)) {
				body = append(body, byte(u), byte(u>>8))
			}
		}
		frame(id, body)
	}
	textFrame("TIT2", s.Title)
	textFrame("TPE1", s.Artists...)
	textFrame("TALB", s.Album)
	textFrame("TPE2", s.AlbumArtists...)
	textFrame("TRCK", pair(s.Track, s.TrackTotal))
	textFrame("TPOS", pair(s.Disc, s.DiscTotal))
	if version == 4 {
		textFrame("TDRC", s.Date)
	} else if len(s.Date) >= 4 {
		textFrame("TYER", s.Date[:4])
	}
	textFrame("TCON", s.Genre)
	if s.Compilation {
		textFrame("TCMP", "1")
	}
	if len(s.Picture) > 0 {
		body := append([]byte{0}, mimeOf(s.Picture)...)
		body = append(body, 0, 3, 0) // end of MIME, front cover, empty description
		frame("APIC", append(body, s.Picture...))
	}
	out := []byte{'I', 'D', '3', byte(version), 0, 0}
	out = append(out, synchsafe(len(frames))...)
	return append(out, frames...)
}

// MP3 returns an ID3v2 tag (version 3 or 4) followed by one silent MPEG frame.
func MP3(s Spec, version int) []byte {
	out := ID3v2(s, version)
	// MPEG-1 Layer III, 128 kbit/s, 44.1 kHz: a 417-byte frame.
	out = append(out, 0xFF, 0xFB, 0x90, 0x00)
	out = append(out, make([]byte, 413)...)
	return append(out, make([]byte, s.Filler)...)
}

// WAV returns a 16-bit PCM WAVE file with the tags in an "id3 " chunk.
func WAV(s Spec) []byte {
	chunk := func(id string, body []byte) []byte {
		out := append([]byte(id), le32(len(body))...)
		out = append(out, body...)
		if len(body)%2 == 1 {
			out = append(out, 0)
		}
		return out
	}
	format := []byte{1, 0, 2, 0}
	format = append(format, le32(44100)...)
	format = append(format, le32(44100*4)...)
	format = append(format, 4, 0, 16, 0)
	body := []byte("WAVE")
	body = append(body, chunk("fmt ", format)...)
	body = append(body, chunk("data", make([]byte, 4+s.Filler))...)
	body = append(body, chunk("id3 ", ID3v2(s, 4))...)
	return append(append([]byte("RIFF"), le32(len(body))...), body...)
}

// AIFF returns a 16-bit AIFF file with the tags in an "ID3 " chunk.
func AIFF(s Spec) []byte {
	chunk := func(id string, body []byte) []byte {
		out := append([]byte(id), be32(len(body))...)
		out = append(out, body...)
		if len(body)%2 == 1 {
			out = append(out, 0)
		}
		return out
	}
	// Channels, sample frames, bit depth, then 44100 as an 80-bit float.
	comm := []byte{0, 2, 0, 0, 0, 1, 0, 16, 0x40, 0x0E, 0xAC, 0x44, 0, 0, 0, 0, 0, 0}
	body := []byte("AIFF")
	body = append(body, chunk("COMM", comm)...)
	body = append(body, chunk("SSND", make([]byte, 8+4+s.Filler))...)
	body = append(body, chunk("ID3 ", ID3v2(s, 3))...)
	return append(append([]byte("FORM"), be32(len(body))...), body...)
}

// ---- MP4 ----

func box(kind string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	out := append(be32(n), kind...)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func mp4Data(kind int, value []byte) []byte {
	return box("data", be32(kind), be32(0), value)
}

// M4A returns an MP4 audio file with iTunes metadata in moov/udta/meta/ilst.
// Several artists become several data boxes in one item.
func M4A(s Spec) []byte {
	var items []byte
	textItem := func(kind string, vals ...string) {
		var datas [][]byte
		for _, v := range vals {
			if v != "" {
				datas = append(datas, mp4Data(1, []byte(v)))
			}
		}
		if len(datas) > 0 {
			items = append(items, box(kind, datas...)...)
		}
	}
	textItem("\xa9nam", s.Title)
	textItem("\xa9ART", s.Artists...)
	textItem("\xa9alb", s.Album)
	textItem("aART", s.AlbumArtists...)
	textItem("\xa9day", s.Date)
	textItem("\xa9gen", s.Genre)
	if s.Track > 0 || s.TrackTotal > 0 {
		items = append(items, box("trkn", mp4Data(0, []byte{0, 0, byte(s.Track >> 8), byte(s.Track), byte(s.TrackTotal >> 8), byte(s.TrackTotal), 0, 0}))...)
	}
	if s.Disc > 0 || s.DiscTotal > 0 {
		items = append(items, box("disk", mp4Data(0, []byte{0, 0, byte(s.Disc >> 8), byte(s.Disc), byte(s.DiscTotal >> 8), byte(s.DiscTotal)}))...)
	}
	if s.Compilation {
		items = append(items, box("cpil", mp4Data(21, []byte{1}))...)
	}
	if len(s.Picture) > 0 {
		kind := 13 // JPEG
		if mimeOf(s.Picture) == "image/png" {
			kind = 14
		}
		items = append(items, box("covr", mp4Data(kind, s.Picture))...)
	}
	hdlr := box("hdlr", make([]byte, 8), []byte("mdirappl"), make([]byte, 9))
	meta := box("meta", make([]byte, 4), hdlr, box("ilst", items))
	moov := box("moov", box("mvhd", make([]byte, 100)), box("udta", meta))
	out := box("ftyp", []byte("M4A "), be32(0), []byte("M4A mp42isom"))
	out = append(out, moov...)
	return append(out, box("mdat", make([]byte, s.Filler))...)
}
