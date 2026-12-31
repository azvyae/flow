// Package flac decodes FLAC (RFC 9639) in pure Go, bit-exactly, at any bit
// depth from 4 to 32 and with up to 8 channels. Seeking is sample-accurate
// and does not need a seek table.
package flac

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"time"

	"github.com/azvyae/swara/internal/audio/codec"
	"github.com/azvyae/swara/internal/core"
)

// StreamInfo is the mandatory first metadata block.
type StreamInfo struct {
	MinBlock, MaxBlock int
	MinFrame, MaxFrame int // bytes, 0 = unknown
	SampleRate         int
	Channels           int
	BitDepth           int
	Total              int64    // frames, 0 = unknown
	MD5                [16]byte // of the decoded PCM, all zero = not set
}

type seekPoint struct {
	sample int64
	offset int64 // from the first frame
}

// Decoder reads one FLAC stream.
type Decoder struct {
	br    bitReader
	size  int64
	first int64 // file offset of the first frame
	info  StreamInfo
	seeks []seekPoint
	total int64

	ch       [8][]int32
	wide     []int64 // the 33-bit side channel of a 32-bit stream
	block    int     // frames in the decoded block
	blockPos int     // next frame of the block to hand out
	blockAt  int64   // absolute frame number of the block
	pos      int64   // absolute frame number of the next Read
	err      error   // a decode error, returned by every Read until the next SeekFrame
}

// frameHeader is what the decoder needs from a frame header.
type frameHeader struct {
	block    int
	channels int
	assign   int // 0 independent, 1 left/side, 2 side/right, 3 mid/side
	bps      uint
	sample   int64 // number of the first sample in the frame
	size     int   // bytes of the header including its CRC
}

var errNoHeader = errors.New("flac: no frame header here")

// Open reads the metadata and gets ready to decode the first frame.
func Open(rs io.ReadSeeker) (*Decoder, error) {
	d := &Decoder{}
	size, err := rs.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	d.size = size
	info, seeks, first, err := readMetadata(rs, true)
	if err != nil {
		return nil, err
	}
	d.info, d.seeks, d.first = info, seeks, first
	d.br.init(rs)
	// Frames larger than the buffers are refused in parseHeader, so a wrong
	// header cannot lead to an index out of range.
	maxBlock := info.MaxBlock
	if maxBlock < 16 {
		maxBlock = 65535
	}
	for c := 0; c < info.Channels; c++ {
		d.ch[c] = make([]int32, maxBlock)
	}
	if info.BitDepth == 32 && info.Channels == 2 {
		d.wide = make([]int64, maxBlock)
	}
	d.total = info.Total
	if d.total == 0 {
		if d.total, err = d.scanTotal(); err != nil {
			return nil, err
		}
	}
	if err := d.br.seek(d.first); err != nil {
		return nil, err
	}
	return d, nil
}

// Probe reads the stream description without decoding audio.
func Probe(rs io.ReadSeeker, size int64) (core.AudioFormat, time.Duration, error) {
	info, _, first, err := readMetadata(rs, false)
	if err != nil {
		return core.AudioFormat{}, 0, err
	}
	f := formatOf(info)
	var dur time.Duration
	if info.Total > 0 {
		dur = time.Duration(info.Total) * time.Second / time.Duration(info.SampleRate)
		f.BitrateKbps = codec.Bitrate(size-first, info.Total, info.SampleRate)
	}
	return f, dur, nil
}

func formatOf(info StreamInfo) core.AudioFormat {
	return core.AudioFormat{
		Codec:      "flac",
		Lossless:   true,
		SampleRate: info.SampleRate,
		BitDepth:   info.BitDepth,
		Channels:   info.Channels,
	}
}

