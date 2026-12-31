package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/azvyae/flow/internal/core"
)

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// count is "1 song" or "12 songs".
func count(n int, singular string) string {
	if n != 1 {
		singular += "s"
	}
	return thousands(n) + " " + singular
}

// clock is a time such as 0:07, 3:42 or 1:02:09.
func clock(ms int64) string {
	s := max(0, ms) / 1000
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// total is a long duration: "4 min" or "3 hr 12 min".
func total(ms int64) string {
	m := (ms + 30000) / 60000
	if m >= 60 {
		if m%60 == 0 {
			return fmt.Sprintf("%s hr", thousands(int(m/60)))
		}
		return fmt.Sprintf("%s hr %d min", thousands(int(m/60)), m%60)
	}
	return fmt.Sprintf("%d min", max(1, m))
}

func artists(a []core.ArtistRef) string {
	names := make([]string, len(a))
	for i, x := range a {
		names[i] = x.Name
	}
	return strings.Join(names, ", ")
}

func join(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), sep)
}

var codecNames = map[string]string{
	"flac": "FLAC", "alac": "ALAC", "wav": "WAV", "aiff": "AIFF", "mp3": "MP3",
	"vorbis": "Ogg Vorbis", "opus": "Opus", "aac": "AAC", "spotify": "Spotify",
}

func codecName(c string) string {
	if n := codecNames[c]; n != "" {
		return n
	}
	return strings.ToUpper(c)
}

func khz(hz int) string { return strconv.FormatFloat(float64(hz)/1000, 'f', -1, 64) }

func resolution(rate, depth int) string {
	r, d := "", ""
	if rate > 0 {
		r = khz(rate) + " kHz"
	}
	if depth > 0 {
		d = fmt.Sprintf("%d-bit", depth)
	}
	return join("/", d, r)
}

// shortFormat is for table cells: "FLAC 24/96", "MP3 320".
func shortFormat(f *core.AudioFormat) string {
	switch {
	case f == nil:
		return ""
	case f.Lossless && f.BitDepth > 0 && f.SampleRate > 0:
		return fmt.Sprintf("%s %d/%s", codecName(f.Codec), f.BitDepth, khz(f.SampleRate))
	case f.BitrateKbps > 0:
		return fmt.Sprintf("%s %d", codecName(f.Codec), f.BitrateKbps)
	}
	return codecName(f.Codec)
}

// tierRates are the bitrates Spotify publishes for its quality steps.
var tierRates = map[string]string{"low": "24 kbps", "normal": "96 kbps", "high": "160 kbps", "very_high": "320 kbps"}

var tierNames = map[string]string{"low": "Low", "normal": "Normal", "high": "High", "very_high": "Very high", "lossless": "Lossless"}

// badge is the quality in words. detail is empty when there is nothing
// honest to add.
type badge struct{ kind, label, detail string }

func formatBadge(f *core.AudioFormat) badge {
	if f == nil {
		return badge{}
	}
	if f.Lossless {
		b := badge{"lossless", "Lossless", resolution(f.SampleRate, f.BitDepth)}
		if f.BitDepth > 16 || f.SampleRate > 48000 {
			b.kind, b.label = "hires", "Hi-Res Lossless"
		}
		return b
	}
	b := badge{"lossy", "Lossy", tierRates[f.Tier]}
	if f.Codec != "" && f.Codec != "spotify" {
		b.label = codecName(f.Codec)
	}
	if f.BitrateKbps > 0 {
		b.detail = fmt.Sprintf("%d kbps", f.BitrateKbps)
	}
	return b
}

var ldacRates = map[string]int{"hq": 990, "sq": 660, "mq": 330}

// playbackBadge is the badge in the playback bar. Over Bluetooth the codec of
// the link is the honest headline, whatever the file is.
func playbackBadge(p core.SignalPath) badge {
	if viaSpotifyApp(p) {
		return badge{"spotify", "Spotify App", ""}
	}
	if p.Quality == "" {
		return badge{}
	}
	if p.Device.Kind == "bluetooth" {
		b := badge{"bluetooth", "Bluetooth", ""}
		bt := p.Device.Bluetooth
		if bt == nil {
			return b
		}
		if bt.CodecLabel != "" {
			b.label = bt.CodecLabel
		}
		rate := 0
		for _, c := range bt.Available {
			if c.ID == bt.Codec {
				rate = c.BitrateKbps
			}
		}
		if bt.Codec == "ldac" {
			if bt.LdacQuality == "auto" {
				b.detail = "Adaptive"
				return b
			}
			if r := ldacRates[bt.LdacQuality]; r > 0 {
				rate = r
			}
		}
		if rate > 0 {
			b.detail = fmt.Sprintf("%d kbps", rate)
		}
		return b
	}
	b := formatBadge(p.Source)
	switch p.Quality {
	case "hires":
		b.kind, b.label = "hires", "Hi-Res Lossless"
	case "lossless":
		b.kind, b.label = "lossless", "Lossless"
	}
	if b.label == "" {
		b = badge{"lossy", "Lossy", ""}
	}
	return b
}

// viaSpotifyApp reports that the Spotify app plays: Flow then cannot know the
// quality, only where it is chosen.
func viaSpotifyApp(p core.SignalPath) bool {
	return p.Source != nil && p.Source.Codec == "spotify" && p.Source.Tier == ""
}
