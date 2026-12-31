// Package wave reads uncompressed PCM from WAV (RIFF, RF64) and AIFF/AIFF-C
// files: integers of 8 to 32 bits and 32-bit floats, in either byte order.
// Nothing is converted: an integer sample comes out with the value it has in
// the file.
package wave

import (
	"encoding/binary"
	"fmt"
	"io"
	"time"

	"github.com/azvyae/swara/internal/audio/codec"
	"github.com/azvyae/swara/internal/core"
)

// layout says where the samples are in the file and how they are stored.
type layout struct {
	codec     string
	rate      int
	channels  int
	bits      int   // valid bits per sample
	container int   // bytes per sample in the file
	float     bool  // IEEE float32
	big       bool  // big-endian
	unsigned  bool  // 8-bit WAV: offset binary
	dataOff   int64 // file offset of the first sample
	dataLen   int64 // bytes of sample data
}

func (l layout) frameBytes() int { return l.container * l.channels }
func (l layout) frames() int64   { return l.dataLen / int64(l.frameBytes()) }

func (l layout) format() core.AudioFormat {
	return core.AudioFormat{
		Codec:       l.codec,
		Lossless:    true,
		SampleRate:  l.rate,
		BitDepth:    l.bits,
		Channels:    l.channels,
		BitrateKbps: (l.rate*l.frameBytes()*8 + 500) / 1000,
	}
}

// check refuses layouts the decoder cannot represent and clips the data
// length to what the file really holds.
func (l *layout) check(size int64) error {
	switch {
	case l.channels < 1 || l.channels > 64:
		return codec.Corrupt("%s: %d channels", l.codec, l.channels)
	case l.rate < 1:
		return codec.Corrupt("%s: sample rate %d", l.codec, l.rate)
	case l.container < 1 || l.container > 4 || l.bits < 1 || l.bits > l.container*8:
		return codec.Unsupported("%s with %d-bit samples in %d bytes", l.codec, l.bits, l.container)
	case l.float && l.bits != 32:
		return codec.Unsupported("%s with %d-bit float samples", l.codec, l.bits)
	case l.dataOff <= 0:
		return codec.Corrupt("%s: no sample data", l.codec)
	}
	if rest := size - l.dataOff; l.dataLen > rest || l.dataLen <= 0 {
		// A recording that was cut off, or a streamed file with no length:
		// play what is there.
		l.dataLen = max(rest, 0)
	}
	l.dataLen -= l.dataLen % int64(l.frameBytes())
	return nil
}

// Decoder reads PCM frames from a WAV or AIFF file.
type Decoder struct {
	rs  io.ReadSeeker
	l   layout
	pos int64 // next frame
	raw []byte
}

// Open parses the header of a WAV or AIFF file.
func Open(rs io.ReadSeeker) (*Decoder, error) {
	l, err := parse(rs)
	if err != nil {
		return nil, err
	}
	d := &Decoder{rs: rs, l: l}
	if _, err := rs.Seek(l.dataOff, io.SeekStart); err != nil {
		return nil, err
	}
	return d, nil
}

// Probe reads the header of a WAV or AIFF file.
func Probe(rs io.ReadSeeker, size int64) (core.AudioFormat, time.Duration, error) {
	l, err := parse(rs)
	if err != nil {
		return core.AudioFormat{}, 0, err
	}
	return l.format(), time.Duration(l.frames()) * time.Second / time.Duration(l.rate), nil
}

func parse(rs io.ReadSeeker) (layout, error) {
	size, err := rs.Seek(0, io.SeekEnd)
	if err != nil {
		return layout{}, err
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return layout{}, err
	}
	var id [12]byte
	if _, err := io.ReadFull(rs, id[:]); err != nil {
		return layout{}, codec.Corrupt("file is too short for a WAV or AIFF header")
	}
	var l layout
	switch {
	case (string(id[:4]) == "RIFF" || string(id[:4]) == "RF64" || string(id[:4]) == "BW64") && string(id[8:]) == "WAVE":
		l, err = parseWAV(rs, size)
	case string(id[:4]) == "FORM" && (string(id[8:]) == "AIFF" || string(id[8:]) == "AIFC"):
		l, err = parseAIFF(rs, size, string(id[8:]) == "AIFC")
	default:
		return layout{}, codec.Corrupt("not a WAV or AIFF file")
	}
	if err != nil {
		return layout{}, err
	}
	if err := l.check(size); err != nil {
		return layout{}, err
	}
	return l, nil
}

