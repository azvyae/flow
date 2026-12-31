package flac

import (
	"encoding/binary"
	"io"
	"math/bits"
)

// bitReader reads big-endian bit fields from a stream through its own
// buffer, and keeps the running CRC-16 of the frame being read.
//
// acc holds the bits loaded but not yet consumed, left-aligned; the bits
// below the n valid ones are always zero.
type bitReader struct {
	src io.ReadSeeker
	buf []byte
	pos int   // next byte of buf to load into acc
	end int   // number of valid bytes in buf
	off int64 // file offset of buf[0]
	acc uint64
	n   uint
	eof bool
	err error // first read error, or io.ErrUnexpectedEOF when bits ran out

	crc     uint16
	crcFrom int // bytes of buf before this index are already in crc
}

const bufSize = 64 << 10

func (br *bitReader) init(src io.ReadSeeker) {
	br.src = src
	br.buf = make([]byte, bufSize)
}

// seek moves the reader to an absolute file offset and forgets all state.
func (br *bitReader) seek(off int64) error {
	if _, err := br.src.Seek(off, io.SeekStart); err != nil {
		return err
	}
	br.pos, br.end, br.off = 0, 0, off
	br.acc, br.n = 0, 0
	br.eof, br.err = false, nil
	br.crc, br.crcFrom = 0, 0
	return nil
}

// unload gives the whole bytes held in acc back to the buffer. The cursor
// must be byte-aligned.
func (br *bitReader) unload() {
	br.pos -= int(br.n / 8)
	br.acc, br.n = 0, 0
}

// offset is the file offset of the cursor. The cursor must be byte-aligned.
func (br *bitReader) offset() int64 { return br.off + int64(br.pos) - int64(br.n/8) }

// foldCRC brings the frame CRC up to date with buf[:upTo].
func (br *bitReader) foldCRC(upTo int) {
	if upTo > br.crcFrom {
		br.crc = crc16(br.crc, br.buf[br.crcFrom:upTo])
		br.crcFrom = upTo
	}
}

// more reads the next part of the file into the buffer. It keeps the bytes
// from the cursor on: acc may hold bytes of the next frame, which must not
// enter this frame's CRC yet. It reports false when nothing more could be
// read.
func (br *bitReader) more() bool {
	if br.eof {
		return false
	}
	keep := br.pos - int(br.n+7)/8
	br.foldCRC(keep)
	rest := copy(br.buf, br.buf[keep:br.end])
	br.off += int64(keep)
	br.pos -= keep
	br.end = rest
	br.crcFrom = max(br.crcFrom-keep, 0)
	for br.end < len(br.buf) {
		m, err := br.src.Read(br.buf[br.end:])
		br.end += m
		if err != nil {
			br.eof = true
			if err != io.EOF && br.err == nil {
				br.err = err
			}
			break
		}
		if m > 0 && br.end >= len(br.buf)/2 {
			break
		}
	}
	return br.end > rest
}

// peek returns up to want bytes at the cursor without consuming them. The
// cursor must be byte-aligned. Fewer bytes come back only at the end of file.
func (br *bitReader) peek(want int) []byte {
	br.unload()
	for br.end-br.pos < want {
		if !br.more() {
			break
		}
	}
	if br.end-br.pos < want {
		want = br.end - br.pos
	}
	return br.buf[br.pos : br.pos+want]
}

// skip consumes n bytes that a previous peek returned.
func (br *bitReader) skip(n int) { br.pos += n }

// fill loads whole bytes into acc while there is room.
func (br *bitReader) fill() {
	if br.pos+8 <= br.end {
		br.acc |= binary.BigEndian.Uint64(br.buf[br.pos:]) >> br.n
		adv := (64 - br.n) >> 3
		br.pos += int(adv)
		br.n += adv << 3
		br.acc &= ^uint64(0) << (64 - br.n)
		return
	}
	for br.n <= 56 {
		if br.pos == br.end && !br.more() {
			return
		}
		br.acc |= uint64(br.buf[br.pos]) << (56 - br.n)
		br.pos++
		br.n += 8
	}
}

// read returns the next k bits (k <= 57) as an unsigned number.
func (br *bitReader) read(k uint) uint64 {
	if br.n < k {
		br.fill()
		if br.n < k {
			if br.err == nil {
				br.err = io.ErrUnexpectedEOF
			}
			br.acc, br.n = 0, 0
			return 0
		}
	}
	v := br.acc >> (64 - k) // k == 0 shifts everything out: 0
	br.acc <<= k
	br.n -= k
	return v
}

// readSigned returns the next k bits (1 <= k <= 57) as a two's complement
// number.
func (br *bitReader) readSigned(k uint) int64 {
	return int64(br.read(k)<<(64-k)) >> (64 - k)
}

// unary counts the zero bits before the next one bit and consumes them all.
func (br *bitReader) unary() uint32 {
	var q uint32
	for {
		if br.acc != 0 {
			z := uint(bits.LeadingZeros64(br.acc))
			br.acc <<= z + 1
			br.n -= z + 1
			return q + uint32(z)
		}
		q += uint32(br.n)
		br.n = 0
		br.fill()
		if br.n == 0 {
			if br.err == nil {
				br.err = io.ErrUnexpectedEOF
			}
			return q
		}
	}
}

// align drops the bits up to the next byte boundary.
func (br *bitReader) align() {
	drop := br.n & 7
	br.acc <<= drop
	br.n -= drop
}

// crcBegin starts a frame CRC at the cursor, which must be byte-aligned.
func (br *bitReader) crcBegin() {
	br.unload()
	br.crc, br.crcFrom = 0, br.pos
}

// crcEnd returns the CRC-16 of everything read since crcBegin. The cursor
// must be byte-aligned.
func (br *bitReader) crcEnd() uint16 {
	br.unload()
	br.foldCRC(br.pos)
	return br.crc
}

var (
	crc8Table  [256]uint8
	crc16Table [256]uint16
)

func init() {
	for i := range crc8Table {
		c8, c16 := uint8(i), uint16(i)<<8
		for range 8 {
			if c8&0x80 != 0 {
				c8 = c8<<1 ^ 0x07
			} else {
				c8 <<= 1
			}
			if c16&0x8000 != 0 {
				c16 = c16<<1 ^ 0x8005
			} else {
				c16 <<= 1
			}
		}
		crc8Table[i], crc16Table[i] = c8, c16
	}
}

func crc8(p []byte) uint8 {
	var c uint8
	for _, b := range p {
		c = crc8Table[c^b]
	}
	return c
}

func crc16(c uint16, p []byte) uint16 {
	for _, b := range p {
		c = c<<8 ^ crc16Table[uint8(c>>8)^b]
	}
	return c
}
