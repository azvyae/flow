// Package alac decodes Apple Lossless audio from MP4 files (.m4a) in pure
// Go, bit-exactly, at 16, 20, 24 and 32 bits.
//
// The bitstream format and its arithmetic follow Apple's open source
// reference decoder (Apache License 2.0, https://github.com/macosforge/alac).
// Channels come out in the order they are stored in the stream.
package alac

import (
	"encoding/binary"
	"fmt"
	"io"
	"math/bits"
	"sort"
	"time"

	"github.com/azvyae/swara/internal/audio/codec"
	"github.com/azvyae/swara/internal/core"
)

// config is the ALACSpecificConfig that travels in the 'alac' box.
type config struct {
	frameLength int // frames per packet (the last packet may hold fewer)
	bitDepth    int
	pb, mb, kb  uint32
	channels    int
	maxRun      int
	sampleRate  int
}

func parseConfig(b []byte) (config, error) {
	if len(b) < 24 {
		return config{}, codec.Corrupt("alac: short configuration")
	}
	c := config{
		frameLength: int(binary.BigEndian.Uint32(b[0:])),
		bitDepth:    int(b[5]),
		pb:          uint32(b[6]),
		mb:          uint32(b[7]),
		kb:          uint32(b[8]),
		channels:    int(b[9]),
		maxRun:      int(binary.BigEndian.Uint16(b[10:])),
		sampleRate:  int(binary.BigEndian.Uint32(b[20:])),
	}
	switch {
	case b[4] != 0:
		return c, codec.Unsupported("alac version %d", b[4])
	case c.bitDepth != 16 && c.bitDepth != 20 && c.bitDepth != 24 && c.bitDepth != 32:
		return c, codec.Unsupported("alac with %d bits per sample", c.bitDepth)
	case c.channels < 1 || c.channels > 8:
		return c, codec.Corrupt("alac: %d channels", c.channels)
	case c.frameLength < 1 || c.frameLength > 1<<16:
		return c, codec.Corrupt("alac: %d frames per packet", c.frameLength)
	case c.sampleRate < 1:
		return c, codec.Corrupt("alac: sample rate 0")
	case c.kb > 24:
		return c, codec.Corrupt("alac: invalid coding parameters")
	}
	return c, nil
}

// Decoder reads the ALAC track of an MP4 file.
type Decoder struct {
	rs    io.ReadSeeker
	size  int64
	t     *track
	cfg   config
	total int64

	packet  []byte  // the packet being decoded, zero-padded for the bit reader
	u, v    []int32 // the two channels of an element before unmixing
	pred    []int32 // residual
	low     []uint16
	out     []int32 // one decoded packet, interleaved
	have    int     // frames in out
	at      int     // next frame of out to hand out
	next    int     // next packet to decode
	pos     int64   // absolute frame of the next Read
	filePos int64   // where rs is, -1 = unknown
	err     error
}

// Open reads the MP4 index and the codec configuration.
func Open(rs io.ReadSeeker) (*Decoder, error) {
	t, err := readTrack(rs, true)
	if err != nil {
		return nil, err
	}
	if t.format != "alac" {
		return nil, codec.Unsupported("%s audio in MP4", codecName(t.format))
	}
	cfg, err := parseConfig(t.config)
	if err != nil {
		return nil, err
	}
	size, err := rs.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	n := cfg.frameLength
	d := &Decoder{
		rs: rs, size: size, t: t, cfg: cfg, filePos: -1,
		u: make([]int32, n), v: make([]int32, n), pred: make([]int32, n),
		low: make([]uint16, 2*n), out: make([]int32, n*cfg.channels),
	}
	d.total = t.starts[len(t.starts)-1]
	if t.timescale > 0 && t.timescale != cfg.sampleRate {
		// Times are not in frames: fall back to whole packets.
		d.total = int64(len(t.sizes)) * int64(n)
		for i := range t.starts {
			t.starts[i] = int64(i) * int64(n)
		}
	}
	return d, nil
}

// codecName maps an MP4 sample entry type to the codec names of core.
func codecName(format string) string {
	switch format {
	case "alac":
		return "alac"
	case "mp4a":
		return "aac"
	case "Opus":
		return "opus"
	case "fLaC":
		return "flac"
	}
	return format
}

