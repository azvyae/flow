// Package tags reads the metadata the library index needs (title, artists,
// album, numbers, date, genre, compilation flag and the cover picture) from
// FLAC, Ogg Vorbis, Opus, MP4, MP3, WAV and AIFF files.
//
// It only reads: nothing here can change a file. Every length taken from a
// file is checked against the file size before memory is allocated, so a
// broken or hostile file costs at most the configured limits.
package tags

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ErrUnknownFormat is returned when the content is none of the supported
// containers. The caller can still index the file by name.
var ErrUnknownFormat = errors.New("tags: unknown file format")

const (
	// maxTagBytes bounds one tag block (an ID3v2 tag, a Vorbis comment packet).
	maxTagBytes = 64 << 20
	// DefaultMaxPictureBytes is the largest embedded picture that is loaded.
	DefaultMaxPictureBytes = 24 << 20
)

// Picture is an embedded cover image, still encoded.
type Picture struct {
	MIME string // "image/jpeg", "image/png", ... or "" when the file does not say
	Data []byte
}

// Tags is what one file says about itself. Empty fields were not present.
type Tags struct {
	// Container is the detected file type: flac, ogg, mp4, mp3, wav or aiff.
	Container string
	Title     string
	// Artists holds one entry per value the tag format defines: repeated
	// Vorbis comments, null-separated ID3v2 text, several MP4 data atoms.
	// Separators inside one value ("/", ";", "feat.") are never split, because
	// no format defines them reliably ("AC/DC").
	Artists      []string
	Album        string
	AlbumArtists []string
	Track        int
	TrackTotal   int
	Disc         int
	DiscTotal    int
	// Date is the release date as written; Year is the year found in it, or in
	// OriginalDate when Date has none.
	Date         string
	OriginalDate string
	Year         int
	Genres       []string
	Compilation  bool
	// Picture is the front cover when there is one, else the first picture.
	Picture *Picture

	pictureIsFront bool
}

// Options controls what Read loads.
type Options struct {
	// Picture asks for the embedded cover. Without it pictures are skipped
	// without being read.
	Picture bool
	// MaxPictureBytes skips larger pictures. 0 means DefaultMaxPictureBytes.
	MaxPictureBytes int
}

func (o Options) maxPicture() int {
	if o.MaxPictureBytes > 0 {
		return o.MaxPictureBytes
	}
	return DefaultMaxPictureBytes
}

// ReadFile reads the tags of the file at path.
func ReadFile(path string, opt Options) (*Tags, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return Read(f, st.Size(), opt)
}

// Read reads the tags of a file of the given size. The format is detected
// from the content, not from a name. A recognised file without tags gives an
// empty Tags and no error.
func Read(r io.ReaderAt, size int64, opt Options) (*Tags, error) {
	s := &source{r: r, size: size}
	t := &Tags{}
	if size < 4 {
		return nil, ErrUnknownFormat
	}
	head, err := s.view(0, int(min(size, 12)))
	if err != nil {
		return nil, err
	}

	// An ID3v2 tag can sit in front of MP3 data and, against the rules, in
	// front of a FLAC stream. Parse it, then look at what follows.
	var id3 *Tags
	var start int64
	for string(head[:3]) == "ID3" && len(head) >= 10 {
		tagEnd, tagTags, err := readID3v2(s, start, opt)
		if err != nil {
			if id3 == nil {
				return nil, fmt.Errorf("tags: id3v2: %w", err)
			}
			break
		}
		if id3 == nil {
			id3 = tagTags
		} else {
			id3.fillFrom(tagTags)
		}
		start = tagEnd
		if start+4 > size {
			head = nil
			break
		}
		if head, err = s.view(start, int(min(size-start, 12))); err != nil {
			return nil, err
		}
	}

	switch {
	case len(head) >= 4 && string(head[:4]) == "fLaC":
		t.Container = "flac"
		err = readFLAC(s, start, t, opt)
	case len(head) >= 4 && string(head[:4]) == "OggS":
		t.Container = "ogg"
		err = readOgg(s, start, t, opt)
	case len(head) >= 12 && (string(head[:4]) == "RIFF" || string(head[:4]) == "RF64") && string(head[8:12]) == "WAVE":
		t.Container = "wav"
		err = readWAV(s, t, opt)
	case len(head) >= 12 && string(head[:4]) == "FORM" && (string(head[8:12]) == "AIFF" || string(head[8:12]) == "AIFC"):
		t.Container = "aiff"
		err = readAIFF(s, t, opt)
	case len(head) >= 8 && string(head[4:8]) == "ftyp":
		t.Container = "mp4"
		err = readMP4(s, t, opt)
	case id3 != nil, len(head) >= 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0:
		t.Container = "mp3"
	default:
		// Old MP3 files can start with junk and carry only an ID3v1 tag.
		v1, ok := readID3v1(s)
		if !ok {
			return nil, ErrUnknownFormat
		}
		t.Container = "mp3"
		t.fillFrom(v1)
		t.finish()
		return t, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tags: %s: %w", t.Container, err)
	}
	if id3 != nil {
		if t.Container == "mp3" {
			id3.Container = "mp3"
			*t = *id3
		} else {
			t.fillFrom(id3)
		}
	}
	if t.Container == "mp3" {
		if v1, ok := readID3v1(s); ok {
			t.fillFrom(v1)
		}
	}
	t.finish()
	return t, nil
}

