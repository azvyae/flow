// Package codec defines what every audio decoder in Swara looks like. The
// decoders themselves live in the sub-packages; package audio picks one by
// looking at the file.
package codec

import (
	"errors"
	"fmt"

	"github.com/azvyae/swara/internal/core"
)

// Decoder turns one audio file into interleaved PCM.
//
// Samples are 32-bit words. For integer formats a word is the sample value
// itself, sign-extended, at Format().BitDepth bits: lossless codecs deliver
// exactly what the file stores, with no scaling, dither or resampling. When
// Float reports true a word is the bit pattern of an IEEE float32 in
// [-1, 1] (math.Float32frombits).
//
// A Decoder is used by one goroutine at a time.
type Decoder interface {
	// Format describes the stream. It does not change after opening.
	Format() core.AudioFormat
	// Float reports whether the words are float32 bit patterns.
	Float() bool
	// Frames is the total number of frames (samples per channel).
	Frames() int64
	// Read decodes up to len(dst)/channels frames into dst and returns the
	// number of frames. It returns io.EOF, with zero frames, at the end.
	Read(dst []int32) (int, error)
	// SeekFrame makes the next Read start at the given frame, exactly. Seeking to
	// Frames() is allowed and makes the next Read return io.EOF.
	SeekFrame(frame int64) error
}

// ErrUnsupported is returned for a codec or a variant of a codec that Swara
// cannot decode. Test with errors.Is.
var ErrUnsupported = errors.New("unsupported codec")

// ErrCorrupt is returned for a file that breaks the rules of its format or
// ends too early. Test with errors.Is.
var ErrCorrupt = errors.New("corrupt audio file")

// Unsupported wraps ErrUnsupported with what exactly is not supported.
func Unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, fmt.Sprintf(format, args...))
}

// Corrupt wraps ErrCorrupt with what exactly is wrong.
func Corrupt(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrCorrupt, fmt.Sprintf(format, args...))
}

// Bitrate returns the average bitrate in kbit/s of size bytes that last for
// frames frames at the given sample rate, or 0 when it cannot be told.
func Bitrate(size, frames int64, sampleRate int) int {
	if size <= 0 || frames <= 0 || sampleRate <= 0 {
		return 0
	}
	return int((size*8*int64(sampleRate)/frames + 500) / 1000)
}
