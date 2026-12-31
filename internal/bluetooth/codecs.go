package bluetooth

import (
	"strings"
	"unicode"

	"github.com/azvyae/swara/internal/core"
)

// codecEntry describes one codec PipeWire can negotiate.
type codecEntry struct {
	id      string // PipeWire's codec name: profile suffix and api.bluez5.codec
	label   string // what Swara shows
	pwLabel string // PipeWire's own description, as embedded in profile descriptions
	kbps    int    // typical maximum for stereo music, 0 = no single honest figure
}

// codecTable lists the codecs of PipeWire 1.6 (spa/plugins/bluez5/*-codec-*.c:
// .name and .description). Bitrates are the ceilings the specifications or
// PipeWire's encoder settings allow, not measurements:
//
//   - SBC 328 kbps: A2DP "high quality" (joint stereo, bitpool 53, 44.1 kHz).
//   - SBC-XQ 512 kbps: PipeWire caps the dual channel bitpool at the rate every
//     A2DP sink must accept (a2dp-codec-sbc.c, default_bitpool). The 552 kbps
//     often quoted for SBC-XQ is a different bitpool that PipeWire does not use.
//   - AAC 320 kbps: PipeWire's DEFAULT_AAC_BITRATE ceiling.
//   - aptX 352 kbps (16 bit, 44.1 kHz, 4:1) and aptX HD 576 kbps (24 bit, 48 kHz, 4:1).
//   - LDAC 990 kbps at "hq" (660 at "sq", 330 at "mq"; libldac ldacBT.h).
//   - FastStream 212 kbps (SBC at a fixed bitpool).
//   - Opus 05 320 / 600 / 900 kbps: BITRATE_MAX in a2dp-codec-opus.c.
//   - LC3 248 kbps: two channels of the highest Basic Audio Profile preset (48_6, 124 kbps each).
//
// A codec that is not listed is shown by PipeWire's description when the
// device provides one, otherwise by its ID, with bitrate 0.
var codecTable = []codecEntry{
	{"sbc", "SBC", "SBC", 328},
	{"sbc_xq", "SBC-XQ", "SBC-XQ", 512},
	{"aac", "AAC", "AAC", 320},
	{"aac_eld", "AAC-ELD", "AAC-ELD", 0},
	{"aptx", "aptX", "aptX", 352},
	{"aptx_hd", "aptX HD", "aptX HD", 576},
	{"aptx_ll", "aptX Low Latency", "aptX-LL", 352},
	{"aptx_ll_duplex", "aptX Low Latency", "aptX-LL", 352},
	{"ldac", "LDAC", "LDAC", 990},
	{"faststream", "FastStream", "FastStream", 212},
	{"faststream_duplex", "FastStream", "FastStream", 212},
	{"lc3plus_hr", "LC3plus HR", "LC3plus HR", 0},
	{"opus_05", "Opus", "Opus 05", 320},
	{"opus_05_51", "Opus 5.1", "Opus 05 5.1 Surround", 600},
	{"opus_05_71", "Opus 7.1", "Opus 05 7.1 Surround", 900},
	{"opus_05_duplex", "Opus", "Opus 05 Duplex", 320},
	{"opus_05_pro", "Opus Pro Audio", "Opus 05 Pro Audio", 0},
	{"opus_g", "Opus", "Opus", 0},
	{"lc3", "LC3", "LC3", 248},
	// Call codecs. They are never offered for music, but a headset in
	// "headset" mode really is using one of them, and Swara says so.
	{"cvsd", "CVSD", "CVSD", 0},
	{"msbc", "mSBC", "MSBC", 0},
	{"lc3_swb", "LC3-SWB", "LC3-SWB", 0},
	{"lc3_a127", "LC3 24 kHz", "LC3-24kHz", 0},
	// Hearing aids (ASHA).
	{"g722", "G.722", "G722", 0},
}

func findCodec(id string) (codecEntry, bool) {
	for _, c := range codecTable {
		if c.id == id {
			return c, true
		}
	}
	return codecEntry{}, false
}

// describeCodec turns a codec ID into what the frontend shows. pwLabel is
// PipeWire's description for a codec this table does not know ("" = none).
func describeCodec(id, pwLabel string) core.BluetoothCodec {
	if c, ok := findCodec(id); ok {
		return core.BluetoothCodec{ID: id, Label: c.label, BitrateKbps: c.kbps}
	}
	if pwLabel != "" {
		return core.BluetoothCodec{ID: id, Label: pwLabel}
	}
	return core.BluetoothCodec{ID: id, Label: id}
}

// codecLabel is describeCodec's label alone.
func codecLabel(id string) string {
	if id == "" {
		return ""
	}
	return describeCodec(id, "").Label
}

// codecFromDescription finds the codec a profile description names.
//
// PipeWire builds "High Fidelity Playback (A2DP Sink, codec LDAC)" (possibly
// translated) by inserting the codec's own description, so the codec is the
// last word group before the closing bracket. candidates are descriptions to
// try, in order of trust; the longest one that ends the text on a word
// boundary wins, so "aptX HD" beats "aptX" and "mSBC" is not read as "SBC".
func codecFromDescription(description string, candidates []string) string {
	text := strings.TrimRightFunc(description, func(r rune) bool {
		return unicode.IsSpace(r) || r == ')' || r == '）' || r == '.'
	})
	best := ""
	for _, c := range candidates {
		if c == "" || len(c) <= len(best) || !strings.HasSuffix(text, c) {
			continue
		}
		rest := []rune(strings.TrimSuffix(text, c))
		if n := len(rest); n > 0 && (unicode.IsLetter(rest[n-1]) || unicode.IsDigit(rest[n-1]) || rest[n-1] == '-') {
			continue
		}
		best = c
	}
	return best
}

// codecIDForDescription maps PipeWire's description to a codec ID using the
// table. Two IDs can share a description (aptX-LL and its duplex variant);
// the plain one comes first in the table and wins, which is only used when
// PipeWire did not give the name itself.
func codecIDForDescription(pwLabel string) string {
	for _, c := range codecTable {
		if c.pwLabel == pwLabel {
			return c.id
		}
	}
	return ""
}

func tableDescriptions() []string {
	out := make([]string, 0, len(codecTable))
	for _, c := range codecTable {
		out = append(out, c.pwLabel)
	}
	return out
}