// readMetadata parses the blocks before the audio. It returns the offset of
// the first frame.
func readMetadata(rs io.ReadSeeker, wantSeeks bool) (StreamInfo, []seekPoint, int64, error) {
	var info StreamInfo
	var seeks []seekPoint
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return info, nil, 0, err
	}
	var hdr [10]byte
	off := int64(0)
	for {
		if _, err := io.ReadFull(rs, hdr[:4]); err != nil {
			return info, nil, 0, codec.Corrupt("flac: no stream marker")
		}
		if string(hdr[:3]) != "ID3" {
			break
		}
		// An ID3v2 tag in front of the stream: skip it.
		if _, err := io.ReadFull(rs, hdr[4:10]); err != nil {
			return info, nil, 0, codec.Corrupt("flac: short ID3 tag")
		}
		tag := int64(hdr[6]&0x7f)<<21 | int64(hdr[7]&0x7f)<<14 | int64(hdr[8]&0x7f)<<7 | int64(hdr[9]&0x7f)
		off += 10 + tag
		if hdr[5]&0x10 != 0 {
			off += 10
		}
		if _, err := rs.Seek(off, io.SeekStart); err != nil {
			return info, nil, 0, err
		}
	}
	if string(hdr[:4]) != "fLaC" {
		return info, nil, 0, codec.Corrupt("flac: no stream marker")
	}
	off += 4
	haveInfo := false
	for last := false; !last; {
		if _, err := io.ReadFull(rs, hdr[:4]); err != nil {
			return info, nil, 0, codec.Corrupt("flac: metadata ends early")
		}
		last = hdr[0]&0x80 != 0
		kind := hdr[0] & 0x7f
		length := int64(hdr[1])<<16 | int64(hdr[2])<<8 | int64(hdr[3])
		off += 4
		switch {
		case kind == 0:
			var b [34]byte
			if length < 34 {
				return info, nil, 0, codec.Corrupt("flac: short STREAMINFO")
			}
			if _, err := io.ReadFull(rs, b[:]); err != nil {
				return info, nil, 0, codec.Corrupt("flac: metadata ends early")
			}
			info.MinBlock = int(binary.BigEndian.Uint16(b[0:]))
			info.MaxBlock = int(binary.BigEndian.Uint16(b[2:]))
			info.MinFrame = int(b[4])<<16 | int(b[5])<<8 | int(b[6])
			info.MaxFrame = int(b[7])<<16 | int(b[8])<<8 | int(b[9])
			x := binary.BigEndian.Uint64(b[10:])
			info.SampleRate = int(x >> 44)
			info.Channels = int(x>>41&7) + 1
			info.BitDepth = int(x>>36&31) + 1
			info.Total = int64(x & (1<<36 - 1))
			copy(info.MD5[:], b[18:])
			haveInfo = true
		case kind == 3 && wantSeeks && length <= 18*100_000:
			b := make([]byte, length)
			if _, err := io.ReadFull(rs, b); err != nil {
				return info, nil, 0, codec.Corrupt("flac: metadata ends early")
			}
			for ; len(b) >= 18; b = b[18:] {
				s := binary.BigEndian.Uint64(b)
				if s == 1<<64-1 {
					continue // placeholder point
				}
				seeks = append(seeks, seekPoint{int64(s), int64(binary.BigEndian.Uint64(b[8:]))})
			}
		case kind == 127:
			return info, nil, 0, codec.Corrupt("flac: invalid metadata block")
		}
		off += length
		if _, err := rs.Seek(off, io.SeekStart); err != nil {
			return info, nil, 0, err
		}
	}
	if !haveInfo {
		return info, nil, 0, codec.Corrupt("flac: no STREAMINFO")
	}
	if info.SampleRate == 0 {
		return info, nil, 0, codec.Corrupt("flac: sample rate 0")
	}
	if info.BitDepth < 4 {
		return info, nil, 0, codec.Corrupt("flac: %d bits per sample", info.BitDepth)
	}
	return info, seeks, off, nil
}

// Format implements codec.Decoder.
func (d *Decoder) Format() core.AudioFormat {
	f := formatOf(d.info)
	f.BitrateKbps = codec.Bitrate(d.size-d.first, d.total, d.info.SampleRate)
	return f
}

// Float implements codec.Decoder: FLAC is always integer.
func (d *Decoder) Float() bool { return false }

// Frames implements codec.Decoder.
func (d *Decoder) Frames() int64 { return d.total }

// Info returns the STREAMINFO block.
func (d *Decoder) Info() StreamInfo { return d.info }

