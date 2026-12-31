// Package vorbis plays Ogg Vorbis audio. Decoding is done by
// github.com/jfreymuth/oggvorbis (pure Go); this package adds the Swara
// decoder interface and a probe that reads only the first and last Ogg page.
//
// Vorbis is lossy: the decoder yields 32-bit float samples in about [-1, 1]
// at the stream's sample rate.
package vorbis

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/jfreymuth/oggvorbis"

	"github.com/azvyae/swara/internal/audio/codec"
	"github.com/azvyae/swara/internal/core"
)

// Decoder reads one Ogg Vorbis stream.
type Decoder struct {
	r      *oggvorbis.Reader
	size   int64
	frames int64
	buf    []float32
}

// Open starts decoding an Ogg Vorbis file.
func Open(rs io.ReadSeeker) (*Decoder, error) {
	size, err := rs.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var head [64]byte
	n, _ := io.ReadFull(rs, head[:])
	if kind := oggCodec(head[:n]); kind != "vorbis" {
		if kind == "" {
			return nil, codec.Corrupt("not an Ogg Vorbis file")
		}
		return nil, codec.Unsupported("%s audio in Ogg", kind)
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	r, err := oggvorbis.NewReader(rs)
	if err != nil {
		return nil, codec.Corrupt("vorbis: %v", err)
	}
	if r.SampleRate() <= 0 || r.Channels() < 1 || r.Channels() > 8 {
		return nil, codec.Corrupt("vorbis: %d Hz, %d channels", r.SampleRate(), r.Channels())
	}
	return &Decoder{r: r, size: size, frames: r.Length()}, nil
}

// Format implements codec.Decoder.
func (d *Decoder) Format() core.AudioFormat {
	return core.AudioFormat{
		Codec:       "vorbis",
		SampleRate:  d.r.SampleRate(),
		Channels:    d.r.Channels(),
		BitrateKbps: codec.Bitrate(d.size, d.frames, d.r.SampleRate()),
	}
}

// Float implements codec.Decoder: Vorbis decodes to float32.
func (d *Decoder) Float() bool { return true }

// Frames implements codec.Decoder.
func (d *Decoder) Frames() int64 { return d.frames }

// SeekFrame implements codec.Decoder.
func (d *Decoder) SeekFrame(frame int64) error {
	if frame < 0 || (d.frames > 0 && frame > d.frames) {
		return fmt.Errorf("vorbis: seek to frame %d outside 0..%d", frame, d.frames)
	}
	if err := d.r.SetPosition(frame); err != nil {
		return fmt.Errorf("vorbis: seek: %w", err)
	}
	return nil
}

// Read implements codec.Decoder.
func (d *Decoder) Read(dst []int32) (int, error) {
	nch := d.r.Channels()
	want := len(dst) / nch * nch
	if want == 0 {
		return 0, nil
	}
	if cap(d.buf) < want {
		d.buf = make([]float32, want)
	}
	n, err := d.r.Read(d.buf[:want])
	for i, v := range d.buf[:n] {
		dst[i] = int32(math.Float32bits(v))
	}
	frames := n / nch
	switch {
	case frames > 0:
		return frames, nil
	case err == nil:
		return 0, nil
	case err == io.EOF:
		return 0, io.EOF
	}
	return 0, codec.Corrupt("vorbis: %v", err)
}

// oggCodec names the codec of an Ogg stream from its first page.
func oggCodec(page []byte) string {
	if len(page) < 28 || string(page[:4]) != "OggS" {
		return ""
	}
	segs := int(page[26])
	if len(page) < 27+segs+8 {
		return "unknown"
	}
	body := page[27+segs:]
	switch {
	case bytes.HasPrefix(body, []byte("\x01vorbis")):
		return "vorbis"
	case bytes.HasPrefix(body, []byte("OpusHead")):
		return "opus"
	case bytes.HasPrefix(body, []byte("\x7fFLAC")):
		return "flac"
	case bytes.HasPrefix(body, []byte("Speex")):
		return "speex"
	}
	return "unknown"
}

// Probe describes an Ogg audio file from its first page and takes the
// length from the last one. For a codec Swara cannot decode (Opus, FLAC in
// Ogg) it still returns what the pages say, together with an error that
// wraps codec.ErrUnsupported.
func Probe(rs io.ReadSeeker, size int64) (core.AudioFormat, time.Duration, error) {
	var f core.AudioFormat
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return f, 0, err
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(rs, head)
	head = head[:n]
	kind := oggCodec(head)
	if kind == "" {
		return f, 0, codec.Corrupt("not an Ogg file")
	}
	f.Codec = kind
	serial := binary.LittleEndian.Uint32(head[14:])
	body := head[27+int(head[26]):]
	var preSkip int64
	granuleRate := 0
	switch kind {
	case "vorbis":
		if len(body) < 28 {
			return f, 0, codec.Corrupt("vorbis: short identification header")
		}
		f.Channels = int(body[11])
		f.SampleRate = int(binary.LittleEndian.Uint32(body[12:]))
		if nominal := int32(binary.LittleEndian.Uint32(body[20:])); nominal > 0 {
			f.BitrateKbps = int(nominal+500) / 1000
		}
		granuleRate = f.SampleRate
	case "opus":
		if len(body) < 19 {
			return f, 0, codec.Corrupt("opus: short identification header")
		}
		f.Channels = int(body[9])
		f.SampleRate = 48000 // Opus always decodes at 48 kHz
		preSkip = int64(binary.LittleEndian.Uint16(body[10:]))
		granuleRate = 48000
	}
	if f.SampleRate <= 0 && kind == "vorbis" {
		return f, 0, codec.Corrupt("vorbis: sample rate 0")
	}
	var dur time.Duration
	if granuleRate > 0 {
		if last := lastGranule(rs, size, serial); last > preSkip {
			frames := last - preSkip
			dur = time.Duration(float64(frames) / float64(granuleRate) * float64(time.Second))
			if f.BitrateKbps == 0 || kind == "opus" {
				f.BitrateKbps = codec.Bitrate(size, frames, granuleRate)
			}
		}
	}
	if kind != "vorbis" {
		return f, dur, codec.Unsupported("%s audio in Ogg", kind)
	}
	return f, dur, nil
}

// lastGranule returns the granule position of the last page of the stream
// with the given serial number, or 0. An Ogg page is at most 65307 bytes, so
// the last one always starts in the final 64 KiB plus a little.
func lastGranule(rs io.ReadSeeker, size int64, serial uint32) int64 {
	const window = 66 << 10
	from := max(size-window, 0)
	if _, err := rs.Seek(from, io.SeekStart); err != nil {
		return 0
	}
	buf := make([]byte, size-from)
	n, _ := io.ReadFull(rs, buf)
	buf = buf[:n]
	for i := len(buf) - 27; i >= 0; i-- {
		if buf[i] != 'O' || string(buf[i:i+4]) != "OggS" || buf[i+4] != 0 {
			continue
		}
		if binary.LittleEndian.Uint32(buf[i+14:]) != serial {
			continue
		}
		if g := int64(binary.LittleEndian.Uint64(buf[i+6:])); g > 0 {
			return g
		}
	}
	return 0
}
