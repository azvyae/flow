package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	flow "github.com/azvyae/flow/internal/app"
	"github.com/azvyae/flow/internal/audio"
	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/library"
	"github.com/azvyae/flow/internal/library/tags/tagtest"
	"github.com/azvyae/flow/internal/spotify"
)

// stage runs the real interface and services without a window or a sound
// card: tests click on it and take pictures of it.
type stage struct {
	t      testing.TB
	u      *UI
	router input.Router
	ops    op.Ops
	size   image.Point
	scale  float32
	win    *headless.Window
	closed int // calls of Host.Close
}

type stageHost struct{ s *stage }

func (h stageHost) Close()        { h.s.closed++ }
func (stageHost) Minimise()       {}
func (stageHost) ToggleMaximise() {}
func (stageHost) Quit()           {}

type prober struct{}

func (prober) Probe(path string) (core.AudioFormat, time.Duration, error) {
	return core.AudioFormat{Codec: "flac", Lossless: true, SampleRate: 96000, BitDepth: 24, Channels: 2, BitrateKbps: 2841}, 3*time.Minute + 42*time.Second, nil
}

func coverPicture(i int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 300, 300))
	a, b := uint8(60+i*53%180), uint8(40+i*97%200)
	for y := range 300 {
		for x := range 300 {
			c := color.RGBA{a, uint8(y * int(b) / 300), uint8(200 - x/3), 255}
			if d := (x-150)*(x-150) + (y-150)*(y-150); d < (40+i%5*18)*(40+i%5*18) {
				c = color.RGBA{b, a, uint8(90 + y/3), 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, nil)
	return buf.Bytes()
}

// newStage opens Flow with an invented library of albums with ten songs.
func newStage(t testing.TB, albums int) *stage {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	music := filepath.Join(dir, "Music")
	names := []string{"Paper Harbours", "Low Tide Radio", "The Glass Orchard", "Second Winter", "Night Ferry", "Marrow and Salt", "Small Hours"}
	words := []string{"Lantern", "Coastline", "Afterimage", "Slow Weather", "Undertow", "Meridian", "Honeycomb", "Fifth Floor", "Static Bloom", "Homeward"}
	for i := range albums {
		artist := names[i%len(names)]
		if i >= 70 {
			artist = fmt.Sprintf("%s %d", artist, i/70)
		}
		album := fmt.Sprintf("%s %s", words[i%10], words[(i/10+i*3+1)%10])
		if i >= 100 {
			album = fmt.Sprintf("%s %d", album, i)
		}
		for n := range 10 {
			s := tagtest.Spec{Title: words[(n+i)%10], Artists: []string{artist}, AlbumArtists: []string{artist}, Album: album, Track: n + 1, TrackTotal: 10, Date: fmt.Sprint(1990 + i%35)}
			if n == 0 && i < 40 {
				s.Picture = coverPicture(i)
			}
			p := filepath.Join(music, fmt.Sprintf("%04d/%02d.flac", i, n+1))
			data, err := tagtest.Build(".flac", s)
			if err == nil {
				err = os.MkdirAll(filepath.Dir(p), 0o755)
			}
			if err == nil {
				err = os.WriteFile(p, data, 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	lib, err := library.Open(ctx, library.Options{DataDir: filepath.Join(dir, "data"), CacheDir: filepath.Join(dir, "cache"), Prober: prober{}})
	if err != nil {
		t.Fatal(err)
	}
	engine, err := audio.NewPlayer(audio.Options{Backend: output.Null{}})
	if err != nil {
		t.Fatal(err)
	}
	remote, err := spotify.New(spotify.Config{ConfigDir: dir, Store: noTokens{}})
	if err != nil {
		t.Fatal(err)
	}
	s := &stage{t: t, size: image.Pt(1180, 760), scale: 1}
	var ready atomic.Pointer[UI] // services report from their own goroutines
	emit := func(name string, v any) {
		if u := ready.Load(); u != nil {
			u.Emit(name, v)
		}
	}
	if albums > 0 {
		if _, err := lib.AddFolder(ctx, music); err != nil {
			t.Fatal(err)
		}
	}
	settings := flow.NewSettingsService(filepath.Join(dir, "settings.json"), core.Settings{Appearance: "light", ResumeOnStart: true, CloseToTray: true}, engine, remote, emit)
	b := Backend{
		Player:   flow.NewPlayerService(ctx, lib, engine, remote.Player(), emit),
		Library:  flow.NewLibraryService(ctx, lib, func() (string, error) { return "", nil }, emit),
		Spotify:  flow.NewSpotifyService(ctx, remote, func() (string, error) { return "", nil }, func(string) error { return nil }, settings.SaveSpotify, emit),
		Settings: settings,
		Info:     core.AppInfo{Name: "Flow", Version: "0.2.0", OS: "linux", Arch: "amd64"},
		OpenURL:  func(string) error { return nil },
		Artwork:  lib.ArtworkFile,
	}
	if albums > 0 {
		if _, err := lib.Scan(ctx); err != nil {
			t.Fatal(err)
		}
	}
	b.Output = flow.NewOutputService(ctx, settings, engine, nil)
	mac = false
	s.u = New(b, stageHost{s})
	ready.Store(s.u)
	t.Cleanup(func() {
		cancel()
		_ = b.Player.Stop()
		_ = remote.Close()
		_ = engine.Close()
		_ = lib.Close()
		if s.win != nil {
			s.win.Release()
		}
	})
	s.settle()
	s.u.notice = "" // a machine without sound says so, which moves the content down
	return s
}

type noTokens struct{ spotify.TokenStore }

// frame draws once and hands the input areas to the router.
func (s *stage) frame() {
	s.ops.Reset()
	gtx := layout.Context{
		Ops: &s.ops, Now: time.Now(), Source: s.router.Source(),
		Metric:      unit.Metric{PxPerDp: s.scale, PxPerSp: s.scale},
		Constraints: layout.Exact(image.Pt(int(float32(s.size.X)*s.scale), int(float32(s.size.Y)*s.scale))),
	}
	s.u.Frame(gtx)
	s.router.Frame(&s.ops)
}

// settle draws until background work and animations had time to finish.
func (s *stage) settle() {
	// By the clock for work in the background, by frames for a slow machine.
	end := time.Now().Add(700 * time.Millisecond)
	for n := 0; n < 40 || time.Now().Before(end); n++ {
		s.frame()
		time.Sleep(8 * time.Millisecond)
	}
}

// click presses and releases at a point in dp.
func (s *stage) click(x, y int) { s.press(x, y, pointer.ButtonPrimary) }

func (s *stage) press(x, y int, b pointer.Buttons) {
	p := f32.Pt(float32(x)*s.scale, float32(y)*s.scale)
	at := func(k pointer.Kind, b pointer.Buttons) {
		s.router.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, Position: p, Buttons: b, Time: time.Duration(time.Now().UnixNano())})
		s.frame()
	}
	at(pointer.Move, 0)
	at(pointer.Press, b)
	at(pointer.Release, 0)
	s.settle()
}

func (s *stage) key(name key.Name, mods key.Modifiers) {
	s.router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press}, key.Event{Name: name, Modifiers: mods, State: key.Release})
	s.settle()
}

// picture saves the window as a PNG in FLOW_PICTURES, if that is set.
func (s *stage) picture(name string) {
	s.t.Helper()
	dir := os.Getenv("FLOW_PICTURES")
	if dir == "" {
		return
	}
	size := image.Pt(int(float32(s.size.X)*s.scale), int(float32(s.size.Y)*s.scale))
	if s.win == nil {
		w, err := headless.NewWindow(size.X, size.Y)
		if err != nil {
			s.t.Skipf("no GPU for pictures: %v", err)
		}
		s.win = w
	}
	s.frame()
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := s.win.Frame(&s.ops); err != nil {
		s.t.Fatal(err)
	}
	if err := s.win.Screenshot(img); err != nil {
		s.t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		s.t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		s.t.Fatal(err)
	}
}