// chunks walks the chunks of a RIFF or IFF file from offset 12 and calls fn
// with each ID, payload offset and payload length. fn returns true to stop.
func chunks(rs io.ReadSeeker, size int64, order binary.ByteOrder, fn func(id string, off, n int64) (bool, error)) error {
	off := int64(12)
	var h [8]byte
	for off+8 <= size {
		if _, err := rs.Seek(off, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.ReadFull(rs, h[:]); err != nil {
			return nil // a cut-off chunk header ends the list
		}
		n := int64(order.Uint32(h[4:]))
		stop, err := fn(string(h[:4]), off+8, n)
		if err != nil || stop {
			return err
		}
		off += 8 + n + n&1 // chunks are padded to an even length
	}
	return nil
}

func parseWAV(rs io.ReadSeeker, size int64) (layout, error) {
	l := layout{codec: "wav"}
	haveFmt := false
	var data64 int64 = -1
	err := chunks(rs, size, binary.LittleEndian, func(id string, off, n int64) (bool, error) {
		switch id {
		case "ds64":
			var b [28]byte
			if n < 28 {
				return false, codec.Corrupt("wav: short ds64 chunk")
			}
			if _, err := io.ReadFull(rs, b[:]); err != nil {
				return false, codec.Corrupt("wav: short ds64 chunk")
			}
			data64 = int64(binary.LittleEndian.Uint64(b[8:]))
		case "fmt ":
			var b [40]byte
			if n < 16 {
				return false, codec.Corrupt("wav: short fmt chunk")
			}
			have := min(n, 40)
			if _, err := io.ReadFull(rs, b[:have]); err != nil {
				return false, codec.Corrupt("wav: short fmt chunk")
			}
			tag := binary.LittleEndian.Uint16(b[0:])
			l.channels = int(binary.LittleEndian.Uint16(b[2:]))
			l.rate = int(binary.LittleEndian.Uint32(b[4:]))
			align := int(binary.LittleEndian.Uint16(b[12:]))
			l.bits = int(binary.LittleEndian.Uint16(b[14:]))
			if tag == 0xfffe {
				// WAVE_FORMAT_EXTENSIBLE: the real tag starts the SubFormat
				// GUID and the valid bits may be fewer than the container's.
				if have < 40 {
					return false, codec.Corrupt("wav: short extensible fmt chunk")
				}
				if valid := int(binary.LittleEndian.Uint16(b[18:])); valid > 0 && valid <= l.bits {
					l.bits = valid
				}
				tag = binary.LittleEndian.Uint16(b[24:])
			}
			switch tag {
			case 1:
			case 3:
				l.float = true
			default:
				return false, codec.Unsupported("wav with format tag 0x%04x", tag)
			}
			if l.channels > 0 {
				l.container = align / l.channels
			}
			if l.container == 0 {
				l.container = (int(binary.LittleEndian.Uint16(b[14:])) + 7) / 8
			}
			l.unsigned = l.container == 1
			haveFmt = true
		case "data":
			l.dataOff, l.dataLen = off, n
			if n == 0xffffffff && data64 >= 0 {
				l.dataLen = data64
			}
			return haveFmt, nil
		}
		return false, nil
	})
	if err != nil {
		return l, err
	}
	if !haveFmt {
		return l, codec.Corrupt("wav: no fmt chunk")
	}
	return l, nil
}

func parseAIFF(rs io.ReadSeeker, size int64, aifc bool) (layout, error) {
	l := layout{codec: "aiff", big: true}
	haveComm := false
	err := chunks(rs, size, binary.BigEndian, func(id string, off, n int64) (bool, error) {
		switch id {
		case "COMM":
			var b [22]byte
			need := int64(18)
			if aifc {
				need = 22
			}
			if n < need {
				return false, codec.Corrupt("aiff: short COMM chunk")
			}
			if _, err := io.ReadFull(rs, b[:need]); err != nil {
				return false, codec.Corrupt("aiff: short COMM chunk")
			}
			l.channels = int(binary.BigEndian.Uint16(b[0:]))
			l.bits = int(binary.BigEndian.Uint16(b[6:]))
			l.rate = extended(b[8:18])
			l.container = (l.bits + 7) / 8
			if aifc {
				switch kind := string(b[18:22]); kind {
				case "NONE", "twos", "in24", "in32":
				case "sowt":
					l.big = false
				case "fl32", "FL32":
					l.float = true
				case "raw ":
					l.unsigned = true
				default:
					return false, codec.Unsupported("aiff-c with %q compression", kind)
				}
			}
			haveComm = true
		case "SSND":
			var b [8]byte
			if n < 8 {
				return false, codec.Corrupt("aiff: short SSND chunk")
			}
			if _, err := io.ReadFull(rs, b[:]); err != nil {
				return false, codec.Corrupt("aiff: short SSND chunk")
			}
			skip := int64(binary.BigEndian.Uint32(b[0:]))
			l.dataOff, l.dataLen = off+8+skip, n-8-skip
		}
		return haveComm && l.dataOff > 0, nil
	})
	if err != nil {
		return l, err
	}
	if !haveComm {
		return l, codec.Corrupt("aiff: no COMM chunk")
	}
	return l, nil
}

// extended converts an 80-bit IEEE 754 extended number, which is how AIFF
// stores the sample rate, to an integer.
func extended(b []byte) int {
	exp := int(binary.BigEndian.Uint16(b[0:])&0x7fff) - 16383
	mant := binary.BigEndian.Uint64(b[2:])
	if exp < 0 || exp > 62 {
		return 0
	}
	return int((mant>>(62-uint(exp)) + 1) >> 1)
}

// Format implements codec.Decoder.
func (d *Decoder) Format() core.AudioFormat { return d.l.format() }

// Float implements codec.Decoder.
func (d *Decoder) Float() bool { return d.l.float }

// Frames implements codec.Decoder.
func (d *Decoder) Frames() int64 { return d.l.frames() }

// SeekFrame implements codec.Decoder.
func (d *Decoder) SeekFrame(frame int64) error {
	if frame < 0 || frame > d.l.frames() {
		return fmt.Errorf("%s: seek to frame %d outside 0..%d", d.l.codec, frame, d.l.frames())
	}
	if _, err := d.rs.Seek(d.l.dataOff+frame*int64(d.l.frameBytes()), io.SeekStart); err != nil {
		return err
	}
	d.pos = frame
	return nil
}

// Read implements codec.Decoder.
func (d *Decoder) Read(dst []int32) (int, error) {
	l := &d.l
	want := int64(len(dst) / l.channels)
	if rest := l.frames() - d.pos; want > rest {
		want = rest
	}
	if want <= 0 {
		return 0, io.EOF
	}
	fb := l.frameBytes()
	if want > int64(64<<10/fb) {
		want = max(int64(64<<10/fb), 1)
	}
	if need := int(want) * fb; cap(d.raw) < need {
		d.raw = make([]byte, max(need, 64<<10))
	}
	raw := d.raw[:int(want)*fb]
	got, err := io.ReadFull(d.rs, raw)
	frames := got / fb
	if frames == 0 {
		if err == nil || err == io.EOF || err == io.ErrUnexpectedEOF {
			return 0, codec.Corrupt("%s: sample data ends at frame %d of %d", l.codec, d.pos, l.frames())
		}
		return 0, err
	}
	raw = raw[:frames*fb]
	out := dst[:frames*l.channels]
	shift := uint(l.container*8 - l.bits)
	switch {
	case l.float && l.big:
		for i := range out {
			out[i] = int32(binary.BigEndian.Uint32(raw[4*i:]))
		}
	case l.float:
		for i := range out {
			out[i] = int32(binary.LittleEndian.Uint32(raw[4*i:]))
		}
	case l.container == 1 && l.unsigned:
		for i := range out {
			out[i] = (int32(raw[i]) - 128) >> shift
		}
	case l.container == 1:
		for i := range out {
			out[i] = int32(int8(raw[i])) >> shift
		}
	case l.container == 2 && l.big:
		for i := range out {
			out[i] = int32(int16(binary.BigEndian.Uint16(raw[2*i:]))) >> shift
		}
	case l.container == 2:
		for i := range out {
			out[i] = int32(int16(binary.LittleEndian.Uint16(raw[2*i:]))) >> shift
		}
	case l.container == 3 && l.big:
		for i := range out {
			b := raw[3*i : 3*i+3]
			out[i] = (int32(int8(b[0]))<<16 | int32(b[1])<<8 | int32(b[2])) >> shift
		}
	case l.container == 3:
		for i := range out {
			b := raw[3*i : 3*i+3]
			out[i] = (int32(int8(b[2]))<<16 | int32(b[1])<<8 | int32(b[0])) >> shift
		}
	case l.big:
		for i := range out {
			out[i] = int32(binary.BigEndian.Uint32(raw[4*i:])) >> shift
		}
	default:
		for i := range out {
			out[i] = int32(binary.LittleEndian.Uint32(raw[4*i:])) >> shift
		}
	}
	d.pos += int64(frames)
	return frames, nil
}