// fillFrom copies the fields of o that t does not have yet. It lets a weaker
// tag (ID3v1, RIFF INFO) complete a stronger one without overriding it.
func (t *Tags) fillFrom(o *Tags) {
	if o == nil {
		return
	}
	if t.Title == "" {
		t.Title = o.Title
	}
	if len(t.Artists) == 0 {
		t.Artists = o.Artists
	}
	if t.Album == "" {
		t.Album = o.Album
	}
	if len(t.AlbumArtists) == 0 {
		t.AlbumArtists = o.AlbumArtists
	}
	if t.Track == 0 {
		t.Track = o.Track
	}
	if t.TrackTotal == 0 {
		t.TrackTotal = o.TrackTotal
	}
	if t.Disc == 0 {
		t.Disc = o.Disc
	}
	if t.DiscTotal == 0 {
		t.DiscTotal = o.DiscTotal
	}
	if t.Date == "" {
		t.Date = o.Date
	}
	if t.OriginalDate == "" {
		t.OriginalDate = o.OriginalDate
	}
	if len(t.Genres) == 0 {
		t.Genres = o.Genres
	}
	if o.Compilation {
		t.Compilation = true
	}
	if t.Picture == nil {
		t.Picture = o.Picture
		t.pictureIsFront = o.pictureIsFront
	}
}

// finish derives the year and drops values that are only white space.
func (t *Tags) finish() {
	t.Title = strings.TrimSpace(t.Title)
	t.Album = strings.TrimSpace(t.Album)
	t.Artists = cleanList(t.Artists)
	t.AlbumArtists = cleanList(t.AlbumArtists)
	t.Genres = cleanList(t.Genres)
	t.Year = ParseYear(t.Date)
	if t.Year == 0 {
		t.Year = ParseYear(t.OriginalDate)
	}
}

// setPicture keeps the first picture, unless a later one is the front cover.
func (t *Tags) setPicture(p *Picture, front bool) {
	if p == nil || len(p.Data) == 0 {
		return
	}
	if t.Picture == nil || (front && !t.pictureIsFront) {
		t.Picture = p
		t.pictureIsFront = front
	}
}

// wantsPicture reports whether another picture could still be used, so that
// readers can skip the bytes of pictures that would be thrown away.
func (t *Tags) wantsPicture(opt Options) bool {
	return opt.Picture && !t.pictureIsFront
}

func cleanList(in []string) []string {
	out := in[:0]
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		dup := false
		for _, o := range out {
			if o == v {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ParseYear finds the year in the date forms tags use: "2001", "2001-08-27",
// "2001-08-27T07:00:00Z", "20010827", "27/08/2001", "August 2001". It returns
// 0 when there is none.
func ParseYear(s string) int {
	for i := 0; i < len(s); {
		if s[i] < '0' || s[i] > '9' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		// Four digits are a year; eight are YYYYMMDD. Anything else (a day, a
		// month, a time) is skipped.
		if n := j - i; n == 4 || n == 8 {
			y := int(s[i]-'0')*1000 + int(s[i+1]-'0')*100 + int(s[i+2]-'0')*10 + int(s[i+3]-'0')
			if y >= 1000 && y <= 2999 {
				return y
			}
		}
		i = j
	}
	return 0
}

// parsePair reads "3", "03", "3/12" or "3 of 12" into number and total.
func parsePair(s string) (n, total int) {
	s = strings.TrimSpace(s)
	first, rest := s, ""
	if i := strings.IndexAny(s, "/"); i >= 0 {
		first, rest = s[:i], s[i+1:]
	} else if i := strings.Index(strings.ToLower(s), " of "); i >= 0 {
		first, rest = s[:i], s[i+4:]
	}
	return atoiLoose(first), atoiLoose(rest)
}

// atoiLoose reads the leading digits of s; anything else gives 0.
func atoiLoose(s string) int {
	s = strings.TrimSpace(s)
	n := 0
	for i := 0; i < len(s) && i < 9; i++ {
		if s[i] < '0' || s[i] > '9' {
			break
		}
		n = n*10 + int(s[i]-'0')
	}
	return n
}

func isTrue(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "y":
		return true
	}
	return false
}
