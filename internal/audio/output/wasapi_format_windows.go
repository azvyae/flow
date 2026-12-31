package output

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"unsafe"
)

// WAVEFORMATEX is packed (18 bytes), including inside WAVEFORMATEXTENSIBLE.
// Writing the byte layout also keeps the ABI identical on every architecture.
type wasapiWave [40]byte

const (
	wasapiPCM         = 1
	wasapiIEEEFloat   = 3
	wasapiExtensible  = 0xfffe
	wasapiShared      = 0
	wasapiExclusive   = 1
	wasapiAutoConvert = 0x80000000
	wasapiSRCQuality  = 0x08000000
	wasapiBufferHNS   = 400000 // 40 ms, in 100 ns units
)

type wasapiLayout struct {
	encoding  Encoding
	validBits int
	plain     bool
}

type wasapiFormat struct {
	rate, channels, validBits int
}

func (l wasapiLayout) wave(src Format) wasapiWave {
	var w wasapiWave
	put16, put32 := binary.LittleEndian.PutUint16, binary.LittleEndian.PutUint32
	tag := uint16(wasapiPCM)
	if l.encoding == F32 {
		tag = wasapiIEEEFloat
	}
	stride := src.Channels * l.encoding.Bytes()
	put16(w[0:], tag)
	put16(w[2:], uint16(src.Channels))
	put32(w[4:], uint32(src.SampleRate))
	put32(w[8:], uint32(src.SampleRate*stride))
	put16(w[12:], uint16(stride))
	put16(w[14:], uint16(l.encoding.Bits()))
	if l.plain {
		return w
	}
	put16(w[0:], wasapiExtensible)
	put16(w[16:], 22)
	put16(w[18:], uint16(l.validBits))
	// Conventional speaker order (mono through 7.1). Larger streams have
	// no implicit speaker mapping. WAVE_FORMAT_DIRECTOUT uses a zero mask.
	masks := [...]uint32{0, 0x4, 0x3, 0x7, 0x33, 0x37, 0x3f, 0x70f, 0x63f}
	if src.Channels < len(masks) {
		put32(w[20:], masks[src.Channels])
	}
	put16(w[24:], tag)
	copy(w[28:], []byte{0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71})
	return w
}

func wasapiParseWave(w []byte) wasapiFormat {
	if len(w) < 16 {
		return wasapiFormat{}
	}
	get16, get32 := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
	format := wasapiFormat{int(get32(w[4:])), int(get16(w[2:])), int(get16(w[14:]))}
	if len(w) >= 40 && get16(w) == wasapiExtensible && get16(w[16:]) >= 22 {
		if valid := int(get16(w[18:])); valid > 0 && valid <= format.validBits {
			format.validBits = valid
		}
	}
	return format
}

func wasapiMix(client *wasapiObject) (wasapiFormat, error) {
	var w *byte
	hr := client.call(8, uintptr(unsafe.Pointer(&w))) // IAudioClient::GetMixFormat
	if err := wasapiError("get shared mixer format", hr); err != nil {
		return wasapiFormat{}, err
	}
	defer wasapiFree.Call(uintptr(unsafe.Pointer(w)))
	// Only rate and layout are used from the mixer, so no extension is read.
	return wasapiParseWave(unsafe.Slice(w, 18)), nil
}

// wasapiExclusiveLayouts lists what to offer the device, best first.
// processed samples are rounded with dither anyway, so they may go out in
// any integer format; hardly any device takes floats.
func wasapiExclusiveLayouts(src Format, processed bool) []wasapiLayout {
	var layouts []wasapiLayout
	add := func(enc Encoding, validBits int) {
		layouts = append(layouts, wasapiLayout{encoding: enc, validBits: validBits})
		if src.Channels <= 2 && validBits == enc.Bits() {
			// Some drivers only recognize the legacy mono/stereo PCM header.
			layouts = append(layouts, wasapiLayout{encoding: enc, validBits: validBits, plain: true})
		}
	}
	if src.Float {
		add(F32, 32)
		if processed {
			add(S32, 32)
			add(S32, 24)
			add(S24, 24)
			add(S16, 16)
		}
		return layouts
	}
	if src.BitDepth <= 16 {
		add(S16, 16)
	}
	if src.BitDepth <= 24 {
		add(S24, 24)
		add(S32, 24)
	}
	add(S32, 32)
	return layouts
}

func wasapiInitialize(client *wasapiObject, mode, flags, duration uintptr, w *wasapiWave) error {
	// REFERENCE_TIME arguments are int64 even on Windows/386. The chosen
	// duration fits in one word, and zero requests the default period.
	var hr uintptr
	if bits.UintSize == 32 {
		hr = client.call(3, mode, flags, duration, 0, 0, 0, uintptr(unsafe.Pointer(w)), 0)
	} else {
		hr = client.call(3, mode, flags, duration, 0, uintptr(unsafe.Pointer(w)), 0)
	}
	return wasapiError("initialize audio stream", hr)
}

func wasapiCheckFormat(cfg Config) error {
	if err := cfg.check(); err != nil {
		return err
	}
	if uint64(cfg.Format.SampleRate)*uint64(cfg.Format.Channels*4) > math.MaxUint32 {
		return fmt.Errorf("WASAPI cannot represent %v", cfg.Format)
	}
	return nil
}