// Probe describes the audio track of an MP4 file from its index. For a
// codec Swara cannot decode it still returns what the index says, together
// with an error that wraps codec.ErrUnsupported.
func Probe(rs io.ReadSeeker, size int64) (core.AudioFormat, time.Duration, error) {
	t, err := readTrack(rs, false)
	if err != nil {
		return core.AudioFormat{}, 0, err
	}
	f := core.AudioFormat{Codec: codecName(t.format), SampleRate: t.sampleRate, Channels: t.channels}
	scale := t.timescale
	if t.format == "alac" {
		cfg, err := parseConfig(t.config)
		if err != nil {
			return f, 0, err
		}
		f.Lossless, f.SampleRate, f.BitDepth, f.Channels = true, cfg.sampleRate, cfg.bitDepth, cfg.channels
		if scale == 0 {
			scale = cfg.sampleRate
		}
	} else if scale > 0 && (f.SampleRate == 0 || scale > 65535) {
		// The 16.16 field cannot hold rates above 65535 Hz.
		f.SampleRate = scale
	}
	var dur time.Duration
	if scale > 0 {
		dur = time.Duration(float64(t.frames) / float64(scale) * float64(time.Second))
		f.BitrateKbps = codec.Bitrate(size, t.frames, scale)
	}
	if t.format != "alac" {
		return f, dur, codec.Unsupported("%s audio in MP4", f.Codec)
	}
	return f, dur, nil
}

// Format implements codec.Decoder.
func (d *Decoder) Format() core.AudioFormat {
	return core.AudioFormat{
		Codec:       "alac",
		Lossless:    true,
		SampleRate:  d.cfg.sampleRate,
		BitDepth:    d.cfg.bitDepth,
		Channels:    d.cfg.channels,
		BitrateKbps: codec.Bitrate(d.size, d.total, d.cfg.sampleRate),
	}
}

// Float implements codec.Decoder: ALAC is always integer.
func (d *Decoder) Float() bool { return false }

// Frames implements codec.Decoder.
func (d *Decoder) Frames() int64 { return d.total }

// SeekFrame implements codec.Decoder.
func (d *Decoder) SeekFrame(frame int64) error {
	if frame < 0 || frame > d.total {
		return fmt.Errorf("alac: seek to frame %d outside 0..%d", frame, d.total)
	}
	d.err = nil
	d.have, d.at, d.pos = 0, 0, frame
	if frame == d.total {
		d.next = len(d.t.sizes)
		return nil
	}
	// The packet that holds the frame: the last one that starts at or before it.
	p := sort.Search(len(d.t.sizes), func(i int) bool { return d.t.starts[i+1] > frame })
	d.next = p
	if err := d.decodeNext(); err != nil {
		d.err = err
		return err
	}
	skip := int(frame - d.t.starts[p])
	if skip > d.have {
		skip = d.have
	}
	d.at = skip
	return nil
}

// Read implements codec.Decoder.
func (d *Decoder) Read(dst []int32) (int, error) {
	if d.err != nil {
		return 0, d.err
	}
	nch := d.cfg.channels
	want := len(dst) / nch
	done := 0
	for done < want && d.pos < d.total {
		if d.at >= d.have {
			if d.next >= len(d.t.sizes) {
				break
			}
			if err := d.decodeNext(); err != nil {
				d.err = err
				if done > 0 {
					return done, nil
				}
				return 0, err
			}
			continue
		}
		n := min(want-done, d.have-d.at)
		if rest := d.total - d.pos; int64(n) > rest {
			n = int(rest)
		}
		copy(dst[done*nch:], d.out[d.at*nch:(d.at+n)*nch])
		d.at += n
		d.pos += int64(n)
		done += n
	}
	if done == 0 {
		return 0, io.EOF
	}
	return done, nil
}

