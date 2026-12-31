package library

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/library/tags"
)

// variousArtists is the album artist of compilations that name none.
const variousArtists = "Various Artists"

// audioExtensions maps the file types the library indexes to the codec that
// is assumed until the prober says otherwise. An .m4a can be ALAC or AAC and
// an .ogg can hold Opus: only the prober knows.
var audioExtensions = map[string]core.AudioFormat{
	".flac": {Codec: "flac", Lossless: true},
	".m4a":  {Codec: "aac"},
	".wav":  {Codec: "wav", Lossless: true},
	".aiff": {Codec: "aiff", Lossless: true},
	".aif":  {Codec: "aiff", Lossless: true},
	".mp3":  {Codec: "mp3"},
	".ogg":  {Codec: "vorbis"},
	".opus": {Codec: "opus"},
}

func isAudioFile(name string) bool {
	_, ok := audioExtensions[strings.ToLower(filepath.Ext(name))]
	return ok
}

// trackMeta is what the index stores about a track, after tags and the
// fallbacks from file and folder names.
type trackMeta struct {
	Title        string
	Artists      []string
	Album        string
	AlbumArtists []string // empty = the tags name no album artist
	Disc         int
	Track        int
	Year         int
	Genre        string
	Compilation  bool
}

var (
	// "CD1", "Disc 2", "disk_03": a folder that holds one disc of an album.
	discFolder = regexp.MustCompile(`(?i)^(cd|disc|disk)[ ._-]*(\d{1,2})$`)
	// "Album (Disc 1)", "Album [CD2]", "Album - CD 1", "Album CD1".
	discSuffix = regexp.MustCompile(`(?i)[ ._-]*[\[(]?\b(cd|disc|disk)[ ._-]*(\d{1,2})[\])]?$`)
	// "01 Title", "01. Title", "01 - Title", "1-02 Title", "A1 Title".
	numberPrefix = regexp.MustCompile(`^(?:(\d)[-.])?(\d{1,3})[ ._-]+(\S.*)$`)
)

// albumDir returns the folder an album lives in for a track in dir: the
// folder itself, except that the discs of one album ("Album/CD1",
// "Album/CD2", or "Album (Disc 1)" next to "Album (Disc 2)") share one. The
// second result is the disc number the folder name gives, 0 when none.
func albumDir(dir string) (string, int) {
	base := filepath.Base(dir)
	if m := discFolder.FindStringSubmatch(base); m != nil {
		return filepath.Dir(dir), atoi(m[2])
	}
	if loc := discSuffix.FindStringSubmatchIndex(base); loc != nil && loc[0] > 0 {
		return filepath.Join(filepath.Dir(dir), base[:loc[0]]), atoi(base[loc[4]:loc[5]])
	}
	return dir, 0
}