// Read implements codec.Decoder.
func (d *Decoder) Read(dst []int32) (int, error) {
	if d.err != nil {
		return 0, d.err
	}
	nch := d.info.Channels
	want := len(dst) / nch
	done := 0
	for done < want {
		if d.blockPos >= d.block {
			if d.total > 0 && d.pos >= d.total {
				break
			}
			if err := d.nextBlock(); err != nil {
				if err == io.EOF {
					break
				}
				// Hand out what is good; the error comes back next time.
				d.err = err
				d.block, d.blockPos = 0, 0
				if done > 0 {
					return done, nil
				}
				return 0, err
			}
			continue
		}
		n := min(want-done, d.block-d.blockPos)
		if d.total > 0 && int64(n) > d.total-d.pos {
			n = int(d.total - d.pos)
		}
		out := dst[done*nch : (done+n)*nch]
		if nch == 2 {
			l, r := d.ch[0][d.blockPos:d.blockPos+n], d.ch[1][d.blockPos:d.blockPos+n]
			for i := range l {
				out[2*i] = l[i]
				out[2*i+1] = r[i]
			}
		} else {
			for c := 0; c < nch; c++ {
				src := d.ch[c][d.blockPos : d.blockPos+n]
				for i, v := range src {
					out[i*nch+c] = v
				}
			}
		}
		d.blockPos += n
		d.pos += int64(n)
		done += n
	}
	if done == 0 {
		return 0, io.EOF
	}
	return done, nil
}

// nextBlock decodes the frame at the cursor into d.ch. It returns io.EOF at
// a clean end of the stream.
func (d *Decoder) nextBlock() error {
	h, err := d.decodeFrame()
	if err != nil {
		if err == errNoHeader {
			return codec.Corrupt("flac: lost frame sync at frame %d", d.pos)
		}
		return err
	}
	d.block, d.blockPos, d.blockAt = h.block, 0, h.sample
	return nil
}

// decodeFrame decodes one whole frame at the cursor and checks both CRCs.
// It returns errNoHeader when the cursor is not at a frame header, and
// io.EOF when there are no bytes left.
func (d *Decoder) decodeFrame() (frameHeader, error) {
	br := &d.br
	br.crcBegin()
	hb := br.peek(16)
	if len(hb) == 0 {
		if br.err != nil {
			return frameHeader{}, br.err
		}
		return frameHeader{}, io.EOF
	}
	h, ok := d.parseHeader(hb)
	if !ok {
		return h, errNoHeader
	}
	br.skip(h.size)
	for c := 0; c < h.channels; c++ {
		bps := h.bps
		if (h.assign == 1 && c == 1) || (h.assign == 2 && c == 0) || (h.assign == 3 && c == 1) {
			bps++
		}
		var err error
		if bps > 32 {
			err = subframe(br, d.wide[:h.block], bps)
		} else {
			err = subframe(br, d.ch[c][:h.block], bps)
		}
		if err != nil {
			return h, err
		}
	}
	br.align()
	sum := br.crcEnd()
	want := uint16(br.read(16))
	if br.err != nil {
		return h, codec.Corrupt("flac: frame at sample %d ends early", h.sample)
	}
	if sum != want {
		return h, codec.Corrupt("flac: wrong checksum in the frame at sample %d", h.sample)
	}
	d.decorrelate(h)
	return h, nil
}

// decorrelate undoes the stereo coding.
func (d *Decoder) decorrelate(h frameHeader) {
	if h.assign == 0 {
		return
	}
	a, b := d.ch[0][:h.block], d.ch[1][:h.block]
	if h.bps == 32 {
		// The side channel has 33 bits and sits in d.wide.
		w := d.wide[:h.block]
		switch h.assign {
		case 1:
			for i, l := range a {
				b[i] = int32(int64(l) - w[i])
			}
		case 2:
			for i, r := range b {
				a[i] = int32(w[i] + int64(r))
			}
		case 3:
			for i, m := range a {
				s := w[i]
				mid := int64(m)<<1 | s&1
				a[i] = int32((mid + s) >> 1)
				b[i] = int32((mid - s) >> 1)
			}
		}
		return
	}
	switch h.assign {
	case 1:
		for i, l := range a {
			b[i] = l - b[i]
		}
	case 2:
		for i, r := range b {
			a[i] += r
		}
	case 3:
		for i, m := range a {
			s := b[i]
			mid := m<<1 | s&1
			a[i] = (mid + s) >> 1
			b[i] = (mid - s) >> 1
		}
	}
}

var (
	blockSizes  = [16]int{0, 192, 576, 1152, 2304, 4608, 0, 0, 256, 512, 1024, 2048, 4096, 8192, 16384, 32768}
	sampleRates = [12]int{0, 88200, 176400, 192000, 8000, 16000, 22050, 24000, 32000, 44100, 48000, 96000}
	sampleSizes = [8]uint{0, 8, 12, 0, 16, 20, 24, 32}
)

