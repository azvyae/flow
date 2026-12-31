// Package audiotest gives the audio tests their fixtures: the files in
// internal/audio/testdata and the manifest that says what each one must
// decode to. It is only imported by tests.
package audiotest

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/azvyae/swara/internal/audio/codec"
)

// Fixture is one line of testdata/manifest.txt.
type Fixture struct {
	File     string
	Codec    string
	Rate     int
	Bits     int // 0 for 32-bit float
	Float    bool
	Channels int
	Frames   int64
	Lossless bool
	SHA256   string // of the reference PCM, see Pack
}

// Dir returns the absolute path of internal/audio/testdata.
func Dir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata")
}

// Path returns the absolute path of one fixture file.
func Path(name string) string { return filepath.Join(Dir(), name) }

// Manifest reads testdata/manifest.txt.
func Manifest(t testing.TB) []Fixture {
	t.Helper()
	f, err := os.Open(Path("manifest.txt"))
	if err != nil {
		t.Fatalf("fixtures are missing (run internal/audio/testdata/gen.sh): %v", err)
	}
	defer f.Close()
	var out []Fixture
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Fields(sc.Text())
		if len(p) != 8 {
			t.Fatalf("manifest line %q: want 8 fields", sc.Text())
		}
		fx := Fixture{File: p[0], Codec: p[1], Lossless: p[6] == "1", SHA256: p[7]}
		fx.Rate, _ = strconv.Atoi(p[2])
		if p[3] == "f32" {
			fx.Float = true
		} else {
			fx.Bits, _ = strconv.Atoi(p[3])
		}
		fx.Channels, _ = strconv.Atoi(p[4])
		fx.Frames, _ = strconv.ParseInt(p[5], 10, 64)
		out = append(out, fx)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Select returns the fixtures the filter accepts.
func Select(t testing.TB, keep func(Fixture) bool) []Fixture {
	t.Helper()
	var out []Fixture
	for _, fx := range Manifest(t) {
		if keep(fx) {
			out = append(out, fx)
		}
	}
	if len(out) == 0 {
		t.Fatal("no fixture matches")
	}
	return out
}

// Find returns the fixture with the given file name.
func Find(t testing.TB, file string) Fixture {
	t.Helper()
	for _, fx := range Manifest(t) {
		if fx.File == file {
			return fx
		}
	}
	t.Fatalf("no fixture named %s", file)
	return Fixture{}
}

// Pack turns decoder words into the byte layout the manifest hashes are made
// of: little-endian, signed, in the smallest whole number of bytes (float32
// as its four bytes).
func Pack(words []int32, bits int, float bool) []byte {
	if float {
		bits = 32
	}
	width := (bits + 7) / 8
	out := make([]byte, 0, len(words)*width)
	for _, w := range words {
		for i := 0; i < width; i++ {
			out = append(out, byte(uint32(w)>>(8*i)))
		}
	}
	return out
}

// Hash returns the SHA-256 of Pack(words), in hex.
func Hash(words []int32, bits int, float bool) string {
	sum := sha256.Sum256(Pack(words, bits, float))
	return hex.EncodeToString(sum[:])
}

// ReadAll decodes everything a decoder has left, in reads of the given
// number of frames.
func ReadAll(d codec.Decoder, chunk int) ([]int32, error) {
	ch := d.Format().Channels
	buf := make([]int32, chunk*ch)
	var out []int32
	for {
		n, err := d.Read(buf)
		out = append(out, buf[:n*ch]...)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		if n == 0 {
			return out, fmt.Errorf("decoder returned no frames and no error")
		}
	}
}

// Floats converts float decoder words to float64 values.
func Floats(words []int32) []float64 {
	out := make([]float64, len(words))
	for i, w := range words {
		out[i] = float64(math.Float32frombits(uint32(w)))
	}
	return out
}

// Correlation returns the normalised cross-correlation at lag zero of two
// signals, comparing as many samples as both have. 1 means the same shape.
func Correlation(a, b []float64) float64 {
	n := min(len(a), len(b))
	var ab, aa, bb float64
	for i := 0; i < n; i++ {
		ab += a[i] * b[i]
		aa += a[i] * a[i]
		bb += b[i] * b[i]
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return ab / math.Sqrt(aa*bb)
}

// IntsToFloats scales integer decoder words of the given depth to [-1, 1).
func IntsToFloats(words []int32, bits int) []float64 {
	out := make([]float64, len(words))
	scale := 1 / float64(int64(1)<<(bits-1))
	for i, w := range words {
		out[i] = float64(w) * scale
	}
	return out
}
