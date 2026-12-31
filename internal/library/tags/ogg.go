package tags

import (
	"bytes"
	"errors"
)

// readOgg reads the comment header of the first logical stream of an Ogg
// file. Vorbis and Opus are understood; other codecs give no tags.
func readOgg(s *source, off int64, t *Tags, opt Options) error {
	packets, err := oggPackets(s, off, 2)
	if err != nil {
		return err
	}
	if len(packets) < 2 {
		return nil
	}
	id, comment := packets[0], packets[1]
	switch {
	case bytes.HasPrefix(id, []byte("\x01vorbis")) && bytes.HasPrefix(comment, []byte("\x03vorbis")):
		return parseVorbisComment(comment[7:], t, opt)
	case bytes.HasPrefix(id, []byte("OpusHead")) && bytes.HasPrefix(comment, []byte("OpusTags")):
		return parseVorbisComment(comment[8:], t, opt)
	}
	return nil
}

// oggPackets returns the first want packets of the first logical stream.
// Packets are rebuilt from page segments: a segment shorter than 255 bytes
// ends a packet, and a packet may continue over many pages (a comment header
// with an embedded picture does).
func oggPackets(s *source, off int64, want int) ([][]byte, error) {
	var packets [][]byte
	var cur []byte
	var serial uint32
	total := 0
	for page := 0; len(packets) < want && page < 1<<16; page++ {
		if off+27 > s.size {
			break
		}
		h, err := s.view(off, 27)
		if err != nil {
			return nil, err
		}
		if string(h[:4]) != "OggS" || h[4] != 0 {
			return nil, errors.New("lost page synchronisation")
		}
		pageSerial := le32(h[14:])
		nseg := int(h[26])
		table, err := s.view(off+27, nseg)
		if err != nil {
			return nil, err
		}
		// Copy: the next view may reuse the window the table lives in.
		var lacing [255]byte
		copy(lacing[:], table)
		bodyLen := 0
		for _, l := range lacing[:nseg] {
			bodyLen += int(l)
		}
		bodyOff := off + 27 + int64(nseg)
		off = bodyOff + int64(bodyLen)
		if page == 0 {
			serial = pageSerial
		} else if pageSerial != serial {
			continue // another multiplexed stream
		}
		if total += bodyLen; total > maxTagBytes {
			return nil, errors.New("comment header is too large")
		}
		body, err := s.view(bodyOff, bodyLen)
		if err != nil {
			return nil, err
		}
		for _, l := range lacing[:nseg] {
			cur = append(cur, body[:l]...)
			body = body[l:]
			if l < 255 {
				packets = append(packets, cur)
				cur = nil
				if len(packets) == want {
					break
				}
			}
		}
	}
	return packets, nil
}