// parseHeader decodes a frame header from b and checks that it fits the
// stream. It reports false when b does not start with a valid header.
func (d *Decoder) parseHeader(b []byte) (frameHeader, bool) {
	var h frameHeader
	if len(b) < 5 || b[0] != 0xff || b[1]&0xfe != 0xf8 || b[3]&1 != 0 {
		return h, false
	}
	variable := b[1]&1 != 0
	bsCode, srCode := b[2]>>4, b[2]&0x0f
	chCode, ssCode := b[3]>>4, b[3]>>1&7
	if bsCode == 0 || srCode == 15 || chCode > 10 || ssCode == 3 {
		return h, false
	}
	// The frame or sample number, coded like UTF-8 but up to 36 bits.
	i := 4
	lead := b[i]
	extra := bits.LeadingZeros8(^lead)
	var num uint64
	switch {
	case extra == 0:
		num = uint64(lead)
	case extra == 1 || extra > 7:
		return h, false
	default:
		num = uint64(lead) & (0x7f >> extra)
		extra--
	}
	i++
	for ; extra > 0; extra-- {
		if i >= len(b) || b[i]&0xc0 != 0x80 {
			return h, false
		}
		num = num<<6 | uint64(b[i]&0x3f)
		i++
	}
	switch bsCode {
	case 6:
		if i >= len(b) {
			return h, false
		}
		h.block = int(b[i]) + 1
		i++
	case 7:
		if i+1 >= len(b) {
			return h, false
		}
		h.block = int(b[i])<<8 + int(b[i+1]) + 1
		i += 2
	default:
		h.block = blockSizes[bsCode]
	}
	rate := 0
	switch srCode {
	case 0:
		rate = d.info.SampleRate
	case 12:
		if i >= len(b) {
			return h, false
		}
		rate = int(b[i]) * 1000
		i++
	case 13, 14:
		if i+1 >= len(b) {
			return h, false
		}
		rate = int(b[i])<<8 | int(b[i+1])
		if srCode == 14 {
			rate *= 10
		}
		i += 2
	default:
		rate = sampleRates[srCode]
	}
	if i >= len(b) || crc8(b[:i]) != b[i] {
		return h, false
	}
	h.size = i + 1
	h.bps = sampleSizes[ssCode]
	if h.bps == 0 {
		h.bps = uint(d.info.BitDepth)
	}
	if chCode < 8 {
		h.channels = int(chCode) + 1
	} else {
		h.channels, h.assign = 2, int(chCode)-7
	}
	// One stream has one format: a frame that disagrees is not a frame.
	if rate != d.info.SampleRate || h.channels != d.info.Channels || int(h.bps) != d.info.BitDepth ||
		h.block > len(d.ch[0]) {
		return h, false
	}
	if variable {
		h.sample = int64(num)
	} else {
		size := d.info.MaxBlock
		if size == 0 {
			size = h.block
		}
		h.sample = int64(num) * int64(size)
	}
	return h, true
}

// sample is the type of a decoded subframe: int32, or int64 for the 33-bit
// side channel of a 32-bit stream.
type sample interface{ int32 | int64 }

// subframe decodes one channel of one frame into out.
func subframe[T sample](br *bitReader, out []T, bps uint) error {
	hdr := br.read(8)
	if hdr&0x80 != 0 {
		return codec.Corrupt("flac: invalid subframe header")
	}
	var wasted uint
	if hdr&1 != 0 {
		wasted = uint(br.unary()) + 1
		if wasted >= bps {
			return codec.Corrupt("flac: invalid wasted bits")
		}
		bps -= wasted
	}
	n := len(out)
	switch kind := int(hdr >> 1); {
	case kind == 0:
		v := T(br.readSigned(bps))
		for i := range out {
			out[i] = v
		}
	case kind == 1:
		for i := range out {
			out[i] = T(br.readSigned(bps))
		}
	case kind >= 8 && kind <= 12:
		order := kind - 8
		if order > n {
			return codec.Corrupt("flac: predictor longer than the block")
		}
		for i := 0; i < order; i++ {
			out[i] = T(br.readSigned(bps))
		}
		if err := residual(br, out, order); err != nil {
			return err
		}
		fixed(out, order)
	case kind >= 32:
		order := kind - 31
		if order > n {
			return codec.Corrupt("flac: predictor longer than the block")
		}
		for i := 0; i < order; i++ {
			out[i] = T(br.readSigned(bps))
		}
		precision := uint(br.read(4)) + 1
		if precision == 16 {
			return codec.Corrupt("flac: invalid predictor precision")
		}
		shift := br.readSigned(5)
		if shift < 0 {
			return codec.Corrupt("flac: negative predictor shift")
		}
		var coefs [32]int64
		for i := 0; i < order; i++ {
			coefs[i] = br.readSigned(precision)
		}
		if err := residual(br, out, order); err != nil {
			return err
		}
		lpc(out, coefs[:order], uint(shift))
	default:
		return codec.Corrupt("flac: reserved subframe type")
	}
	if br.err != nil {
		return codec.Corrupt("flac: frame ends early")
	}
	if wasted > 0 {
		for i := range out {
			out[i] <<= wasted
		}
	}
	return nil
}

