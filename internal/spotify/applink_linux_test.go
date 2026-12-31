package spotify

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/azvyae/flow/internal/core"
)

const busConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy>
</busconfig>
`

// startBus runs a session bus that belongs to one test.
func startBus(t *testing.T) string {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon is not installed")
	}
	dir, err := os.MkdirTemp("", "flowsp") // a socket path must stay short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	conf := filepath.Join(dir, "bus.conf")
	if err := os.WriteFile(conf, fmt.Appendf(nil, busConfig, filepath.Join(dir, "bus")), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(daemon, "--config-file="+conf, "--nofork", "--nopidfile", "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start dbus-daemon: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Skipf("dbus-daemon did not start: %v", err)
	}
	return strings.TrimSpace(address)
}

// fakeSpotify is the Spotify app as other programs see it on the bus.
type fakeSpotify struct {
	t    *testing.T
	conn *dbus.Conn

	mu    sync.Mutex
	props map[string]dbus.Variant
	pos   int64
	calls []string
	deaf  int // how many OpenUri calls it misses
}

func startSpotify(t *testing.T, address string) *fakeSpotify {
	t.Helper()
	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSpotify{t: t, conn: conn, props: map[string]dbus.Variant{
		"PlaybackStatus": dbus.MakeVariant("Stopped"), "LoopStatus": dbus.MakeVariant("None"), "Shuffle": dbus.MakeVariant(false),
		"Volume": dbus.MakeVariant(0.4), "Metadata": dbus.MakeVariant(map[string]dbus.Variant{}),
		"CanGoNext": dbus.MakeVariant(true), "CanGoPrevious": dbus.MakeVariant(true), "CanSeek": dbus.MakeVariant(true),
	}}
	methods := map[string]any{"Play": f.play, "Pause": f.pause, "Next": f.next, "Previous": f.previous, "SetPosition": f.setPosition, "OpenUri": f.openURI}
	if err := conn.ExportMethodTable(methods, mprisPath, mprisPlayer); err != nil {
		t.Fatal(err)
	}
	if err := conn.ExportMethodTable(map[string]any{"Get": f.get, "GetAll": f.getAll, "Set": f.set}, mprisPath, dbusProps); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.RequestName(mprisSpotify, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return f
}

func (f *fakeSpotify) call(name string) { f.mu.Lock(); f.calls = append(f.calls, name); f.mu.Unlock() }

func (f *fakeSpotify) change(props map[string]any) {
	out := map[string]dbus.Variant{}
	f.mu.Lock()
	for k, v := range props {
		out[k] = dbus.MakeVariant(v)
		f.props[k] = out[k]
	}
	f.mu.Unlock()
	_ = f.conn.Emit(mprisPath, dbusProps+".PropertiesChanged", mprisPlayer, out, []string{})
}

func (f *fakeSpotify) load(id string) {
	f.mu.Lock()
	f.pos = 0
	f.mu.Unlock()
	f.change(map[string]any{"PlaybackStatus": "Playing", "Metadata": map[string]dbus.Variant{
		"mpris:trackid": dbus.MakeVariant("/com/spotify/track/" + id), "mpris:length": dbus.MakeVariant(uint64(200_000_000)),
		"mpris:artUrl": dbus.MakeVariant("https://i.scdn.co/image/abc"), "xesam:title": dbus.MakeVariant("Song " + id),
		"xesam:album": dbus.MakeVariant("Album"), "xesam:artist": dbus.MakeVariant([]string{"One", "Two"}),
		"xesam:url": dbus.MakeVariant("https://open.spotify.com/track/" + id),
	}})
}

func (f *fakeSpotify) play() *dbus.Error {
	f.call("Play")
	f.change(map[string]any{"PlaybackStatus": "Playing"})
	return nil
}
func (f *fakeSpotify) pause() *dbus.Error {
	f.call("Pause")
	f.change(map[string]any{"PlaybackStatus": "Paused"})
	return nil
}
func (f *fakeSpotify) next() *dbus.Error     { f.call("Next"); f.load("next"); return nil }
func (f *fakeSpotify) previous() *dbus.Error { f.call("Previous"); f.load("previous"); return nil }
func (f *fakeSpotify) setPosition(id dbus.ObjectPath, us int64) *dbus.Error {
	f.call("SetPosition " + string(id))
	f.mu.Lock()
	f.pos = us
	f.mu.Unlock()
	_ = f.conn.Emit(mprisPath, mprisPlayer+".Seeked", us)
	return nil
}
func (f *fakeSpotify) openURI(uri string) *dbus.Error {
	f.call("OpenUri " + uri)
	f.mu.Lock()
	missed := f.deaf > 0
	f.deaf--
	f.mu.Unlock()
	if !missed {
		f.load(uri[strings.LastIndex(uri, ":")+1:])
	}
	return nil
}
func (f *fakeSpotify) get(_, name string) (dbus.Variant, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if name == "Position" {
		return dbus.MakeVariant(f.pos), nil
	}
	return f.props[name], nil
}
func (f *fakeSpotify) getAll(string) (map[string]dbus.Variant, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]dbus.Variant{}
	for k, v := range f.props {
		out[k] = v
	}
	return out, nil
}
func (f *fakeSpotify) set(_, name string, v dbus.Variant) *dbus.Error {
	f.call("Set " + name)
	f.change(map[string]any{name: v.Value()})
	return nil
}

func (f *fakeSpotify) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func TestAppPlayerOverMPRIS(t *testing.T) {
	bus := startBus(t)
	timing := quickTiming()
	timing.queue = time.Hour
	r := newAppRig(t, bus, timing)
	ctx := testContext(t)
	if d := r.p.Detail(); d.Connected || d.Run != 0 {
		t.Fatalf("detail without the app = %+v", d)
	}
	var app *fakeSpotify
	r.host.onStart = func() {
		app = startSpotify(t, bus)
		r.connect.edit(func() { r.connect.device = "desk" })
	}
	r.ok(r.p.Prepare(ctx))

	// The app's own buttons reach Flow at once.
	app.load("one")
	st := r.state("a track started in the app", playing("spotify:track:one"))
	if st.Volume != 0.4 || st.DurationMs != 200000 || len(st.Track.Artists) != 2 || st.Track.ExternalURL != "https://open.spotify.com/track/one" ||
		!st.CanNext || !st.CanSeek || !r.p.Detail().DeviceActive {
		t.Errorf("state = %+v", st)
	}
	r.p.SetInUse(true)
	r.ok(r.p.Pause(ctx))
	r.state("the pause", func(st core.PlaybackState) bool { return st.Status == core.StatusPaused })
	r.ok(r.p.Resume(ctx))
	r.state("playback", playing("spotify:track:one"))
	r.ok(r.p.Seek(ctx, 42000))
	r.state("the seek", func(st core.PlaybackState) bool { return st.PositionMs == 42000 })
	r.ok(r.p.Next(ctx))
	r.state("the next track", playing("spotify:track:next"))
	r.ok(r.p.Previous(ctx))
	r.state("the previous track", playing("spotify:track:previous"))
	r.ok(r.p.SetVolume(ctx, 0.8))
	r.ok(r.p.SetShuffle(ctx, true))
	r.ok(r.p.SetRepeat(ctx, core.RepeatAll))
	r.state("the options", func(st core.PlaybackState) bool {
		return st.Volume == 0.8 && st.Shuffle && st.Repeat == core.RepeatAll
	})
	want := []string{"Pause", "Play", "SetPosition /com/spotify/track/one", "Next", "Previous", "Set Volume", "Set Shuffle", "Set LoopStatus"}
	if got := app.seen(); !slices.Equal(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
	if n, m := r.web.count("/me/player"), len(r.commandsSeen()); n+m != 0 {
		t.Errorf("%d reads and %d commands went to the Web API", n, m)
	}

	// The user quits the app, and opens it again.
	app.conn.Close()
	r.w.until(t, "the app to be gone", func() bool { return !r.p.Detail().Connected })
	if st := r.p.State(); st.Track != nil || st.Status != core.StatusStopped {
		t.Errorf("state without the app = %+v", st)
	}
	startSpotify(t, bus).load("again")
	r.state("the app to be back", playing("spotify:track:again"))
	if d := r.p.Detail(); d.Run != 2 {
		t.Errorf("run = %d, want 2", d.Run)
	}
}

func TestAppPlayerStartsMusicOnLinux(t *testing.T) {
	bus := startBus(t)
	r := newAppRig(t, bus, quickTiming())
	ctx := testContext(t)
	app := startSpotify(t, bus)
	r.w.until(t, "the app", func() bool { return r.p.Detail().Connected })
	r.connect.edit(func() { r.connect.device = "desk" })

	// The first start goes through the Web API, which confirms Premium.
	r.ok(r.p.Play(ctx, "spotify:album:abc", ""))
	if got := app.seen(); len(got) != 0 || r.getPremium() != PremiumVerified {
		t.Fatalf("calls = %q, premium %v", got, r.getPremium())
	}
	// After that the app is told directly what it can be told.
	r.ok(r.p.Play(ctx, "spotify:album:xyz", ""))
	r.state("the album", playing("spotify:track:xyz"))
	r.ok(r.p.Play(ctx, "spotify:playlist:mix", "spotify:track:two"))
	r.ok(r.p.PlayTracks(ctx, []string{"spotify:track:a", "spotify:track:b"}, 1))
	r.ok(r.p.PlayTracks(ctx, []string{"spotify:track:a", "spotify:track:b"}, 0))
	if n := r.web.count("/me/player/play"); n != 3 {
		t.Errorf("%d Web API starts, want 3", n)
	}
	if got, want := app.seen(), []string{"OpenUri spotify:album:xyz", "OpenUri spotify:track:b"}; !slices.Equal(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}

	// Offline: downloaded music still plays, from the chosen track.
	r.web.srv.CloseClientConnections()
	r.web.srv.Close()
	r.ok(r.p.Play(ctx, "spotify:playlist:mix", "spotify:track:offline"))
	r.state("the offline track", playing("spotify:track:offline"))
	r.ok(r.p.PlayTracks(ctx, []string{"spotify:track:x", "spotify:track:y"}, 0))
	r.state("the offline list", playing("spotify:track:x"))
	if err := r.p.AddToQueue(ctx, "spotify:track:z"); err == nil {
		t.Error("queueing offline did not fail")
	}
}

func TestAppPlayerColdStartOffline(t *testing.T) {
	bus := startBus(t)
	timing := quickTiming()
	timing.confirm = 20 * time.Millisecond
	r := newAppRig(t, bus, timing)
	ctx := testContext(t)
	r.web.srv.Close()
	var app *fakeSpotify
	r.host.onStart = func() { app = startSpotify(t, bus); app.mu.Lock(); app.deaf = 1; app.mu.Unlock() }
	r.ok(r.p.Prepare(ctx))
	r.ok(r.p.Play(ctx, "spotify:album:abc", "spotify:track:chosen"))
	r.state("the track after a second try", playing("spotify:track:chosen"))
	if got := app.seen(); len(got) != 2 {
		t.Errorf("calls = %q", got)
	}
}

func TestDesktopEntry(t *testing.T) {
	bin, data := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin)
	for _, name := range []string{"spotify", "flatpak"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(name, text string) {
		path := filepath.Join(data, "applications", name)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entry("com.spotify.Client.desktop", "[Desktop Entry]\nExec="+bin+"/flatpak run --command=spotify \"--file-forwarding\" com.spotify.Client @@u %U @@\n[Desktop Action x]\nExec=nothing\n")
	want := []string{bin + "/flatpak", "run", "--command=spotify", "--file-forwarding", "com.spotify.Client"}
	if got := spotifyCommand([]string{t.TempDir(), data}); !slices.Equal(got, want) {
		t.Errorf("flatpak: %q", got)
	}
	entry("spotify_spotify.desktop", "[Desktop Entry]\nExec="+bin+"/spotify %U\n")
	if got := spotifyCommand([]string{data}); !slices.Equal(got, []string{bin + "/spotify"}) {
		t.Errorf("snap: %q", got)
	}
	entry("spotify.desktop", "[Desktop Entry]\nExec=/gone/spotify %U\n")
	if got := spotifyCommand([]string{data}); !slices.Equal(got, []string{bin + "/spotify"}) {
		t.Errorf("a stale entry: %q", got)
	}
	if got := spotifyCommand(nil); !slices.Equal(got, []string{filepath.Join(bin, "spotify")}) {
		t.Errorf("command only: %q", got)
	}
	t.Setenv("PATH", t.TempDir())
	if got := spotifyCommand(nil); got != nil {
		t.Errorf("nothing installed: %q", got)
	}
}

func TestURIFromMPRIS(t *testing.T) {
	for _, tc := range [][3]string{
		{"/com/spotify/track/abc", "", "spotify:track:abc"},
		{"spotify:episode:abc", "", "spotify:episode:abc"},
		{"/org/other", "https://open.spotify.com/track/abc?si=1", "spotify:track:abc"},
		{"", "https://open.spotify.com/", ""},
		{"", "", ""},
	} {
		if got := uriFromMPRIS(tc[0], tc[1]); got != tc[2] {
			t.Errorf("uriFromMPRIS(%q, %q) = %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
}
