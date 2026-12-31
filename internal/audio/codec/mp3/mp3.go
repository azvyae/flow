// Package mp3 plays MPEG-1/2/2.5 Layer III audio. Decoding is done by
// github.com/tphakala/go-mp3 (a pure Go port of minimp3); this package adds
// the Swara decoder interface and a header-only probe.
//
// MP3 is lossy: the decoder yields 32-bit float samples in [-1, 1] at the
// stream's sample rate, with the encoder delay and padding removed when the
// file carries a LAME gapless tag.
package mp3

import (
	"encoding/binary"
	"fmt"
	"io"
	"time"

	"github.com/tphakala/go-mp3/pcm"

	"github.com/azvyae/swara/internal/audio/codec"
	"github.com/azvyae/swara/internal/core"
)

// Decoder reads one MP3 stream.
type Decoder struct {
	dec   *pcm.Decoder
	info  pcm.Info
	size  int64
	pos   int64
	raw   []byte
	ended bool
}

// Open starts decoding an MP3 file.
func Open(rs io.ReadSeeker) (*Decoder, error) {
	size, err := rs.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	dec, err := pcm.NewDecoder(rs, pcm.WithF32())
	if err != nil {
		return nil, codec.Corrupt("mp3: %v", err)
	}
	info := dec.Info()
	if info.SampleRate <= 0 || info.Channels < 1 || info.Channels > 2 {
		return nil, codec.Corrupt("mp3: %d Hz, %d channels", info.SampleRate, info.Channels)
	}
	return &Decoder{dec: dec, info: info, size: size}, nil
}

// Format implements codec.Decoder.
func (d *Decoder) Format() core.AudioFormat {
	return core.AudioFormat{
		Codec:       "mp3",
		SampleRate:  d.info.SampleRate,
		Channels:    d.info.Channels,
		BitrateKbps: codec.Bitrate(d.size, int64(d.info.TotalSamples), d.info.SampleRate),
	}
}

// Float implements codec.Decoder: MP3 decodes to float32.
func (d *Decoder) Float() bool { return true }

// Frames implements codec.Decoder. Without a Xing or VBRI header the number
// is an estimate from the file size; the end of the stream is what counts.
func (d *Decoder) Frames() int64 { return int64(d.info.TotalSamples) }

// SeekFrame implements codec.Decoder.
func (d *Decoder) SeekFrame(frame int64) error {
	if frame < 0 {
		return fmt.Errorf("mp3: seek to frame %d", frame)
	}
	at, err := d.dec.SeekToSample(frame)
	if err != nil {
		return fmt.Errorf("mp3: seek: %w", err)
	}
	d.pos, d.ended = at, false
	return nil
}

// Read implements codec.Decoder.
func (d *Decoder) Read(dst []int32) (int, error) {
	if d.ended {
		return 0, io.EOF
	}
	nch := d.info.Channels
	want := len(dst) / nch * nch * 4
	if want == 0 {
		return 0, nil
	}
	if cap(d.raw) < want {
		d.raw = make([]byte, want)
	}
	raw := d.raw[:want]
	got := 0
	var err error
	for got < want && err == nil {
		var n int
		n, err = d.dec.Read(raw[got:])
		got += n
	}
	frames := got / (4 * nch)
	for i := 0; i < frames*nch; i++ {
		dst[i] = int32(binary.LittleEndian.Uint32(raw[4*i:]))
	}
	d.pos += int64(frames)
	switch {
	case err == nil:
		return frames, nil
	case err == io.EOF:
		d.ended = true
		if frames == 0 {
			return 0, io.EOF
		}
		return frames, nil
	case frames > 0:
		// The error is latched by the decoder and comes back on the next call.
		return frames, nil
	}
	return 0, codec.Corrupt("mp3: %v", err)
}

var (
	bitratesV1 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	bitratesV2 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	ratesV1    = [4]int{44100, 48000, 32000, 0}
)

// header is a parsed Layer III frame header.
type header struct {
	rate, channels int
	bitrate        int // kbit/s, 0 = free format
	perFrame       int // samples per frame
	size           int // bytes, 0 = free format
	sideInfo       int // bytes between the header and the main data
}

func parseHeader(b []byte) (header, bool) {
	var h header
	if len(b) < 4 || b[0] != 0xff || b[1]&0xe0 != 0xe0 {
		return h, false
	}
	version := b[1] >> 3 & 3 // 0 = MPEG 2.5, 2 = MPEG 2, 3 = MPEG 1
	layer := b[1] >> 1 & 3   // 1 = Layer III
	if version == 1 || layer != 1 {
		return h, false
	}
	bitrate, rate := b[2]>>4, b[2]>>2&3
	if bitrate == 15 || rate == 3 {
		return h, false
	}
	h.channels = 2
	if b[3]>>6 == 3 {
		h.channels = 1
	}
	padding := int(b[2] >> 1 & 1)
	if version == 3 {
		h.rate, h.bitrate, h.perFrame = ratesV1[rate], bitratesV1[bitrate], 1152
		h.sideInfo = 32
		if h.channels == 1 {
			h.sideInfo = 17
		}
	} else {
		h.rate, h.bitrate, h.perFrame = ratesV1[rate]/2, bitratesV2[bitrate], 576
		if version == 0 {
			h.rate /= 2
		}
		h.sideInfo = 17
		if h.channels == 1 {
			h.sideInfo = 9
		}
	}
	if h.bitrate > 0 {
		h.size = h.perFrame/8*h.bitrate*1000/h.rate + padding
	}
	return h, true
}

