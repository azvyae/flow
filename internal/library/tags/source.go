package tags

import (
	"io"
	"unicode/utf8"
)

// window is how much is read ahead. Most files keep all their text tags in
// the first 64 kB, so one read usually serves the whole parse.
const window = 64 << 10

// source reads a file through a small read-ahead window, so that walking a
// chain of headers does not cost one system call per header.
type source struct {
	r    io.ReaderAt
	size int64
	buf  []byte
	off  int64
}

// view returns n bytes at off. The slice is only valid until the next call.
func (s *source) view(off int64, n int) ([]byte, error) {
	if n < 0 || off < 0 || off > s.size || int64(n) > s.size-off {
		return nil, io.ErrUnexpectedEOF
	}
	if off >= s.off && off+int64(n) <= s.off+int64(len(s.buf)) {
		return s.buf[off-s.off : off-s.off+int64(n)], nil
	}
	if n > window {
		return s.read(off, n)
	}
	want := int(min(int64(window), s.size-off))
	if cap(s.buf) < window {
		s.buf = make([]byte, window)
	}
	s.buf = s.buf[:want]
	got, err := s.r.ReadAt(s.buf, off)
	s.buf = s.buf[:got]
	s.off = off
	if got < n {
		if err == nil || err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return s.buf[:n], nil
}

// read returns a fresh copy of n bytes at off, for data that is kept.
func (s *source) read(off int64, n int) ([]byte, error) {
	if n < 0 || off < 0 || off > s.size || int64(n) > s.size-off {
		return nil, io.ErrUnexpectedEOF
	}
	out := make([]byte, n)
	if off >= s.off && off+int64(n) <= s.off+int64(len(s.buf)) {
		copy(out, s.buf[off-s.off:])
		return out, nil
	}
	got, err := s.r.ReadAt(out, off)
	if got < n {
		if err == nil || err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return out, nil
}

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func be24(b []byte) uint32 { return uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2]) }

func be16(b []byte) uint16 { return uint16(b[0])<<8 | uint16(b[1]) }

func le32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func le64(b []byte) uint64 { return uint64(le32(b)) | uint64(le32(b[4:]))<<32 }

func be64(b []byte) uint64 { return uint64(be32(b))<<32 | uint64(be32(b[4:])) }

// text turns bytes that should be UTF-8 into a string. Bytes that are not
// valid UTF-8 are read as ISO-8859-1, the usual cause, so no character is
// replaced by U+FFFD. No other legacy code page is guessed: a wrong guess
// corrupts correct text, which is worse than leaving a rare file unreadable.
func text(b []byte) string {
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	if utf8.Valid(b) {
		return string(b)
	}
	return latin1(b)
}

func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// sniffImage names the image type from its first bytes, for tags that carry
// no usable MIME type.
func sniffImage(b []byte) string {
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "image/jpeg"
	case len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return "image/gif"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	case len(b) >= 2 && b[0] == 'B' && b[1] == 'M':
		return "image/bmp"
	}
	return ""
}
