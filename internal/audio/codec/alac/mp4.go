package alac

import (
	"encoding/binary"
	"io"

	"github.com/azvyae/swara/internal/audio/codec"
)

// track is what the decoder needs from the audio track of an MP4 file.
type track struct {
	format     string // sample entry type: "alac", "mp4a", ...
	channels   int    // from the sample entry (the codec config wins)
	sampleRate int    // from the sample entry
	sampleBits int
	timescale  int
	config     []byte // payload of the 'alac' box, without version and flags
	frames     int64  // total, from the time-to-sample table

	// Filled only when the index is wanted.
	offsets []int64  // file offset of each packet
	sizes   []uint32 // bytes of each packet
	starts  []int64  // first frame of each packet, plus one entry for the end
}

type box struct {
	kind string
	off  int64 // of the payload
	size int64 // of the payload
}

// readBoxes lists the boxes in [off, end) without reading their payload.
func readBoxes(rs io.ReadSeeker, off, end int64) ([]box, error) {
	var out []box
	var h [16]byte
	for off+8 <= end {
		if _, err := rs.Seek(off, io.SeekStart); err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(rs, h[:8]); err != nil {
			return nil, codec.Corrupt("mp4: box header cut off")
		}
		size := int64(binary.BigEndian.Uint32(h[:4]))
		head := int64(8)
		switch size {
		case 0:
			size = end - off
		case 1:
			if _, err := io.ReadFull(rs, h[8:16]); err != nil {
				return nil, codec.Corrupt("mp4: box header cut off")
			}
			size = int64(binary.BigEndian.Uint64(h[8:]))
			head = 16
		}
		if size < head || off+size > end {
			return nil, codec.Corrupt("mp4: box %q does not fit its parent", h[4:8])
		}
		out = append(out, box{string(h[4:8]), off + head, size - head})
		off += size
		if len(out) > 10_000 {
			return nil, codec.Corrupt("mp4: too many boxes")
		}
	}
	return out, nil
}

func find(boxes []box, kind string) (box, bool) {
	for _, b := range boxes {
		if b.kind == kind {
			return b, true
		}
	}
	return box{}, false
}

// payload reads a whole box, refusing absurd sizes.
func payload(rs io.ReadSeeker, b box, limit int64) ([]byte, error) {
	if b.size > limit {
		return nil, codec.Corrupt("mp4: box %q is %d bytes", b.kind, b.size)
	}
	if _, err := rs.Seek(b.off, io.SeekStart); err != nil {
		return nil, err
	}
	buf := make([]byte, b.size)
	if _, err := io.ReadFull(rs, buf); err != nil {
		return nil, codec.Corrupt("mp4: box %q cut off", b.kind)
	}
	return buf, nil
}