// Probe reads the first frame of an MP3 file and works out the length from
// its Xing/Info or VBRI header. Without one the length is estimated from the
// file size and the bitrate of the first frame. It reads a few kilobytes.
func Probe(rs io.ReadSeeker, size int64) (core.AudioFormat, time.Duration, error) {
	var f core.AudioFormat
	buf := make([]byte, 16<<10)
	start := int64(0)
	// Skip ID3v2 tags, which may be megabytes of cover art.
	for range 4 {
		if _, err := rs.Seek(start, io.SeekStart); err != nil {
			return f, 0, err
		}
		n, _ := io.ReadFull(rs, buf[:10])
		if n < 10 || string(buf[:3]) != "ID3" {
			break
		}
		start += 10 + int64(buf[6]&0x7f)<<21 + int64(buf[7]&0x7f)<<14 + int64(buf[8]&0x7f)<<7 + int64(buf[9]&0x7f)
		if buf[5]&0x10 != 0 {
			start += 10
		}
	}
	// The first frame: two headers in a row that agree, so that a stray
	// 0xFFE in junk is not taken for one. The search is bounded.
	var h header
	found := false
	for scanned := 0; scanned < 256<<10 && !found; {
		if _, err := rs.Seek(start, io.SeekStart); err != nil {
			return f, 0, err
		}
		n, _ := io.ReadFull(rs, buf)
		if n < 4 {
			break
		}
		step := n - 3
		for i := 0; i+4 <= n; i++ {
			c, ok := parseHeader(buf[i:])
			if !ok {
				continue
			}
			if c.size > 0 && i+c.size+4 <= n {
				next, ok := parseHeader(buf[i+c.size:])
				if !ok || next.rate != c.rate {
					continue
				}
			} else if c.size > 0 && int64(i+c.size+4) <= size-start && i > 0 {
				// The next header is outside the buffer: read again from here.
				step = i
				break
			}
			h, found = c, true
			start += int64(i)
			if i+c.size <= n {
				buf = buf[i : i+max(c.size, 4)]
			} else {
				buf = buf[i:n]
			}
			break
		}
		if !found {
			start += int64(step)
			scanned += step
		}
	}
	if !found {
		return f, 0, codec.Corrupt("mp3: no frame found")
	}
	f = core.AudioFormat{Codec: "mp3", SampleRate: h.rate, Channels: h.channels, BitrateKbps: h.bitrate}

	audio := size - start
	var tail [128]byte
	if size >= start+128 {
		if _, err := rs.Seek(size-128, io.SeekStart); err == nil {
			if n, _ := io.ReadFull(rs, tail[:]); n == 128 && string(tail[:3]) == "TAG" {
				audio -= 128
			}
		}
	}

	frames := int64(-1) // samples per channel
	if x := 4 + h.sideInfo; len(buf) >= x+16 && (string(buf[x:x+4]) == "Xing" || string(buf[x:x+4]) == "Info") {
		flags := binary.BigEndian.Uint32(buf[x+4:])
		p := x + 8
		if flags&1 != 0 && len(buf) >= p+4 {
			n := int64(binary.BigEndian.Uint32(buf[p:]))
			frames = n * int64(h.perFrame)
			p += 4
			if flags&2 != 0 {
				p += 4
			}
			if flags&4 != 0 {
				p += 100
			}
			if flags&8 != 0 {
				p += 4
			}
			// The LAME extension: encoder delay and padding, 12 bits each.
			if len(buf) >= p+24 && n > 0 {
				delay := int64(buf[p+21])<<4 | int64(buf[p+22])>>4
				padding := int64(buf[p+22]&15)<<8 | int64(buf[p+23])
				if trimmed := frames - delay - padding; (delay > 0 || padding > 0) && trimmed > 0 {
					frames = trimmed
				}
			}
			audio -= int64(h.size)
		}
	} else if len(buf) >= 36+18 && string(buf[36:40]) == "VBRI" {
		frames = int64(binary.BigEndian.Uint32(buf[36+14:])) * int64(h.perFrame)
		audio -= int64(h.size)
	}
	if frames > 0 {
		dur := time.Duration(float64(frames) / float64(h.rate) * float64(time.Second))
		f.BitrateKbps = codec.Bitrate(audio, frames, h.rate)
		return f, dur, nil
	}
	if h.bitrate == 0 {
		return f, 0, nil // free format without a frame count: length unknown
	}
	// Constant bitrate: bytes over bitrate.
	return f, time.Duration(float64(audio) * 8 / float64(h.bitrate*1000) * float64(time.Second)), nil
}