// fixed runs one of the five fixed predictors over the residual in out.
func fixed[T sample](out []T, order int) {
	switch order {
	case 1:
		for i := 1; i < len(out); i++ {
			out[i] += out[i-1]
		}
	case 2:
		for i := 2; i < len(out); i++ {
			out[i] += 2*out[i-1] - out[i-2]
		}
	case 3:
		for i := 3; i < len(out); i++ {
			out[i] += 3*out[i-1] - 3*out[i-2] + out[i-3]
		}
	case 4:
		for i := 4; i < len(out); i++ {
			out[i] += 4*out[i-1] - 6*out[i-2] + 4*out[i-3] - out[i-4]
		}
	}
}

// lpc runs the linear predictor over the residual in out. The sum needs 64
// bits for 24-bit audio and above.
func lpc[T sample](out []T, coefs []int64, shift uint) {
	order := len(coefs)
	for i := order; i < len(out); i++ {
		past := out[i-order : i]
		var sum int64
		for j, c := range coefs {
			sum += c * int64(past[order-1-j])
		}
		out[i] += T(sum >> shift)
	}
}

// residual decodes the Rice-coded residual of a subframe into out[order:].
func residual[T sample](br *bitReader, out []T, order int) error {
	method := br.read(2)
	if method > 1 {
		return codec.Corrupt("flac: reserved residual coding")
	}
	paramBits, escape := uint(4), uint64(15)
	if method == 1 {
		paramBits, escape = 5, 31
	}
	partOrder := uint(br.read(4))
	n := len(out)
	parts := 1 << partOrder
	if n%parts != 0 || n>>partOrder < order {
		return codec.Corrupt("flac: invalid residual partitions")
	}
	at := order
	for p := 0; p < parts; p++ {
		count := n >> partOrder
		if p == 0 {
			count -= order
		}
		k := br.read(paramBits)
		dst := out[at : at+count]
		at += count
		if k == escape {
			width := uint(br.read(5))
			if width == 0 {
				clear(dst)
				continue
			}
			for i := range dst {
				dst[i] = T(br.readSigned(width))
			}
		} else {
			rice(br, dst, uint(k))
		}
		if br.err != nil {
			return codec.Corrupt("flac: frame ends early")
		}
	}
	return nil
}

// rice decodes len(dst) Rice-coded numbers with parameter k. This loop is
// where a FLAC decoder spends its time, so it works on local copies of the
// bit reader state and only falls back to the methods near the buffer end.
func rice[T sample](br *bitReader, dst []T, k uint) {
	acc, n, pos := br.acc, br.n, br.pos
	buf, end := br.buf, br.end
	for i := range dst {
		if n < 57 {
			if pos+8 <= end {
				acc |= binary.BigEndian.Uint64(buf[pos:]) >> n
				adv := (64 - n) >> 3
				pos += int(adv)
				n += adv << 3
				acc &= ^uint64(0) << (64 - n)
			} else {
				br.acc, br.n, br.pos = acc, n, pos
				br.fill()
				acc, n, pos, buf, end = br.acc, br.n, br.pos, br.buf, br.end
			}
		}
		z := uint(bits.LeadingZeros64(acc))
		var v uint32
		if z+1+k <= n {
			acc <<= z + 1
			v = uint32(z)<<k | uint32(acc>>(64-k))
			acc <<= k
			n -= z + 1 + k
		} else {
			br.acc, br.n, br.pos = acc, n, pos
			q := br.unary()
			v = q<<k | uint32(br.read(k))
			acc, n, pos, buf, end = br.acc, br.n, br.pos, br.buf, br.end
			if br.err != nil {
				return
			}
		}
		dst[i] = T(int32(v>>1) ^ -int32(v&1))
	}
	br.acc, br.n, br.pos = acc, n, pos
}

