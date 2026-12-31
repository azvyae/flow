//go:build linux

package mediakeys

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"github.com/azvyae/swara/internal/core"
)

// busConfig is a session bus that belongs to one test: its own socket, no
// service files, nothing shared with the desktop's bus.
const busConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`

// startBus runs a private dbus-daemon and returns its address. The test is
// skipped where no dbus-daemon is installed.
func startBus(t *testing.T) string {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon is not installed")
	}
	// Not t.TempDir(): a socket path must stay under 108 bytes.
	dir, err := os.MkdirTemp("", "swmk")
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
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	// The daemon prints its address once it is listening: no waiting loop.
	address, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Skipf("dbus-daemon did not start: %v", err)
	}
	return strings.TrimSpace(address)
}

// rig is one MPRIS session on a private bus with a client looking at it.
type rig struct {
	t       *testing.T
	session Session
	client  *dbus.Conn
	player  dbus.BusObject
	signals chan *dbus.Signal
	clock   atomic.Int64 // what the session believes "now" is, Unix ms
}

func newRig(t *testing.T, opts Options) *rig {
	t.Helper()
	address := startBus(t)
	r := &rig{t: t}
	r.clock.Store(1_000_000)
	opts.Logger = quiet()
	var err error
	r.session, err = newSession(opts, false, func(emit func(Command)) (backend, error) {
		return openMPRIS(opts, emit, address, func() time.Time { return time.UnixMilli(r.clock.Load()) })
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.session.Close() })

	r.client, err = dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.client.Close() })
	r.player = r.client.Object(mprisName, mprisPath)
	if err := r.client.AddMatchSignal(dbus.WithMatchObjectPath(mprisPath)); err != nil {
		t.Fatal(err)
	}
	r.signals = make(chan *dbus.Signal, 64)
	r.client.Signal(r.signals)
	return r
}

func (r *rig) call(method string, args ...any) {
	r.t.Helper()
	if err := r.player.Call(mprisPlayer+"."+method, 0, args...).Err; err != nil {
		r.t.Fatalf("%s: %v", method, err)
	}
}

func (r *rig) get(iface, name string) any {
	r.t.Helper()
	var v dbus.Variant
	if err := r.player.Call(dbusProps+".Get", 0, iface, name).Store(&v); err != nil {
		r.t.Fatalf("Get %s: %v", name, err)
	}
	return v.Value()
}

func (r *rig) set(name string, value any) error {
	return r.player.Call(dbusProps+".Set", 0, mprisPlayer, name, dbus.MakeVariant(value)).Err
}

// changed waits for the next PropertiesChanged of the Player interface.
func (r *rig) changed() map[string]any {
	r.t.Helper()
	for {
		sig := next(r.t, r.signals, "PropertiesChanged")
		if sig.Name != dbusProps+".PropertiesChanged" {
			r.t.Fatalf("unexpected signal %s %v", sig.Name, sig.Body)
		}
		if sig.Body[0] != mprisPlayer {
			continue
		}
		out := map[string]any{}
		for k, v := range sig.Body[1].(map[string]dbus.Variant) {
			out[k] = v.Value()
		}
		return out
	}
}

func (r *rig) command() Command {
	r.t.Helper()
	return next(r.t, r.session.Commands(), "a command")
}

// noCommand checks that a call produced no command: the call has returned,
// so anything it queued would already be there.
func (r *rig) noCommand(after string) {
	r.t.Helper()
	select {
	case c := <-r.session.Commands():
		r.t.Errorf("%s produced %+v", after, c)
	default:
	}
}

func keys(m map[string]any) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
}

func TestMPRISProperties(t *testing.T) {
	r := newRig(t, Options{AppName: "Swara", DesktopEntry: "swara", ArtworkPath: func(u string) string {
		if strings.HasPrefix(u, "/artwork/") {
			return "/var/cache/swara/art/abc 512.jpg"
		}
		return ""
	}})

	// Before anything plays.
	var root map[string]dbus.Variant
	if err := r.player.Call(dbusProps+".GetAll", 0, mprisRoot).Store(&root); err != nil {
		t.Fatal(err)
	}
	if root["Identity"].Value() != "Swara" || root["DesktopEntry"].Value() != "swara" ||
		root["CanRaise"].Value() != true || root["CanQuit"].Value() != true || root["HasTrackList"].Value() != false {
		t.Errorf("root = %v", root)
	}
	if got := r.get(mprisPlayer, "PlaybackStatus"); got != "Stopped" {
		t.Errorf("status = %v", got)
	}
	if got := r.get(mprisPlayer, "CanPlay"); got != false {
		t.Errorf("CanPlay = %v", got)
	}
	md := r.get(mprisPlayer, "Metadata").(map[string]dbus.Variant)
	if len(md) != 1 || md["mpris:trackid"].Value() != noTrackPath {
		t.Errorf("metadata without a track = %v", md)
	}

	// A track starts.
	r.session.Update(playing(track("local:track:7", "Sinnerman"), 5000, r.clock.Load()))
	changed := r.changed()
	wantKeys := map[string]bool{"PlaybackStatus": true, "Metadata": true, "Volume": true, "CanGoNext": true,
		"CanGoPrevious": true, "CanPlay": true, "CanPause": true, "CanSeek": true}
	if !reflect.DeepEqual(keys(changed), wantKeys) {
		t.Errorf("changed = %v\nwant keys %v", changed, wantKeys)
	}
	if changed["PlaybackStatus"] != "Playing" || changed["Volume"] != 0.8 || changed["CanSeek"] != true {
		t.Errorf("changed = %v", changed)
	}
	md = r.get(mprisPlayer, "Metadata").(map[string]dbus.Variant)
	want := map[string]any{
		"mpris:trackid":     dbus.ObjectPath("/swara/track/local_3atrack_3a7"),
		"mpris:length":      int64(617_000_000),
		"mpris:artUrl":      "file:///var/cache/swara/art/abc%20512.jpg",
		"xesam:title":       "Sinnerman",
		"xesam:artist":      []string{"Nina Simone"},
		"xesam:album":       "Pastel Blues",
		"xesam:albumArtist": []string{"Nina Simone"},
		"xesam:genre":       []string{"Jazz"},
		"xesam:trackNumber": int32(9),
		"xesam:discNumber":  int32(1),
	}
	got := map[string]any{}
	for k, v := range md {
		got[k] = v.Value()
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("metadata = %#v\nwant       %#v", got, want)
	}
	if !md["mpris:trackid"].Value().(dbus.ObjectPath).IsValid() {
		t.Error("track ID is not a valid object path")
	}

	// Position is worked out when asked, from the last report and the clock.
	if got := r.get(mprisPlayer, "Position"); got != int64(5_000_000) {
		t.Errorf("position = %v", got)
	}
	r.clock.Add(2500)
	if got := r.get(mprisPlayer, "Position"); got != int64(7_500_000) {
		t.Errorf("position 2.5 s later = %v", got)
	}

	// Pausing announces the status and nothing else; the position stops.
	paused := playing(track("local:track:7", "Sinnerman"), 7500, r.clock.Load())
	paused.Status = core.StatusPaused
	r.session.Update(paused)
	if changed := r.changed(); !reflect.DeepEqual(changed, map[string]any{"PlaybackStatus": "Paused"}) {
		t.Errorf("changed = %v", changed)
	}
	r.clock.Add(60_000)
	if got := r.get(mprisPlayer, "Position"); got != int64(7_500_000) {
		t.Errorf("position while paused = %v", got)
	}

	// Shuffle, repeat, volume and the end of the queue.
	s := paused
	s.Shuffle, s.Repeat, s.Volume, s.CanNext = true, core.RepeatAll, 0.25, false
	r.session.Update(s)
	if changed := r.changed(); !reflect.DeepEqual(changed, map[string]any{"Shuffle": true, "LoopStatus": "Playlist", "Volume": 0.25, "CanGoNext": false}) {
		t.Errorf("changed = %v", changed)
	}

	// A Spotify track: the picture is Spotify's own address, and the link is kept.
	sp := track("spotify:track:6rqhFgbbKwnb9MLmUQDhG6", "Feeling Good")
	sp.Source, sp.ArtworkURL, sp.ExternalURL = core.SourceSpotify, "https://i.scdn.co/image/ab67", "https://open.spotify.com/track/6rqhFgbbKwnb9MLmUQDhG6"
	s.Track, s.PositionMs = sp, 0
	r.session.Update(s)
	changed = r.changed()
	md2 := changed["Metadata"].(map[string]dbus.Variant)
	if len(changed) != 1 || md2["mpris:artUrl"].Value() != "https://i.scdn.co/image/ab67" ||
		md2["xesam:url"].Value() != "https://open.spotify.com/track/6rqhFgbbKwnb9MLmUQDhG6" ||
		md2["mpris:trackid"].Value() != dbus.ObjectPath("/swara/track/spotify_3atrack_3a6rqhFgbbKwnb9MLmUQDhG6") {
		t.Errorf("changed = %v", changed)
	}

	// Everything stops.
	r.session.Update(core.PlaybackState{Status: core.StatusStopped, Volume: 0.25, Shuffle: true, Repeat: core.RepeatAll})
	changed = r.changed()
	if changed["PlaybackStatus"] != "Stopped" || changed["CanPlay"] != false || changed["CanSeek"] != false || changed["CanGoPrevious"] != false {
		t.Errorf("changed = %v", changed)
	}
	if got := r.get(mprisPlayer, "Position"); got != int64(0) {
		t.Errorf("position with nothing playing = %v", got)
	}
}

func TestMPRISSeeked(t *testing.T) {
	r := newRig(t, Options{AppName: "Swara"})
	tr := track("local:track:7", "Sinnerman")
	r.session.Update(playing(tr, 5000, r.clock.Load()))
	r.changed()

	// Ten seconds of plain playback, reported again: not a seek. The seek
	// that follows is the first signal the client sees.
	r.clock.Add(10_000)
	r.session.Update(playing(tr, 15_000, r.clock.Load()))
	r.session.Update(playing(tr, 120_000, r.clock.Load()))
	sig := next(t, r.signals, "Seeked")
	if sig.Name != mprisPlayer+".Seeked" || !reflect.DeepEqual(sig.Body, []any{int64(120_000_000)}) {
		t.Errorf("signal = %s %v, want Seeked 120 s", sig.Name, sig.Body)
	}
	if got := r.get(mprisPlayer, "Position"); got != int64(120_000_000) {
		t.Errorf("position after the seek = %v", got)
	}
}

func TestMPRISCommands(t *testing.T) {
	r := newRig(t, Options{AppName: "Swara"})
	r.session.Update(playing(track("local:track:7", "Sinnerman"), 5000, r.clock.Load()))
	r.changed()

	for method, want := range map[string]Command{
		"Play":      {Kind: CmdPlay},
		"Pause":     {Kind: CmdPause},
		"PlayPause": {Kind: CmdToggle},
		"Stop":      {Kind: CmdStop},
		"Next":      {Kind: CmdNext},
		"Previous":  {Kind: CmdPrevious},
	} {
		r.call(method)
		if got := r.command(); got != want {
			t.Errorf("%s -> %+v, want %+v", method, got, want)
		}
	}

	r.call("Seek", int64(-10_000_000))
	if got, want := r.command(), (Command{Kind: CmdSeekBy, OffsetMs: -10_000}); got != want {
		t.Errorf("Seek -> %+v", got)
	}
	current := dbus.ObjectPath("/swara/track/local_3atrack_3a7")
	r.call("SetPosition", current, int64(90_000_000))
	if got, want := r.command(), (Command{Kind: CmdSeekTo, PositionMs: 90_000}); got != want {
		t.Errorf("SetPosition -> %+v", got)
	}
	// Late or impossible requests are dropped, as the specification says.
	r.call("SetPosition", dbus.ObjectPath("/swara/track/local_3atrack_3a6"), int64(1_000_000))
	r.noCommand("SetPosition for another track")
	r.call("SetPosition", current, int64(-1))
	r.noCommand("SetPosition before the start")
	r.call("SetPosition", current, int64(618_000_000))
	r.noCommand("SetPosition past the end")

	for _, tc := range []struct {
		name  string
		value any
		want  Command
	}{
		{"Volume", 0.4, Command{Kind: CmdSetVolume, Volume: 0.4}},
		{"Volume", 7.0, Command{Kind: CmdSetVolume, Volume: 1}},
		{"Volume", -1.0, Command{Kind: CmdSetVolume, Volume: 0}},
		{"Shuffle", true, Command{Kind: CmdSetShuffle, Shuffle: true}},
		{"LoopStatus", "Track", Command{Kind: CmdSetRepeat, Repeat: core.RepeatOne}},
		{"LoopStatus", "Playlist", Command{Kind: CmdSetRepeat, Repeat: core.RepeatAll}},
		{"LoopStatus", "None", Command{Kind: CmdSetRepeat, Repeat: core.RepeatOff}},
	} {
		if err := r.set(tc.name, tc.value); err != nil {
			t.Errorf("Set %s: %v", tc.name, err)
			continue
		}
		if got := r.command(); got != tc.want {
			t.Errorf("Set %s=%v -> %+v, want %+v", tc.name, tc.value, got, tc.want)
		}
	}
	// A write does not change the property; only the player's next report does.
	if got := r.get(mprisPlayer, "Volume"); got != 0.8 {
		t.Errorf("Volume = %v after a write", got)
	}
	for name, value := range map[string]any{
		"Volume": "loud", "Shuffle": 1.0, "LoopStatus": "Forever", "PlaybackStatus": "Playing", "Position": int64(1), "NoSuchThing": true,
	} {
		if err := r.set(name, value); err == nil {
			t.Errorf("Set %s=%v was accepted", name, value)
		}
	}
	if err := r.set("Rate", 1.5); err != nil {
		t.Errorf("Set Rate: %v", err)
	}
	r.noCommand("bad writes")
	if err := r.player.Call(mprisPlayer+".OpenUri", 0, "file:///x.flac").Err; err == nil {
		t.Error("OpenUri should be refused")
	}

	root := r.client.Object(mprisName, mprisPath)
	for method, kind := range map[string]CommandKind{"Raise": CmdRaise, "Quit": CmdQuit} {
		if err := root.Call(mprisRoot+"."+method, 0).Err; err != nil {
			t.Fatal(err)
		}
		if got := r.command(); got.Kind != kind {
			t.Errorf("%s -> %+v", method, got)
		}
	}

	// At the end of the queue and on a stream that cannot seek, the
	// matching methods do nothing.
	s := playing(track("local:track:7", "Sinnerman"), 5000, r.clock.Load())
	s.CanNext, s.CanPrevious, s.CanSeek = false, false, false
	r.session.Update(s)
	r.changed()
	r.call("Next")
	r.call("Previous")
	r.call("Seek", int64(5_000_000))
	r.call("SetPosition", current, int64(1_000_000))
	r.noCommand("calls the state does not allow")
}

func TestMPRISIntrospection(t *testing.T) {
	r := newRig(t, Options{AppName: "Swara"})
	node, err := introspect.Call(r.player)
	if err != nil {
		t.Fatal(err)
	}
	methods := map[string]bool{}
	for _, iface := range node.Interfaces {
		for _, m := range iface.Methods {
			methods[iface.Name+"."+m.Name] = true
		}
	}
	// Every method the description promises must really be there.
	for name := range methods {
		if strings.HasPrefix(name, "org.freedesktop.DBus.Properties") || strings.HasSuffix(name, "Introspect") {
			continue
		}
		var args []any
		switch name {
		case mprisPlayer + ".Seek":
			args = []any{int64(0)}
		case mprisPlayer + ".SetPosition":
			args = []any{noTrackPath, int64(0)}
		case mprisPlayer + ".OpenUri":
			continue
		}
		if err := r.player.Call(name, 0, args...).Err; err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, want := range []string{mprisRoot + ".Raise", mprisPlayer + ".PlayPause", mprisPlayer + ".Seek", mprisPlayer + ".SetPosition"} {
		if !methods[want] {
			t.Errorf("%s is not described", want)
		}
	}
}

func TestMPRISNameAndClose(t *testing.T) {
	r := newRig(t, Options{AppName: "Swara"})
	hasOwner := func(name string) bool {
		var owned bool
		if err := r.client.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, name).Store(&owned); err != nil {
			t.Fatal(err)
		}
		return owned
	}
	if !hasOwner(mprisName) {
		t.Fatalf("%s is not on the bus", mprisName)
	}

	if err := r.session.Close(); err != nil {
		t.Fatal(err)
	}
	if hasOwner(mprisName) {
		t.Error("the name is still owned after Close")
	}
	if _, ok := <-r.session.Commands(); ok {
		t.Error("Commands should be closed")
	}
	r.session.Update(playing(track("local:track:7", "Sinnerman"), 0, 0)) // harmless
}

func TestMPRISSecondInstance(t *testing.T) {
	address := startBus(t)
	open := func() (*mpris, error) {
		return openMPRIS(Options{Logger: quiet()}, func(Command) {}, address, time.Now)
	}
	first, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer first.close()
	second, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer second.close()
	if first.name != mprisName {
		t.Errorf("first name = %s", first.name)
	}
	if want := fmt.Sprintf("%s.instance%d", mprisName, os.Getpid()); second.name != want {
		t.Errorf("second name = %s, want %s", second.name, want)
	}
}

// New itself, pointed at the private bus the way a desktop session points
// programs at theirs. The desktop's real bus is never touched.
func TestNewOnTheSessionBus(t *testing.T) {
	address := startBus(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	s, err := New(Options{AppName: "Swara", DesktopEntry: "swara", Logger: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	client, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var identity dbus.Variant
	if err := client.Object(mprisName, mprisPath).Call(dbusProps+".Get", 0, mprisRoot, "Identity").Store(&identity); err != nil {
		t.Fatal(err)
	}
	if identity.Value() != "Swara" {
		t.Errorf("Identity = %v", identity.Value())
	}
	if err := client.Object(mprisName, mprisPath).Call(mprisPlayer+".PlayPause", 0).Err; err != nil {
		t.Fatal(err)
	}
	if got := next(t, s.Commands(), "the command"); got.Kind != CmdToggle {
		t.Errorf("command = %+v", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMPRISWithoutBus(t *testing.T) {
	_, err := openMPRIS(Options{Logger: quiet()}, func(Command) {}, "unix:path=/nonexistent/swara-test-bus", time.Now)
	if err == nil {
		t.Fatal("no bus must be an error, not a silent session")
	}
}

func TestTrackPath(t *testing.T) {
	for id, want := range map[string]dbus.ObjectPath{
		"local:track:42":                 "/swara/track/local_3atrack_3a42",
		"spotify:track:6rqhFgbbKwnb9MLm": "/swara/track/spotify_3atrack_3a6rqhFgbbKwnb9MLm",
		"weird/id with spaces-é":         "/swara/track/weird_2fid_20with_20spaces_2d_c3_a9",
		"":                               "/swara/track/unknown",
	} {
		got := trackPath(id)
		if got != want || !got.IsValid() {
			t.Errorf("trackPath(%q) = %q (valid %v), want %q", id, got, got.IsValid(), want)
		}
	}
}
