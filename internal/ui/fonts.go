package ui

import (
	"bytes"
	"context"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/text"
	gofont "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/fontscan"
)

// instance is one weight of a variable font. Gio draws every weight of such
// a file with its default outlines, so the weights are made here.
type instance struct{ face *gofont.Face }

func (i instance) Face() *gofont.Face { return i.face }

// systemFamilies are the interface fonts to look for, best first.
func systemFamilies() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{".SF NS", "SF Pro Text", "SF Pro", "Helvetica Neue"}
	case "windows":
		return []string{"Segoe UI Variable Text", "Segoe UI Variable", "Segoe UI"}
	}
	out := []string{"Adwaita Sans", "Ubuntu Sans", "Ubuntu", "Noto Sans", "Cantarell", "DejaVu Sans"}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if b, err := exec.CommandContext(ctx, "gsettings", "get", "org.gnome.desktop.interface", "font-name").Output(); err == nil {
		// 'Ubuntu Sans 11', perhaps with a style before the size
		name := regexp.MustCompile(`\s+[\d.]+$`).ReplaceAllString(strings.Trim(strings.TrimSpace(string(b)), "'"), "")
		if name != "" {
			out = append([]string{name}, out...)
		}
	}
	return out
}

// newShaper prepares text drawing with the system's interface font. Other
// scripts fall back to the other fonts of the system.
func newShaper() *text.Shaper {
	cache, _ := os.UserCacheDir()
	fm := fontscan.NewFontMap(log.New(io.Discard, "", 0))
	if err := fm.UseSystemFonts(cache); err != nil {
		return text.NewShaper()
	}
	if runtime.GOOS == "darwin" {
		// The system font is hidden from the list of families.
		if faces := instances("/System/Library/Fonts/SFNS.ttf"); faces != nil {
			return text.NewShaper(text.WithCollection(faces))
		}
	}
	for _, family := range systemFamilies() {
		var loc fontscan.Location
		for _, l := range fm.FindSystemFonts(family) {
			if !strings.Contains(strings.ToLower(filepath.Base(l.File)), "italic") {
				loc = l
				break
			}
		}
		if loc.File == "" {
			continue
		}
		if faces := instances(loc.File); faces != nil {
			return text.NewShaper(text.WithCollection(faces))
		}
		typeface = font.Typeface(family + ", sans-serif") // a static family
		break
	}
	return text.NewShaper()
}

var wght = ot.MustNewTag("wght")

// instances loads the weights Flow uses from a variable font file, or
// returns nil when the file is not one.
func instances(file string) []text.FontFace {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	ld, err := ot.NewLoader(bytes.NewReader(data))
	if err != nil || !ld.HasTable(ot.MustNewTag("fvar")) {
		return nil
	}
	parsed, err := gofont.NewFont(ld)
	if err != nil {
		return nil
	}
	var out []text.FontFace
	for _, w := range []font.Weight{font.Normal, font.Medium, font.SemiBold, font.Bold} {
		// Gio tells faces apart by the address of their Font, so each weight
		// gets a copy. The copies share the parsed tables, which are large.
		f := *parsed
		face := gofont.NewFace(&f)
		// A little heavier than nominal: blending in linear light thins dark text.
		face.SetVariations([]gofont.Variation{{Tag: wght, Value: float32(w) + 440}})
		out = append(out, text.FontFace{Font: font.Font{Typeface: flowFace, Weight: w}, Face: instance{face}})
	}
	typeface = flowFace + ", sans-serif"
	return out
}

const flowFace = "Flow System"