// findFrame looks for the first frame that starts in [from, limit) and
// decodes it, so that a chance match of the sync pattern inside audio data
// is never taken for a frame. On success the block is in d.ch and the
// cursor is at the end of that frame.
func (d *Decoder) findFrame(from, limit int64) (h frameHeader, off int64, found bool, err error) {
	br := &d.br
	if err := br.seek(from); err != nil {
		return h, 0, false, err
	}
	for {
		window := br.peek(4096)
		if len(window) < 5 {
			return h, 0, false, br.err
		}
		i := bytes.IndexByte(window, 0xff)
		if i < 0 {
			br.skip(len(window))
			continue
		}
		br.skip(i)
		off = br.offset()
		if off >= limit {
			return h, 0, false, nil
		}
		hb := br.peek(16)
		if _, ok := d.parseHeader(hb); !ok {
			if len(hb) < 5 {
				return h, 0, false, br.err
			}
			br.skip(1)
			continue
		}
		h, err = d.decodeFrame()
		if err == nil {
			return h, off, true, nil
		}
		if err := br.seek(off + 1); err != nil {
			return h, 0, false, err
		}
	}
}

// scanTotal finds the length of a stream whose header does not give it, by
// decoding the last frames of the file.
func (d *Decoder) scanTotal() (int64, error) {
	from := max(d.first, d.size-1<<20)
	var total int64
	for {
		h, _, ok, err := d.findFrame(from, d.size)
		if err != nil {
			return 0, err
		}
		if !ok {
			return total, nil
		}
		total = h.sample + int64(h.block)
		from = d.br.offset()
	}
}

// SeekFrame implements codec.Decoder. It brackets the target with the seek table
// when there is one, then halves the byte range until it holds the frame
// with the target sample.
func (d *Decoder) SeekFrame(frame int64) error {
	if frame < 0 || (d.total > 0 && frame > d.total) {
		return fmt.Errorf("flac: seek to frame %d outside 0..%d", frame, d.total)
	}
	d.err = nil
	if d.block > 0 && frame >= d.blockAt && frame < d.blockAt+int64(d.block) {
		d.blockPos, d.pos = int(frame-d.blockAt), frame
		return nil
	}
	if d.total > 0 && frame == d.total {
		d.block, d.blockPos, d.pos = 0, 0, frame
		return nil
	}
	lo, hi := d.first, d.size
	for _, p := range d.seeks {
		off := d.first + p.offset
		if off < d.first || off >= d.size {
			continue
		}
		if p.sample <= frame {
			lo = max(lo, off)
		} else {
			hi = min(hi, off)
		}
	}
	ok, err := d.seekIn(frame, lo, hi)
	if err == nil && !ok && (lo != d.first || hi != d.size) {
		// The seek table lied: search the whole stream.
		ok, err = d.seekIn(frame, d.first, d.size)
	}
	if err != nil {
		d.block, d.blockPos = 0, 0
		d.err = err
		return err
	}
	if !ok {
		d.block, d.blockPos = 0, 0
		d.err = codec.Corrupt("flac: no frame holds sample %d", frame)
		return d.err
	}
	return nil
}

// seekIn searches the byte range [lo, hi) for the frame that holds the
// target. lo must be the start of a frame at or before the target.
func (d *Decoder) seekIn(frame, lo, hi int64) (bool, error) {
	for iter := 0; iter < 80 && lo < hi; iter++ {
		mid := lo + (hi-lo)/2
		h, _, ok, err := d.findFrame(mid, hi)
		if err != nil {
			return false, err
		}
		if !ok || h.sample > frame {
			hi = mid
			continue
		}
		if frame < h.sample+int64(h.block) {
			d.block, d.blockAt = h.block, h.sample
			d.blockPos, d.pos = int(frame-h.sample), frame
			return true, nil
		}
		lo = d.br.offset()
	}
	return false, nil
}