// decodeNext reads and decodes packet d.next into d.out.
func (d *Decoder) decodeNext() error {
	p := d.next
	off, size := d.t.offsets[p], int(d.t.sizes[p])
	if size == 0 || off < 0 || off+int64(size) > d.size {
		return codec.Corrupt("alac: packet %d lies outside the file", p)
	}
	if size > 1<<24 {
		return codec.Corrupt("alac: packet %d is %d bytes", p, size)
	}
	if cap(d.packet) < size+pad {
		d.packet = make([]byte, size+pad, 2*size+pad)
	}
	d.packet = d.packet[:size+pad]
	if d.filePos != off {
		if _, err := d.rs.Seek(off, io.SeekStart); err != nil {
			return err
		}
	}
	if _, err := io.ReadFull(d.rs, d.packet[:size]); err != nil {
		d.filePos = -1
		return codec.Corrupt("alac: packet %d cut off", p)
	}
	d.filePos = off + int64(size)
	clear(d.packet[size:])
	want := int(d.t.starts[p+1] - d.t.starts[p])
	n, err := d.decodePacket(d.packet, size)
	if err != nil {
		return fmt.Errorf("%w (packet %d)", err, p)
	}
	if want > 0 && want < n {
		n = want
	}
	d.have, d.at = n, 0
	d.next = p + 1
	return nil
}

// pad is the number of zero bytes kept after a packet, so that the 64-bit
// loads of the bit reader stay inside the slice even a few bytes past the
// end of a damaged packet.
const pad = 16

// bitReader reads big-endian bit fields from a packet in memory.
type bitReader struct {
	buf []byte
	pos uint // in bits
	end uint // in bits
}

// peek32 returns the 32 bits at an arbitrary bit position.
func (b *bitReader) peek32(pos uint) uint32 {
	return uint32(binary.BigEndian.Uint64(b.buf[pos>>3:]) << (pos & 7) >> 32)
}

// read returns the next n bits, n <= 32. Reading past the end yields zeros
// and leaves pos beyond end, which the caller checks once per element.
func (b *bitReader) read(n uint) uint32 {
	if n == 0 || b.pos+n > b.end {
		b.pos += n
		return 0
	}
	v := binary.BigEndian.Uint64(b.buf[b.pos>>3:]) << (b.pos & 7) >> (64 - n)
	b.pos += n
	return uint32(v)
}

func (b *bitReader) readSigned(n uint) int32 {
	return int32(b.read(n)<<(32-n)) >> (32 - n)
}

const (
	elemSCE = 0 // one channel
	elemCPE = 1 // a channel pair
	elemCCE = 2
	elemLFE = 3
	elemDSE = 4 // data, skipped
	elemPCE = 5
	elemFIL = 6 // filler, skipped
	elemEND = 7
)

// decodePacket decodes one packet into d.out and returns its frame count.
func (d *Decoder) decodePacket(buf []byte, size int) (int, error) {
	br := bitReader{buf: buf, end: uint(size) * 8}
	nch := d.cfg.channels
	channel := 0
	frames := d.cfg.frameLength
	for br.pos+3 <= br.end {
		switch tag := br.read(3); tag {
		case elemSCE, elemLFE:
			if channel+1 > nch {
				return 0, codec.Corrupt("alac: more channels than the header says")
			}
			n, err := d.element(&br, 1, channel, frames)
			if err != nil {
				return 0, err
			}
			frames = n
			channel++
		case elemCPE:
			if channel+2 > nch {
				return 0, codec.Corrupt("alac: more channels than the header says")
			}
			n, err := d.element(&br, 2, channel, frames)
			if err != nil {
				return 0, err
			}
			frames = n
			channel += 2
		case elemDSE:
			br.read(4)
			align := br.read(1)
			count := uint(br.read(8))
			if count == 255 {
				count += uint(br.read(8))
			}
			if align != 0 {
				br.pos = (br.pos + 7) &^ 7
			}
			br.pos += count * 8
		case elemFIL:
			count := uint(br.read(4))
			if count == 15 {
				count += uint(br.read(8)) - 1
			}
			br.pos += count * 8
		case elemEND:
			if channel != nch {
				return 0, codec.Corrupt("alac: packet holds %d of %d channels", channel, nch)
			}
			return frames, nil
		default:
			return 0, codec.Unsupported("alac element type %d", tag)
		}
		if br.pos > br.end {
			return 0, codec.Corrupt("alac: packet ends early")
		}
		if channel >= nch {
			// Every channel is there; an end tag normally follows.
			return frames, nil
		}
	}
	return 0, codec.Corrupt("alac: packet ends early")
}

