package tags

import "errors"

// readFLAC walks the metadata blocks of a FLAC stream that starts at off.
func readFLAC(s *source, off int64, t *Tags, opt Options) error {
	pos := off + 4
	for blocks := 0; blocks < 4096; blocks++ {
		h, err := s.view(pos, 4)
		if err != nil {
			return err
		}
		last := h[0]&0x80 != 0
		kind := h[0] & 0x7F
		n := int(be24(h[1:]))
		pos += 4
		if int64(n) > s.size-pos {
			return errors.New("metadata block runs past the end of the file")
		}
		switch kind {
		case 4: // VORBIS_COMMENT
			b, err := s.view(pos, n)
			if err != nil {
				return err
			}
			if err := parseVorbisComment(b, t, opt); err != nil {
				return err
			}
		case 6: // PICTURE
			// The block is at most 16 MB by format; the limit can be lower.
			if t.wantsPicture(opt) && n <= opt.maxPicture()+1024 {
				b, err := s.read(pos, n)
				if err != nil {
					return err
				}
				if p, front := parseFLACPicture(b, opt); p != nil {
					t.setPicture(p, front)
				}
			}
		case 127:
			return errors.New("invalid metadata block type")
		}
		pos += int64(n)
		if last {
			return nil
		}
	}
	return errors.New("too many metadata blocks")
}
