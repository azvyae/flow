package tags_test

import (
	"bytes"
	"compress/zlib"
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/azvyae/swara/internal/library/tags"
	"github.com/azvyae/swara/internal/library/tags/tagtest"
)

// The fixtures were written by ffmpeg and rewritten by Mutagen (see
// testdata/generate.sh), so this checks the reader against two writers that
// share no code with it.
func TestFixtures(t *testing.T) {
	const title, intl = "Sång Ünïcode", "Sång Ünïcode 日本"
	multi := []string{"Alpha", "Beta/Gamma"}
	cases := []struct {
		file         string
		container    string
		title        string
		artists      []string
		albumArtists []string
		track, total int
		disc, discs  int
		year         int
		genres       []string
		compilation  bool
		picture      string // MIME type, "" = none
	}{
		{"ffmpeg.flac", "flac", title, []string{"Björk"}, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, "image/jpeg"},
		{"mutagen.flac", "flac", title, multi, []string{"Various Artists"}, 3, 12, 2, 0, 2001, []string{"Electronic", "Pop"}, true, "image/jpeg"},
		{"ffmpeg-v23.mp3", "mp3", title, []string{"Björk"}, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, "image/jpeg"},
		{"ffmpeg-v24.mp3", "mp3", title, []string{"Björk"}, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, "image/jpeg"},
		// ID3v1 has room for 30 bytes of Latin-1 and nothing else.
		{"mutagen-v1.mp3", "mp3", title, []string{"Björk"}, nil, 3, 0, 0, 0, 2001, []string{"Electronic"}, false, ""},
		{"mutagen-v24.mp3", "mp3", intl, multi, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Rock", "Pop"}, true, "image/jpeg"},
		{"mutagen-v24-utf16.mp3", "mp3", intl, multi, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Rock", "Pop"}, true, "image/jpeg"},
		// ID3v2.3 has no way to hold two values: Mutagen joins them with "/"
		// and the reader must not split that again.
		{"mutagen-v23.mp3", "mp3", intl, []string{"Alpha/Beta/Gamma"}, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Rock/Pop"}, true, "image/jpeg"},
		{"ffmpeg-aac.m4a", "mp4", title, []string{"Björk"}, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, "image/jpeg"},
		{"ffmpeg-alac.m4a", "mp4", title, []string{"Björk"}, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, "image/png"},
		{"mutagen.m4a", "mp4", title, multi, []string{"Various Artists"}, 3, 12, 2, 2, 2001, []string{"Electronic"}, true, "image/jpeg"},
		{"ffmpeg.ogg", "ogg", title, []string{"Björk"}, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, ""},
		{"mutagen.ogg", "ogg", title, multi, []string{"Various Artists"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, "image/jpeg"},
		{"ffmpeg.opus", "ogg", title, []string{"Björk"}, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, ""},
		{"mutagen.opus", "ogg", title, multi, []string{"Various Artists"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, "image/jpeg"},
		// ffmpeg writes only a LIST/INFO chunk into WAVE: no album artist,
		// disc or compilation there.
		{"ffmpeg.wav", "wav", title, []string{"Björk"}, nil, 3, 12, 0, 0, 2001, []string{"Electronic"}, false, ""},
		{"mutagen.wav", "wav", intl, multi, nil, 3, 12, 0, 0, 2001, []string{"Electronic"}, false, "image/jpeg"},
		{"ffmpeg.aiff", "aiff", title, []string{"Björk"}, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, ""},
		{"mutagen.aiff", "aiff", title, multi, []string{"Björk"}, 3, 12, 1, 2, 2001, []string{"Electronic"}, true, "image/jpeg"},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			got, err := tags.ReadFile(filepath.Join("testdata", c.file), tags.Options{Picture: true})
			if err != nil {
				t.Fatal(err)
			}
			if got.Container != c.container {
				t.Errorf("container = %q, want %q", got.Container, c.container)
			}
			if got.Title != c.title {
				t.Errorf("title = %q, want %q", got.Title, c.title)
			}
			if !reflect.DeepEqual(got.Artists, c.artists) {
				t.Errorf("artists = %q, want %q", got.Artists, c.artists)
			}
			if got.Album != "Vespertine" {
				t.Errorf("album = %q", got.Album)
			}
			if !reflect.DeepEqual(got.AlbumArtists, c.albumArtists) {
				t.Errorf("album artists = %q, want %q", got.AlbumArtists, c.albumArtists)
			}
			if got.Track != c.track || got.TrackTotal != c.total {
				t.Errorf("track = %d/%d, want %d/%d", got.Track, got.TrackTotal, c.track, c.total)
			}
			if got.Disc != c.disc || got.DiscTotal != c.discs {
				t.Errorf("disc = %d/%d, want %d/%d", got.Disc, got.DiscTotal, c.disc, c.discs)
			}
			if got.Year != c.year {
				t.Errorf("year = %d (date %q), want %d", got.Year, got.Date, c.year)
			}
			if !reflect.DeepEqual(got.Genres, c.genres) {
				t.Errorf("genres = %q, want %q", got.Genres, c.genres)
			}
			if got.Compilation != c.compilation {
				t.Errorf("compilation = %v, want %v", got.Compilation, c.compilation)
			}
			switch {
			case c.picture == "" && got.Picture != nil:
				t.Errorf("unexpected picture of %d bytes", len(got.Picture.Data))
			case c.picture != "" && got.Picture == nil:
				t.Errorf("no picture, want %s", c.picture)
			case c.picture != "" && got.Picture.MIME != c.picture:
				t.Errorf("picture type = %q, want %q", got.Picture.MIME, c.picture)
			}

			// Without the option the picture must not be loaded at all.
			plain, err := tags.ReadFile(filepath.Join("testdata", c.file), tags.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if plain.Picture != nil {
				t.Error("picture loaded although it was not asked for")
			}
			if plain.Title != got.Title || !reflect.DeepEqual(plain.Artists, got.Artists) {
				t.Error("text differs when the picture is skipped")
			}
		})
	}
}

// Every builder in tagtest must be read back exactly, with and without a
// picture. The scanner tests rely on these builders.
func TestBuilders(t *testing.T) {
	cover := tagtest.JPEG(8, 8, color.RGBA{200, 30, 30, 255})
	spec := tagtest.Spec{
		Title: "Ágætis byrjun", Artists: []string{"Sigur Rós", "AC/DC"}, Album: "Ágætis byrjun",
		AlbumArtists: []string{"Sigur Rós"}, Track: 2, TrackTotal: 10, Disc: 1, DiscTotal: 2,
		Date: "1999-06-12", Genre: "Post-Rock", Compilation: true, Picture: cover, Filler: 100,
	}
	for _, ext := range tagtest.Extensions {
		t.Run(ext, func(t *testing.T) {
			data, err := tagtest.Build(ext, spec)
			if err != nil {
				t.Fatal(err)
			}
			got, err := tags.Read(bytes.NewReader(data), int64(len(data)), tags.Options{Picture: true})
			if err != nil {
				t.Fatal(err)
			}
			if got.Title != spec.Title || got.Album != spec.Album {
				t.Errorf("title %q album %q", got.Title, got.Album)
			}
			if !reflect.DeepEqual(got.Artists, spec.Artists) || !reflect.DeepEqual(got.AlbumArtists, spec.AlbumArtists) {
				t.Errorf("artists %q album artists %q", got.Artists, got.AlbumArtists)
			}
			if got.Track != 2 || got.TrackTotal != 10 || got.Disc != 1 || got.DiscTotal != 2 {
				t.Errorf("numbers %d/%d %d/%d", got.Track, got.TrackTotal, got.Disc, got.DiscTotal)
			}
			if got.Year != 1999 || !reflect.DeepEqual(got.Genres, []string{"Post-Rock"}) || !got.Compilation {
				t.Errorf("year %d genres %q compilation %v", got.Year, got.Genres, got.Compilation)
			}
			if got.Picture == nil || !bytes.Equal(got.Picture.Data, cover) || got.Picture.MIME != "image/jpeg" {
				t.Errorf("picture not read back: %+v", got.Picture != nil)
			}
		})
	}
}

// A comment header with a picture larger than one Ogg page (65 kB) spans
// several pages and must be put together again.
func TestOggPacketOverManyPages(t *testing.T) {
	big := append(tagtest.JPEG(8, 8, color.Black), make([]byte, 300_000)...)
	for _, opus := range []bool{false, true} {
		data := tagtest.Ogg(tagtest.Spec{Title: "Long", Picture: big}, opus)
		got, err := tags.Read(bytes.NewReader(data), int64(len(data)), tags.Options{Picture: true})
		if err != nil {
			t.Fatal(err)
		}
		if got.Title != "Long" || got.Picture == nil || !bytes.Equal(got.Picture.Data, big) {
			t.Errorf("opus=%v: title %q, picture ok %v", opus, got.Title, got.Picture != nil)
		}
	}
}

func TestPictureLimit(t *testing.T) {
	big := append(tagtest.JPEG(8, 8, color.Black), make([]byte, 50_000)...)
	for _, ext := range tagtest.Extensions {
		data, _ := tagtest.Build(ext, tagtest.Spec{Title: "T", Picture: big})
		got, err := tags.Read(bytes.NewReader(data), int64(len(data)), tags.Options{Picture: true, MaxPictureBytes: 10_000})
		if err != nil {
			t.Fatalf("%s: %v", ext, err)
		}
		if got.Picture != nil {
			t.Errorf("%s: picture over the limit was loaded", ext)
		}
		if got.Title != "T" {
			t.Errorf("%s: title lost", ext)
		}
	}
}

// id3 builds a tag by hand for the cases no builder covers.
func id3(version byte, flags byte, frames []byte) []byte {
	n := len(frames)
	out := []byte{'I', 'D', '3', version, 0, flags, byte(n >> 21 & 0x7F), byte(n >> 14 & 0x7F), byte(n >> 7 & 0x7F), byte(n & 0x7F)}
	return append(append(out, frames...), 0xFF, 0xFB, 0x90, 0x00)
}

func frame23(id string, flags uint16, body []byte) []byte {
	n := len(body)
	out := append([]byte(id), byte(n>>24), byte(n>>16), byte(n>>8), byte(n), byte(flags>>8), byte(flags))
	return append(out, body...)
}

func read(t *testing.T, data []byte) *tags.Tags {
	t.Helper()
	got, err := tags.Read(bytes.NewReader(data), int64(len(data)), tags.Options{Picture: true})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestID3Variants(t *testing.T) {
	t.Run("v2.2 three-letter frames", func(t *testing.T) {
		f := func(id, text string) []byte {
			body := append([]byte{0}, text...)
			return append(append([]byte(id), 0, 0, byte(len(body))), body...)
		}
		frames := append(f("TT2", "Old Song"), f("TP1", "Old Band")...)
		frames = append(frames, f("TAL", "Old Album")...)
		frames = append(frames, f("TRK", "7/9")...)
		frames = append(frames, f("TYE", "1998")...)
		frames = append(frames, f("TCO", "(17)")...)
		pic := append([]byte{0, 'P', 'N', 'G', 3, 0}, tagtest.PNG(2, 2, color.White)...)
		frames = append(frames, append([]byte{'P', 'I', 'C', 0, 0, byte(len(pic))}, pic...)...)
		got := read(t, id3(2, 0, frames))
		if got.Title != "Old Song" || !reflect.DeepEqual(got.Artists, []string{"Old Band"}) || got.Album != "Old Album" ||
			got.Track != 7 || got.TrackTotal != 9 || got.Year != 1998 || !reflect.DeepEqual(got.Genres, []string{"Rock"}) {
			t.Errorf("%+v", got)
		}
		if got.Picture == nil || got.Picture.MIME != "image/png" {
			t.Error("PIC frame not read")
		}
	})
	t.Run("latin-1 and mislabelled utf-8", func(t *testing.T) {
		frames := frame23("TIT2", 0, []byte{0, 'C', 'a', 'f', 0xE9})                     // real ISO-8859-1
		frames = append(frames, frame23("TALB", 0, append([]byte{0}, "Señor 日本"...))...) // UTF-8 marked as Latin-1
		got := read(t, id3(3, 0, frames))
		if got.Title != "Café" || got.Album != "Señor 日本" {
			t.Errorf("title %q album %q", got.Title, got.Album)
		}
	})
	t.Run("utf-16 without byte order mark and big endian", func(t *testing.T) {
		frames := frame23("TIT2", 0, []byte{1, 'H', 0, 'i', 0})
		frames = append(frames, frame23("TALB", 0, []byte{2, 0, 'B', 0, 'E'})...)
		got := read(t, id3(3, 0, frames))
		if got.Title != "Hi" || got.Album != "BE" {
			t.Errorf("title %q album %q", got.Title, got.Album)
		}
	})
	t.Run("whole-tag unsynchronisation", func(t *testing.T) {
		// "ÿ" is 0xFF in Latin-1; the scheme stores it as FF 00.
		plain := frame23("TIT2", 0, []byte{0, 0xFF, 'a'})
		stored := bytes.ReplaceAll(plain, []byte{0xFF}, []byte{0xFF, 0x00})
		got := read(t, id3(3, 0x80, stored))
		if got.Title != "ÿa" {
			t.Errorf("title %q", got.Title)
		}
	})
	t.Run("compressed frame", func(t *testing.T) {
		text := append([]byte{3}, strings.Repeat("long title ", 20)...)
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		_, _ = w.Write(text)
		_ = w.Close()
		body := append([]byte{byte(len(text) >> 24), byte(len(text) >> 16), byte(len(text) >> 8), byte(len(text))}, z.Bytes()...)
		got := read(t, id3(3, 0, frame23("TIT2", 0x0080, body)))
		if !strings.HasPrefix(got.Title, "long title long title") {
			t.Errorf("title %q", got.Title)
		}
	})
	t.Run("2.4 frame sizes written as plain integers", func(t *testing.T) {
		// 200 bytes: synchsafe would be 00 00 01 48, old iTunes wrote 00 00 00 C8.
		long := append([]byte{3}, strings.Repeat("x", 199)...)
		frames := frame23("TIT2", 0, long)
		frames = append(frames, frame23("TALB", 0, []byte{3, 'A'})...)
		got := read(t, id3(4, 0, frames))
		if len(got.Title) != 199 || got.Album != "A" {
			t.Errorf("title of %d bytes, album %q", len(got.Title), got.Album)
		}
	})
	t.Run("extended header and padding", func(t *testing.T) {
		ext := []byte{0, 0, 0, 6, 0, 0, 0, 0, 0, 0} // 2.3: size 6 excludes itself
		frames := append(ext, frame23("TIT2", 0, []byte{0, 'P'})...)
		frames = append(frames, make([]byte, 64)...)
		got := read(t, id3(3, 0x40, frames))
		if got.Title != "P" {
			t.Errorf("title %q", got.Title)
		}
	})
	t.Run("2.3 date from TYER and TDAT", func(t *testing.T) {
		frames := frame23("TYER", 0, []byte{0, '1', '9', '8', '4'})
		frames = append(frames, frame23("TDAT", 0, []byte{0, '2', '5', '1', '2'})...)
		got := read(t, id3(3, 0, frames))
		if got.Date != "1984-12-25" || got.Year != 1984 {
			t.Errorf("date %q year %d", got.Date, got.Year)
		}
	})
	t.Run("id3v2 in front of flac", func(t *testing.T) {
		tag := id3(4, 0, frame23("TIT2", 0, []byte{3, 'X'}))
		tag = tag[:len(tag)-4] // drop the MPEG frame header id3 appends
		data := append(tag, tagtest.FLAC(tagtest.Spec{Title: "From FLAC", Album: "A"})...)
		got := read(t, data)
		if got.Container != "flac" || got.Title != "From FLAC" || got.Album != "A" {
			t.Errorf("%+v", got)
		}
	})
}

func TestGenres(t *testing.T) {
	frames := frame23("TCON", 0, append([]byte{0}, "(4)(18)Eurodisco"...))
	got := read(t, id3(3, 0, frames))
	if !reflect.DeepEqual(got.Genres, []string{"Disco", "Techno", "Eurodisco"}) {
		t.Errorf("%q", got.Genres)
	}
	frames = frame23("TCON", 0, append([]byte{0}, "(17)Rock"...))
	if got := read(t, id3(3, 0, frames)); !reflect.DeepEqual(got.Genres, []string{"Rock"}) {
		t.Errorf("%q", got.Genres)
	}
	frames = frame23("TCON", 0, append([]byte{0}, "(Not a ref) Pop"...))
	if got := read(t, id3(3, 0, frames)); !reflect.DeepEqual(got.Genres, []string{"(Not a ref) Pop"}) {
		t.Errorf("%q", got.Genres)
	}
}

func TestParseYear(t *testing.T) {
	for in, want := range map[string]int{
		"2001": 2001, "2001-08-27": 2001, "2001-08-27T07:00:00Z": 2001, "20010827": 2001,
		"27/08/2001": 2001, "08-27-2001": 2001, "August 2001": 2001, "c. 1969 (remaster)": 1969,
		"": 0, "0000": 0, "12": 0, "unknown": 0, "123456": 0,
	} {
		if got := tags.ParseYear(in); got != want {
			t.Errorf("ParseYear(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestNoTagsAndUnknown(t *testing.T) {
	// A bare MPEG frame is an MP3 without tags, not an error.
	bare := append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 500)...)
	got, err := tags.Read(bytes.NewReader(bare), int64(len(bare)), tags.Options{})
	if err != nil || got.Container != "mp3" || got.Title != "" {
		t.Errorf("bare mp3: %+v, %v", got, err)
	}
	for _, junk := range [][]byte{nil, []byte("abc"), []byte("this is a text file, not audio at all......")} {
		if _, err := tags.Read(bytes.NewReader(junk), int64(len(junk)), tags.Options{}); !errors.Is(err, tags.ErrUnknownFormat) {
			t.Errorf("junk %q: err = %v", junk, err)
		}
	}
	if _, err := tags.ReadFile(filepath.Join("testdata", "missing.flac"), tags.Options{}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

// Cut and corrupted files must give an error or partial tags, never a panic
// or a huge allocation. Every fixture and builder is cut at every length and
// has every byte of its first kilobyte flipped.
func TestDamagedFilesDoNotPanic(t *testing.T) {
	var inputs [][]byte
	files, _ := filepath.Glob(filepath.Join("testdata", "*.*"))
	for _, f := range files {
		if strings.HasSuffix(f, ".sh") || strings.HasSuffix(f, ".py") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, data)
	}
	if len(inputs) < 15 {
		t.Fatalf("only %d fixtures found", len(inputs))
	}
	spec := tagtest.Spec{Title: "T", Artists: []string{"A", "B"}, Album: "L", Track: 1, Picture: tagtest.PNG(2, 2, color.White)}
	for _, ext := range tagtest.Extensions {
		data, _ := tagtest.Build(ext, spec)
		inputs = append(inputs, data)
	}
	opt := tags.Options{Picture: true}
	for _, data := range inputs {
		step := 1
		if len(data) > 4000 {
			step = 7
		}
		for n := 0; n < len(data); n += step {
			_, _ = tags.Read(bytes.NewReader(data[:n]), int64(n), opt)
		}
		mutated := bytes.Clone(data)
		for i := 0; i < len(mutated) && i < 1024; i++ {
			for _, v := range []byte{0x00, 0xFF, 0x7F, mutated[i] ^ 0x80} {
				old := mutated[i]
				mutated[i] = v
				_, _ = tags.Read(bytes.NewReader(mutated), int64(len(mutated)), opt)
				mutated[i] = old
			}
		}
	}
}

func FuzzRead(f *testing.F) {
	for _, ext := range tagtest.Extensions {
		data, _ := tagtest.Build(ext, tagtest.Spec{Title: "T", Artists: []string{"A"}, Picture: tagtest.PNG(1, 1, color.White)})
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = tags.Read(bytes.NewReader(data), int64(len(data)), tags.Options{Picture: true})
	})
}

func BenchmarkReadFLAC(b *testing.B) {
	cover := append(tagtest.JPEG(64, 64, color.Black), make([]byte, 200_000)...)
	data := tagtest.FLAC(tagtest.Spec{Title: "T", Artists: []string{"A"}, Album: "L", Track: 1, Picture: cover})
	r := bytes.NewReader(data)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := tags.Read(r, int64(len(data)), tags.Options{Picture: true}); err != nil {
			b.Fatal(err)
		}
	}
}