// element decodes a single channel (pair == 1) or a channel pair (pair ==
// 2) and writes it into d.out at the given channel index.
func (d *Decoder) element(br *bitReader, pair, channel, frames int) (int, error) {
	br.read(4) // element instance tag
	if br.read(12) != 0 {
		return 0, codec.Corrupt("alac: invalid element header")
	}
	header := br.read(4)
	partial := header>>3 != 0
	shiftBytes := uint(header >> 1 & 3)
	escape := header&1 != 0
	if shiftBytes == 3 {
		return 0, codec.Corrupt("alac: invalid element header")
	}
	depth := uint(d.cfg.bitDepth)
	chanBits := depth - shiftBytes*8 + uint(pair-1)
	if partial {
		frames = int(br.read(32))
	}
	if frames < 1 || frames > d.cfg.frameLength {
		return 0, codec.Corrupt("alac: packet with %d frames", frames)
	}
	u, v := d.u[:frames], d.v[:frames]
	var mixBits uint
	var mixRes int32
	shift := shiftBytes * 8
	if !escape {
		if chanBits > 32 || chanBits < 1 {
			return 0, codec.Unsupported("alac with %d-bit channels", chanBits)
		}
		mixBits = uint(br.read(8))
		mixRes = int32(int8(br.read(8)))
		var mode, den [2]uint
		var pbFactor [2]uint32
		var num [2]int
		var coefs [2][32]int16
		for c := 0; c < pair; c++ {
			h := br.read(8)
			mode[c], den[c] = uint(h>>4), uint(h&15)
			h = br.read(8)
			pbFactor[c], num[c] = h>>5, int(h&31)
			for i := 0; i < num[c]; i++ {
				coefs[c][i] = int16(br.read(16))
			}
		}
		// The low bytes of wide samples are stored raw, before the
		// compressed part.
		lowBits := bitReader{buf: br.buf, pos: br.pos, end: br.end}
		if shift != 0 {
			br.pos += shift * uint(pair) * uint(frames)
		}
		if br.pos > br.end {
			return 0, codec.Corrupt("alac: packet ends early")
		}
		for c := 0; c < pair; c++ {
			dst := u
			if c == 1 {
				dst = v
			}
			pred := d.pred[:frames]
			if err := golomb(br, pred, chanBits, d.cfg.mb, d.cfg.pb*pbFactor[c]/4, d.cfg.kb); err != nil {
				return 0, err
			}
			if mode[c] != 0 {
				unpredict(pred, pred, nil, 31, chanBits, 0)
			}
			unpredict(pred, dst, coefs[c][:num[c]], num[c], chanBits, den[c])
		}
		if shift != 0 {
			low := d.low[:pair*frames]
			for i := range low {
				low[i] = uint16(lowBits.read(shift))
			}
		}
	} else {
		// Uncompressed samples at the full bit depth.
		for i := 0; i < frames; i++ {
			u[i] = br.readSigned(depth)
			if pair == 2 {
				v[i] = br.readSigned(depth)
			}
		}
		shift = 0
	}
	if br.pos > br.end {
		return 0, codec.Corrupt("alac: packet ends early")
	}
	nch := d.cfg.channels
	out := d.out[channel:]
	if pair == 1 {
		for i, s := range u {
			if shift != 0 {
				s = s<<shift | int32(d.low[i])
			}
			out[i*nch] = s
		}
		return frames, nil
	}
	for i := range u {
		l, r := u[i], v[i]
		if mixRes != 0 {
			l = u[i] + v[i] - (mixRes*v[i])>>mixBits
			r = l - v[i]
		}
		if shift != 0 {
			l = l<<shift | int32(d.low[2*i])
			r = r<<shift | int32(d.low[2*i+1])
		}
		out[i*nch] = l
		out[i*nch+1] = r
	}
	return frames, nil
}

const (
	qbShift   = 9
	qb        = 1 << qbShift
	mmulShift = 2
	mdenShift = qbShift - mmulShift - 1
	moff      = 1 << (mdenShift - 2)
	bitOff    = 24
	maxPrefix = 9
	maxRunBit = 16
)