// readTrack finds the first audio track. With index it also loads the
// packet tables, which are large; a probe leaves them on disk.
func readTrack(rs io.ReadSeeker, index bool) (*track, error) {
	size, err := rs.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	top, err := readBoxes(rs, 0, size)
	if err != nil {
		return nil, err
	}
	if len(top) == 0 || (top[0].kind != "ftyp" && top[0].kind != "moov" && top[0].kind != "free" &&
		top[0].kind != "wide" && top[0].kind != "mdat" && top[0].kind != "skip") {
		return nil, codec.Corrupt("not an MP4 file")
	}
	moov, ok := find(top, "moov")
	if !ok {
		return nil, codec.Corrupt("mp4: no moov box")
	}
	inMoov, err := readBoxes(rs, moov.off, moov.off+moov.size)
	if err != nil {
		return nil, err
	}
	var firstErr error
	for _, trak := range inMoov {
		if trak.kind != "trak" {
			continue
		}
		t, err := readTrak(rs, trak, index)
		if err == nil && t != nil {
			return t, nil
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, codec.Corrupt("mp4: no audio track")
}

// readTrak returns nil without error for a track that is not audio.
func readTrak(rs io.ReadSeeker, trak box, index bool) (*track, error) {
	descend := func(parent box, kind string) (box, []box, error) {
		kids, err := readBoxes(rs, parent.off, parent.off+parent.size)
		if err != nil {
			return box{}, nil, err
		}
		b, ok := find(kids, kind)
		if !ok {
			return box{}, kids, codec.Corrupt("mp4: no %s box", kind)
		}
		return b, kids, nil
	}
	mdia, _, err := descend(trak, "mdia")
	if err != nil {
		return nil, err
	}
	minf, inMdia, err := descend(mdia, "minf")
	if err != nil {
		return nil, err
	}
	if hdlr, ok := find(inMdia, "hdlr"); ok {
		b, err := payload(rs, hdlr, 1<<16)
		if err != nil {
			return nil, err
		}
		if len(b) >= 12 && string(b[8:12]) != "soun" {
			return nil, nil
		}
	}
	t := &track{}
	if mdhd, ok := find(inMdia, "mdhd"); ok {
		b, err := payload(rs, mdhd, 1<<10)
		if err != nil {
			return nil, err
		}
		switch {
		case len(b) >= 32 && b[0] == 1:
			t.timescale = int(binary.BigEndian.Uint32(b[20:]))
		case len(b) >= 20:
			t.timescale = int(binary.BigEndian.Uint32(b[12:]))
		}
	}
	stbl, _, err := descend(minf, "stbl")
	if err != nil {
		return nil, err
	}
	tables, err := readBoxes(rs, stbl.off, stbl.off+stbl.size)
	if err != nil {
		return nil, err
	}
	stsd, ok := find(tables, "stsd")
	if !ok {
		return nil, codec.Corrupt("mp4: no stsd box")
	}
	desc, err := payload(rs, stsd, 1<<20)
	if err != nil {
		return nil, err
	}
	if err := t.readSampleEntry(desc); err != nil {
		return nil, err
	}
	stts, ok := find(tables, "stts")
	if !ok {
		return nil, codec.Corrupt("mp4: no stts box")
	}
	times, err := payload(rs, stts, 64<<20)
	if err != nil {
		return nil, err
	}
	if len(times) < 8 {
		return nil, codec.Corrupt("mp4: short stts box")
	}
	runs := int(binary.BigEndian.Uint32(times[4:]))
	if runs < 0 || len(times) < 8+8*runs {
		return nil, codec.Corrupt("mp4: short stts box")
	}
	var packets int64
	for i := 0; i < runs; i++ {
		count := int64(binary.BigEndian.Uint32(times[8+8*i:]))
		delta := int64(binary.BigEndian.Uint32(times[12+8*i:]))
		packets += count
		t.frames += count * delta
	}
	if !index {
		return t, nil
	}
	if packets > 1<<26 {
		return nil, codec.Corrupt("mp4: %d packets", packets)
	}

	// Packet sizes.
	t.sizes = make([]uint32, 0, packets)
	if stsz, ok := find(tables, "stsz"); ok {
		b, err := payload(rs, stsz, 1<<30)
		if err != nil {
			return nil, err
		}
		if len(b) < 12 {
			return nil, codec.Corrupt("mp4: short stsz box")
		}
		fixed := binary.BigEndian.Uint32(b[4:])
		count := int64(binary.BigEndian.Uint32(b[8:]))
		if fixed == 0 && int64(len(b)) < 12+4*count {
			return nil, codec.Corrupt("mp4: short stsz box")
		}
		for i := int64(0); i < count && i < packets; i++ {
			if fixed != 0 {
				t.sizes = append(t.sizes, fixed)
			} else {
				t.sizes = append(t.sizes, binary.BigEndian.Uint32(b[12+4*i:]))
			}
		}
	} else {
		return nil, codec.Unsupported("mp4 without an stsz box")
	}
	n := len(t.sizes)

	// First frame of each packet.
	t.starts = make([]int64, 0, n+1)
	var at int64
	for i := 0; i < runs && len(t.starts) < n; i++ {
		count := int(binary.BigEndian.Uint32(times[8+8*i:]))
		delta := int64(binary.BigEndian.Uint32(times[12+8*i:]))
		for j := 0; j < count && len(t.starts) < n; j++ {
			t.starts = append(t.starts, at)
			at += delta
		}
	}
	if len(t.starts) != n {
		return nil, codec.Corrupt("mp4: %d packet sizes but %d packet times", n, len(t.starts))
	}
	t.starts = append(t.starts, at)

	// Chunk offsets and the packets-per-chunk runs give each packet's offset.
	var chunkOffs []int64
	if stco, ok := find(tables, "stco"); ok {
		b, err := payload(rs, stco, 1<<30)
		if err != nil {
			return nil, err
		}
		if len(b) < 8 || int64(len(b)) < 8+4*int64(binary.BigEndian.Uint32(b[4:])) {
			return nil, codec.Corrupt("mp4: short stco box")
		}
		chunkOffs = make([]int64, binary.BigEndian.Uint32(b[4:]))
		for i := range chunkOffs {
			chunkOffs[i] = int64(binary.BigEndian.Uint32(b[8+4*i:]))
		}
	} else if co64, ok := find(tables, "co64"); ok {
		b, err := payload(rs, co64, 1<<30)
		if err != nil {
			return nil, err
		}
		if len(b) < 8 || int64(len(b)) < 8+8*int64(binary.BigEndian.Uint32(b[4:])) {
			return nil, codec.Corrupt("mp4: short co64 box")
		}
		chunkOffs = make([]int64, binary.BigEndian.Uint32(b[4:]))
		for i := range chunkOffs {
			chunkOffs[i] = int64(binary.BigEndian.Uint64(b[8+8*i:]))
		}
	} else {
		return nil, codec.Corrupt("mp4: no chunk offset box")
	}
	stsc, ok := find(tables, "stsc")
	if !ok {
		return nil, codec.Corrupt("mp4: no stsc box")
	}
	sc, err := payload(rs, stsc, 1<<30)
	if err != nil {
		return nil, err
	}
	if len(sc) < 8 || int64(len(sc)) < 8+12*int64(binary.BigEndian.Uint32(sc[4:])) {
		return nil, codec.Corrupt("mp4: short stsc box")
	}
	scRuns := int(binary.BigEndian.Uint32(sc[4:]))
	t.offsets = make([]int64, 0, n)
	run, perChunk := 0, 0
	for chunk := 0; chunk < len(chunkOffs) && len(t.offsets) < n; chunk++ {
		for run < scRuns && int(binary.BigEndian.Uint32(sc[8+12*run:])) == chunk+1 {
			perChunk = int(binary.BigEndian.Uint32(sc[12+12*run:]))
			run++
		}
		off := chunkOffs[chunk]
		for j := 0; j < perChunk && len(t.offsets) < n; j++ {
			t.offsets = append(t.offsets, off)
			off += int64(t.sizes[len(t.offsets)-1])
		}
	}
	if len(t.offsets) != n {
		return nil, codec.Corrupt("mp4: chunk tables cover %d of %d packets", len(t.offsets), n)
	}
	return t, nil
}

// readSampleEntry reads the first entry of an stsd payload.
func (t *track) readSampleEntry(b []byte) error {
	if len(b) < 8+36 {
		return codec.Corrupt("mp4: short stsd box")
	}
	e := b[8:]
	size := int(binary.BigEndian.Uint32(e))
	if size < 36 || size > len(e) {
		return codec.Corrupt("mp4: sample entry does not fit")
	}
	e = e[:size]
	t.format = string(e[4:8])
	version := binary.BigEndian.Uint16(e[16:])
	t.channels = int(binary.BigEndian.Uint16(e[24:]))
	t.sampleBits = int(binary.BigEndian.Uint16(e[26:]))
	t.sampleRate = int(binary.BigEndian.Uint32(e[32:]) >> 16)
	kids := 36
	switch version {
	case 1:
		kids += 16
	case 2:
		kids += 36
	}
	if t.format != "alac" {
		return nil
	}
	cfg := findConfig(e, kids, 0)
	if cfg == nil {
		return codec.Corrupt("mp4: ALAC track without its configuration")
	}
	t.config = cfg
	return nil
}

// findConfig looks for the 'alac' configuration box among the child boxes of
// a sample entry, also inside a QuickTime 'wave' box.
func findConfig(e []byte, at, depth int) []byte {
	for at+8 <= len(e) {
		size := int(binary.BigEndian.Uint32(e[at:]))
		if size < 8 || at+size > len(e) {
			return nil
		}
		switch kind := string(e[at+4 : at+8]); {
		case kind == "alac" && size >= 12+24:
			return e[at+12 : at+size]
		case kind == "wave" && depth == 0:
			if cfg := findConfig(e[:at+size], at+8, 1); cfg != nil {
				return cfg
			}
		}
		at += size
	}
	return nil
}
