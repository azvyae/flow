package audio

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/azvyae/swara/internal/audio/codec"
	"github.com/azvyae/swara/internal/audio/codec/alac"
	"github.com/azvyae/swara/internal/audio/codec/flac"
	"github.com/azvyae/swara/internal/audio/codec/mp3"
	"github.com/azvyae/swara/internal/audio/codec/vorbis"
	"github.com/azvyae/swara/internal/audio/codec/wave"
	"github.com/azvyae/swara/internal/core"
)

// Decoder turns one audio file into interleaved PCM. See codec.Decoder for
// what the samples look like; Close releases the file.
type Decoder interface {
	codec.Decoder
	io.Closer
}

// ErrUnsupported is returned for a codec Swara cannot decode (Opus, AAC,
// and unusual variants of the supported ones). Test with errors.Is.
var ErrUnsupported = codec.ErrUnsupported

// ErrCorrupt is returned for a file that is damaged, cut off, or not audio
// at all. Test with errors.Is.
var ErrCorrupt = codec.ErrCorrupt

// container is what the first bytes of a file say it is.
type container uint8

const (
	unknownFile container = iota
	flacFile
	riffFile // WAV
	aiffFile
	mp4File
	oggFile
	mp3File
	adtsFile // raw AAC
)

// sniff looks at the start of a file. Content decides, never the file name:
// a wrong extension must not send a file to the wrong decoder.
func sniff(b []byte) container {
	for len(b) >= 10 && string(b[:3]) == "ID3" {
		// An ID3v2 tag: MP3, or FLAC written by a sloppy tagger. Look behind it
		// when the tag is small enough to be in the buffer.
		skip := 10 + int(b[6]&0x7f)<<21 + int(b[7]&0x7f)<<14 + int(b[8]&0x7f)<<7 + int(b[9]&0x7f)
		if skip+4 > len(b) {
			return mp3File
		}
		b = b[skip:]
	}
	if len(b) < 12 {
		return unknownFile
	}
	switch {
	case string(b[:4]) == "fLaC":
		return flacFile
	case (string(b[:4]) == "RIFF" || string(b[:4]) == "RF64" || string(b[:4]) == "BW64") && string(b[8:12]) == "WAVE":
		return riffFile
	case string(b[:4]) == "FORM" && (string(b[8:12]) == "AIFF" || string(b[8:12]) == "AIFC"):
		return aiffFile
	case string(b[4:8]) == "ftyp" || string(b[4:8]) == "moov" || string(b[4:8]) == "mdat" || string(b[4:8]) == "wide" || string(b[4:8]) == "free":
		return mp4File
	case string(b[:4]) == "OggS":
		return oggFile
	case b[0] == 0xff && b[1]&0xf6 == 0xf0:
		return adtsFile // sync word with layer bits 00
	case b[0] == 0xff && b[1]&0xe0 == 0xe0:
		return mp3File
	}
	// MP3 files often start with junk or padding before the first frame.
	for i := 0; i+1 < len(b); i++ {
		if b[i] == 0xff && b[i+1]&0xe6 == 0xe2 {
			return mp3File
		}
	}
	return unknownFile
}

func sniffFile(f *os.File) (container, error) {
	head := make([]byte, 4096)
	n, err := f.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return unknownFile, err
	}
	return sniff(head[:n]), nil
}

// OpenDecoder opens an audio file and returns the decoder for its format:
// FLAC, ALAC (in MP4), WAV, AIFF, MP3 or Ogg Vorbis. Opus and AAC files are
// recognised and refused with an error that wraps ErrUnsupported.
//
// Lossless decoders deliver the samples exactly as stored, at the source
// bit depth. MP3 and Vorbis deliver 32-bit floats.
func OpenDecoder(path string) (Decoder, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	kind, err := sniffFile(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var dec codec.Decoder
	func() {
		defer guard(&err)
		switch kind {
		case flacFile:
			dec, err = flac.Open(f)
		case riffFile, aiffFile:
			dec, err = wave.Open(f)
		case mp4File:
			dec, err = alac.Open(f)
		case oggFile:
			dec, err = vorbis.Open(f)
		case mp3File:
			dec, err = mp3.Open(f)
		case adtsFile:
			err = codec.Unsupported("aac audio")
		default:
			err = codec.Corrupt("not an audio file Swara knows")
		}
	}()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &fileDecoder{Decoder: dec, f: f}, nil
}

// fileDecoder owns the file and turns a panic inside a decoder into an
// error: a damaged file must never take the player down.
type fileDecoder struct {
	codec.Decoder
	f *os.File
}

func (d *fileDecoder) Read(dst []int32) (n int, err error) {
	defer guard(&err)
	return d.Decoder.Read(dst)
}

func (d *fileDecoder) SeekFrame(frame int64) (err error) {
	defer guard(&err)
	return d.Decoder.SeekFrame(frame)
}

func (d *fileDecoder) Close() error { return d.f.Close() }

func guard(err *error) {
	if r := recover(); r != nil {
		*err = codec.Corrupt("decoder failed on damaged data: %v", r)
	}
}

// Probe reads the format and the length of an audio file from its headers.
// It never decodes audio and reads a few kilobytes at most (for MP3 without
// a Xing or VBRI header the length is an estimate from the file size), so it
// is cheap enough to run over a whole library.
//
// For a file in a codec Swara cannot play, Probe still fills in what the
// headers say and returns an error that wraps ErrUnsupported.
func Probe(path string) (core.AudioFormat, time.Duration, error) {
	f, err := os.Open(path)
	if err != nil {
		return core.AudioFormat{}, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return core.AudioFormat{}, 0, err
	}
	kind, err := sniffFile(f)
	if err != nil {
		return core.AudioFormat{}, 0, fmt.Errorf("%s: %w", path, err)
	}
	var af core.AudioFormat
	var dur time.Duration
	size := st.Size()
	func() {
		defer guard(&err)
		switch kind {
		case flacFile:
			af, dur, err = flac.Probe(f, size)
		case riffFile, aiffFile:
			af, dur, err = wave.Probe(f, size)
		case mp4File:
			af, dur, err = alac.Probe(f, size)
		case oggFile:
			af, dur, err = vorbis.Probe(f, size)
		case mp3File:
			af, dur, err = mp3.Probe(f, size)
		case adtsFile:
			af, err = probeADTS(f)
		default:
			err = codec.Corrupt("not an audio file Swara knows")
		}
	}()
	if err != nil {
		return af, dur, fmt.Errorf("%s: %w", path, err)
	}
	return af, dur, nil
}

// probeADTS reads the first header of a raw AAC stream.
func probeADTS(f *os.File) (core.AudioFormat, error) {
	af := core.AudioFormat{Codec: "aac"}
	var h [7]byte
	if _, err := f.ReadAt(h[:], 0); err == nil {
		rates := [16]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}
		af.SampleRate = rates[h[2]>>2&15]
		af.Channels = int(h[2]&1)<<2 | int(h[3]>>6)
	}
	return af, codec.Unsupported("aac audio")
}

// IsUnsupported reports whether err says the file's codec cannot be played.
func IsUnsupported(err error) bool { return errors.Is(err, ErrUnsupported) }