func atoi(s string) int {
	n := 0
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// buildMeta combines the tags of a file (nil when it has none) with what its
// path says. root is the library folder the file was found in; names above
// it are never used.
func buildMeta(t *tags.Tags, path, root string) trackMeta {
	var m trackMeta
	if t != nil {
		m = trackMeta{
			Title: t.Title, Artists: t.Artists, Album: t.Album, AlbumArtists: t.AlbumArtists,
			Disc: t.Disc, Track: t.Track, Year: t.Year, Genre: strings.Join(t.Genres, ", "),
			Compilation: t.Compilation,
		}
	}
	dir := filepath.Dir(path)
	aDir, folderDisc := albumDir(dir)
	if m.Disc == 0 {
		m.Disc = folderDisc
	}

	// Title, and when the tags give none also track number and artist, from
	// the file name: "03 - Song", "2-03 Song", "Artist - Song".
	nameArtist := ""
	if m.Title == "" {
		stem := strings.TrimSpace(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
		if g := numberPrefix.FindStringSubmatch(stem); g != nil {
			if m.Track == 0 {
				m.Track = atoi(g[2])
			}
			if m.Disc == 0 && g[1] != "" {
				m.Disc = atoi(g[1])
			}
			stem = strings.TrimSpace(g[3])
		}
		if left, right, ok := strings.Cut(stem, " - "); ok && strings.TrimSpace(left) != "" && strings.TrimSpace(right) != "" {
			nameArtist, stem = strings.TrimSpace(left), strings.TrimSpace(right)
		}
		m.Title = stem
	}

	// Album from the folder, artist from the folder above it, as in
	// "Artist/Album/01 Song.flac". The library folder itself names nothing.
	inRoot := sameDir(aDir, root)
	albumFromFolder := false
	if m.Album == "" && !inRoot {
		m.Album = filepath.Base(aDir)
		albumFromFolder = true
	}
	if len(m.Artists) == 0 {
		switch {
		case len(m.AlbumArtists) > 0:
			m.Artists = m.AlbumArtists
		case nameArtist != "":
			m.Artists = []string{nameArtist}
		case albumFromFolder && !sameDir(filepath.Dir(aDir), root):
			m.Artists = []string{filepath.Base(filepath.Dir(aDir))}
		}
	}
	return m
}

func sameDir(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }

// albumKeys returns the key that groups tracks into an album, the same key
// without the folder, and the album's mode.
//
// Albums are grouped by album artist and title, compared folded (case,
// diacritics, Unicode form), inside one album folder:
//   - With an album artist in the tags, that artist and the title decide.
//   - Without one but with the compilation flag, the album belongs to
//     "Various Artists".
//   - With neither, every track in the folder with that album title is one
//     album, whoever the track artists are; its artist is worked out from the
//     tracks afterwards (see refreshAlbum).
//
// The folder is part of the key so that two different albums with one title
// and artist (self-titled albums, a FLAC and an MP3 copy) stay apart. Discs
// in their own folders share the album folder, see albumDir.
func albumKeys(m trackMeta, dir string) (key, base string, mode int) {
	aDir, _ := albumDir(dir)
	switch {
	case len(m.AlbumArtists) > 0:
		folded := make([]string, len(m.AlbumArtists))
		for i, a := range m.AlbumArtists {
			folded[i] = fold(a)
		}
		base, mode = "a\x1f"+strings.Join(folded, "\x1f")+"\x1e"+fold(m.Album), albumTagged
	case m.Compilation:
		base, mode = "c\x1e"+fold(m.Album), albumCompilation
	default:
		base, mode = "d\x1e"+fold(m.Album), albumDerived
	}
	return base + "\x1e" + aDir, base, mode
}

const (
	albumTagged      = 0
	albumCompilation = 1
	albumDerived     = 2
)

// formatRank orders formats from worst to best: any lossless format beats
// any lossy one, then sample rate and bit depth (lossless) or bitrate
// (lossy) decide. Album.Format is the format of its best-ranked track.
func formatRank(f core.AudioFormat) int64 {
	if f.Lossless {
		return 1<<40 + int64(f.SampleRate)<<8 + int64(min(f.BitDepth, 255))
	}
	return int64(f.BitrateKbps)
}

// packRefs and unpackRefs store a list of (id, name) in one text column.
func packRefs(ids []int64, names []string) string {
	var b strings.Builder
	for i := range ids {
		if i > 0 {
			b.WriteByte(0x1e)
		}
		b.WriteString(itoa(ids[i]))
		b.WriteByte(0x1f)
		b.WriteString(strings.NewReplacer("\x1e", " ", "\x1f", " ").Replace(names[i]))
	}
	return b.String()
}

func unpackRefs(s string) []core.ArtistRef {
	if s == "" {
		return []core.ArtistRef{}
	}
	parts := strings.Split(s, "\x1e")
	out := make([]core.ArtistRef, 0, len(parts))
	for _, p := range parts {
		id, name, _ := strings.Cut(p, "\x1f")
		out = append(out, core.ArtistRef{ID: artistPrefix + id, Name: name})
	}
	return out
}