// golomb decodes len(out) residuals with the adaptive Golomb-Rice code.
// maxSize is the width of an escaped value in bits.
func golomb(br *bitReader, out []int32, maxSize uint, mb0, pb, kb uint32) error {
	wb := uint32(1)<<kb - 1
	mb := mb0
	pos := br.pos
	var zmode uint32
	for c := 0; c < len(out); {
		if pos >= br.end {
			return codec.Corrupt("alac: packet ends early")
		}
		m := mb >> qbShift
		k := uint32(bits.Len32(m+3)) - 1
		if k > kb {
			k = kb
		}
		m = 1<<k - 1

		// One value: a unary prefix, then k bits, or an escape.
		stream := br.peek32(pos)
		n := uint32(bits.LeadingZeros32(^stream))
		if n >= maxPrefix {
			n = uint32(binary.BigEndian.Uint64(br.buf[(pos+maxPrefix)>>3:]) << ((pos + maxPrefix) & 7) >> (64 - maxSize))
			pos += maxPrefix + maxSize
		} else {
			pos += uint(n) + 1
			if k != 1 {
				v := stream << (n + 1) >> (32 - k)
				pos += uint(k) - 1
				n *= m
				if v >= 2 {
					n += v - 1
					pos++
				}
			}
		}

		// The lowest bit is the sign.
		nd := n + zmode
		val := int32((nd + 1) >> 1)
		if nd&1 != 0 {
			val = -val
		}
		out[c] = val
		c++

		mb = pb*nd + mb - (pb*mb)>>qbShift
		if n > 0xffff {
			mb = 0xffff
		}
		zmode = 0

		// A run of zeros follows when the running mean got small.
		if mb<<mmulShift < qb && c < len(out) {
			if pos >= br.end {
				return codec.Corrupt("alac: packet ends early")
			}
			zmode = 1
			k := uint32(bits.LeadingZeros32(mb)) - bitOff + (mb+moff)>>mdenShift
			mz := (uint32(1)<<k - 1) & wb
			stream := br.peek32(pos)
			pre := uint32(bits.LeadingZeros32(^stream))
			var run uint32
			if pre >= maxPrefix {
				run = stream << maxPrefix >> (32 - maxRunBit)
				pos += maxPrefix + maxRunBit
			} else {
				pos += uint(pre) + 1
				v := stream << (pre + 1) >> (32 - k)
				pos += uint(k)
				run = pre*mz + v - 1
				if v < 2 {
					run -= v - 1
					pos--
				}
			}
			if run > uint32(len(out)-c) {
				return codec.Corrupt("alac: run of zeros longer than the packet")
			}
			clear(out[c : c+int(run)])
			c += int(run)
			if run >= 65535 {
				zmode = 0
			}
			mb = 0
		}
	}
	if pos > br.end {
		return codec.Corrupt("alac: packet ends early")
	}
	br.pos = pos
	return nil
}

func sign(v int32) int32 {
	return int32(uint32(-v)>>31) | v>>31
}

// unpredict runs the adaptive linear predictor: residuals in, samples out.
// in and out may be the same slice. active == 31 is the plain first-order
// mode used for the optional second pass.
func unpredict(in, out []int32, coefs []int16, active int, chanBits, den uint) {
	if len(in) == 0 {
		return
	}
	ext := 32 - chanBits
	out[0] = in[0]
	if active == 0 {
		copy(out[1:], in[1:])
		return
	}
	if active == 31 {
		prev := out[0]
		for j := 1; j < len(in); j++ {
			prev = (in[j] + prev) << ext >> ext
			out[j] = prev
		}
		return
	}
	// The first samples only have a first-order prediction.
	for j := 1; j <= active && j < len(in); j++ {
		out[j] = (in[j] + out[j-1]) << ext >> ext
	}
	var half int32
	if den > 0 {
		half = 1 << (den - 1)
	}
	lim := active + 1
	for j := lim; j < len(in); j++ {
		top := out[j-lim]
		past := out[j-active : j] // past[active-1-k] is the sample k steps back
		var sum int32
		for k, c := range coefs {
			sum += int32(c) * (past[active-1-k] - top)
		}
		del := in[j]
		rest := del
		out[j] = (del + top + (sum+half)>>den) << ext >> ext
		// Nudge the coefficients towards the sign of the error.
		if del > 0 {
			for k := active - 1; k >= 0; k-- {
				dd := top - past[active-1-k]
				sg := sign(dd)
				coefs[k] -= int16(sg)
				rest -= int32(active-k) * ((sg * dd) >> den)
				if rest <= 0 {
					break
				}
			}
		} else if del < 0 {
			for k := active - 1; k >= 0; k-- {
				dd := top - past[active-1-k]
				sg := sign(dd)
				coefs[k] += int16(sg)
				rest -= int32(active-k) * ((-sg * dd) >> den)
				if rest >= 0 {
					break
				}
			}
		}
	}
}
