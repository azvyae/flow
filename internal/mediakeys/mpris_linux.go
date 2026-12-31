//go:build linux

package mediakeys

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"github.com/azvyae/swara/internal/core"
)

// MPRIS 2.2: https://specifications.freedesktop.org/mpris-spec/latest/
const (
	mprisName   = "org.mpris.MediaPlayer2.swara"
	mprisPath   = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	mprisRoot   = "org.mpris.MediaPlayer2"
	mprisPlayer = "org.mpris.MediaPlayer2.Player"
	dbusProps   = "org.freedesktop.DBus.Properties"
	noTrackPath = dbus.ObjectPath("/org/mpris/MediaPlayer2/TrackList/NoTrack")
	trackPrefix = "/swara/track/"
)

// New puts the player on the session bus as an MPRIS media player.
func New(opts Options) (Session, error) {
	return newSession(opts, false, func(emit func(Command)) (backend, error) {
		return openMPRIS(opts, emit, "", time.Now)
	})
}

// mpris is the MPRIS object. D-Bus calls arrive on goroutines of the bus
// connection, apply on the session's goroutine; mu guards what they share.
type mpris struct {
	opts Options
	log  *slog.Logger
	emit func(Command)
	now  func() time.Time
	conn *dbus.Conn
	name string

	mu     sync.Mutex
	cur    view
	artURL string // mpris:artUrl of cur
	artFor string // the artwork URL artURL was made from
}

// openMPRIS connects to the bus at address ("" = the session bus), claims the
// MPRIS name and exports the object.
func openMPRIS(opts Options, emit func(Command), address string, now func() time.Time) (*mpris, error) {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	var (
		conn *dbus.Conn
		err  error
	)
	if address == "" {
		// Not ConnectSessionBus: without a session bus that would start a
		// new bus daemon (dbus-launch) and leave it behind.
		if conn, err = dbus.SessionBusPrivateNoAutoStartup(); err == nil {
			if err = conn.Auth(nil); err == nil {
				err = conn.Hello()
			}
			if err != nil {
				conn.Close()
			}
		}
	} else {
		conn, err = dbus.Connect(address)
	}
	if err != nil {
		return nil, fmt.Errorf("mediakeys: session bus: %w", err)
	}
	m := &mpris{opts: opts, log: log, emit: emit, now: now, conn: conn, cur: reduce(core.PlaybackState{})}

	// The Go method behind MPRIS's "Seek" is called SeekBy: a method named
	// Seek with another signature than io.Seeker's trips go vet.
	rename := map[string]string{"SeekBy": "Seek"}
	exports := []struct {
		object any
		iface  string
	}{
		{rootMethods{m}, mprisRoot},
		{playerMethods{m}, mprisPlayer},
		{propMethods{m}, dbusProps},
		{introspect.Introspectable(mprisIntrospection), "org.freedesktop.DBus.Introspectable"},
	}
	for _, e := range exports {
		if err := conn.ExportWithMap(e.object, rename, mprisPath, e.iface); err != nil {
			conn.Close()
			return nil, fmt.Errorf("mediakeys: export %s: %w", e.iface, err)
		}
	}

	// A second copy of the player takes a name of its own, as the
	// specification asks, instead of fighting over the first.
	for _, name := range []string{mprisName, fmt.Sprintf("%s.instance%d", mprisName, os.Getpid())} {
		reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("mediakeys: request %s: %w", name, err)
		}
		if reply == dbus.RequestNameReplyPrimaryOwner {
			m.name = name
			break
		}
	}
	if m.name == "" {
		conn.Close()
		return nil, fmt.Errorf("mediakeys: the name %s is taken", mprisName)
	}
	return m, nil
}

func (m *mpris) close() error {
	if _, err := m.conn.ReleaseName(m.name); err != nil {
		m.log.Debug("mediakeys: release name", "error", err)
	}
	return m.conn.Close()
}

// apply stores the view and announces what changed. Position is never
// announced (clients work it out); a jump is announced with Seeked.
func (m *mpris) apply(v *view) {
	// Only this goroutine writes artFor and artURL, so it may read them
	// without the lock, and the caller's ArtworkPath (which may touch the
	// disk) runs without holding up property reads from the bus.
	prevArt, art := m.artURL, m.artURL
	if v.artworkURL != m.artFor {
		file, remote := artwork(m.opts, v.artworkURL)
		art = remote
		if file != "" {
			art = fileURL(file)
		}
	}
	m.mu.Lock()
	prev := m.cur
	m.cur, m.artFor, m.artURL = *v, v.artworkURL, art
	m.mu.Unlock()

	changed := map[string]dbus.Variant{}
	set := func(name string, differs bool, value any) {
		if differs {
			changed[name] = dbus.MakeVariant(value)
		}
	}
	set("PlaybackStatus", playbackStatus(&prev) != playbackStatus(v), playbackStatus(v))
	set("LoopStatus", prev.repeat != v.repeat, loopStatus(v.repeat))
	set("Shuffle", prev.shuffle != v.shuffle, v.shuffle)
	set("Metadata", !prev.sameTrack(v) || prevArt != art, metadata(v, art))
	set("Volume", prev.volume != v.volume, v.volume)
	set("CanGoNext", prev.canNext != v.canNext, v.canNext)
	set("CanGoPrevious", prev.canPrevious != v.canPrevious, v.canPrevious)
	set("CanPlay", prev.hasTrack != v.hasTrack, v.hasTrack)
	set("CanPause", prev.hasTrack != v.hasTrack, v.hasTrack)
	set("CanSeek", prev.canSeek != v.canSeek, v.canSeek)
	if len(changed) > 0 {
		m.signal(dbusProps+".PropertiesChanged", mprisPlayer, changed, []string{})
	}
	if jumped(&prev, v) {
		m.signal(mprisPlayer+".Seeked", v.position(m.now())*1000)
	}
}

func (m *mpris) signal(name string, values ...any) {
	if err := m.conn.Emit(mprisPath, name, values...); err != nil {
		m.log.Debug("mediakeys: emit failed", "signal", name, "error", err)
	}
}

func (m *mpris) snapshot() (view, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cur, m.artURL
}

// playbackStatus maps Swara's status to MPRIS, which has no "buffering": a
// track that is loading is, for the listener, playing.
func playbackStatus(v *view) string {
	switch v.status {
	case core.StatusPlaying, core.StatusBuffering:
		return "Playing"
	case core.StatusPaused:
		return "Paused"
	}
	return "Stopped"
}

func loopStatus(r core.RepeatMode) string {
	switch r {
	case core.RepeatOne:
		return "Track"
	case core.RepeatAll:
		return "Playlist"
	}
	return "None"
}

// trackPath makes the D-Bus object path MPRIS wants as a track's identity.
// Path elements may only hold letters, digits and "_", so every other byte
// of the track ID is written as "_" and two hex digits.
func trackPath(id string) dbus.ObjectPath {
	if id == "" {
		return dbus.ObjectPath(trackPrefix + "unknown")
	}
	var b strings.Builder
	b.WriteString(trackPrefix)
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "_%02x", c)
		}
	}
	return dbus.ObjectPath(b.String())
}

func metadata(v *view, art string) map[string]dbus.Variant {
	md := map[string]dbus.Variant{}
	if !v.hasTrack {
		md["mpris:trackid"] = dbus.MakeVariant(noTrackPath)
		return md
	}
	md["mpris:trackid"] = dbus.MakeVariant(trackPath(v.trackID))
	md["xesam:title"] = dbus.MakeVariant(v.title)
	if v.durationMs > 0 {
		md["mpris:length"] = dbus.MakeVariant(v.durationMs * 1000)
	}
	if art != "" {
		md["mpris:artUrl"] = dbus.MakeVariant(art)
	}
	if len(v.artists) > 0 {
		md["xesam:artist"] = dbus.MakeVariant(v.artists)
	}
	if v.album != "" {
		md["xesam:album"] = dbus.MakeVariant(v.album)
	}
	if v.albumArtist != "" {
		md["xesam:albumArtist"] = dbus.MakeVariant([]string{v.albumArtist})
	}
	if v.genre != "" {
		md["xesam:genre"] = dbus.MakeVariant([]string{v.genre})
	}
	if v.trackNumber > 0 {
		md["xesam:trackNumber"] = dbus.MakeVariant(int32(v.trackNumber))
	}
	if v.discNumber > 0 {
		md["xesam:discNumber"] = dbus.MakeVariant(int32(v.discNumber))
	}
	if v.link != "" {
		md["xesam:url"] = dbus.MakeVariant(v.link)
	}
	return md
}

// rootMethods is org.mpris.MediaPlayer2.
type rootMethods struct{ m *mpris }

func (r rootMethods) Raise() *dbus.Error {
	r.m.emit(Command{Kind: CmdRaise})
	return nil
}

func (r rootMethods) Quit() *dbus.Error {
	r.m.emit(Command{Kind: CmdQuit})
	return nil
}

// playerMethods is org.mpris.MediaPlayer2.Player. Play, pause and stop are
// passed on as they are; the player decides what they mean right now. The
// others do nothing when the matching Can… property is false, as the
// specification requires.
type playerMethods struct{ m *mpris }

func (p playerMethods) Play() *dbus.Error      { p.m.emit(Command{Kind: CmdPlay}); return nil }
func (p playerMethods) Pause() *dbus.Error     { p.m.emit(Command{Kind: CmdPause}); return nil }
func (p playerMethods) PlayPause() *dbus.Error { p.m.emit(Command{Kind: CmdToggle}); return nil }
func (p playerMethods) Stop() *dbus.Error      { p.m.emit(Command{Kind: CmdStop}); return nil }

func (p playerMethods) Next() *dbus.Error {
	if v, _ := p.m.snapshot(); v.canNext {
		p.m.emit(Command{Kind: CmdNext})
	}
	return nil
}

func (p playerMethods) Previous() *dbus.Error {
	if v, _ := p.m.snapshot(); v.canPrevious {
		p.m.emit(Command{Kind: CmdPrevious})
	}
	return nil
}

// SeekBy is MPRIS's Seek: move by an offset in microseconds.
func (p playerMethods) SeekBy(offset int64) *dbus.Error {
	if v, _ := p.m.snapshot(); v.canSeek && offset/1000 != 0 {
		p.m.emit(Command{Kind: CmdSeekBy, OffsetMs: offset / 1000})
	}
	return nil
}

// SetPosition moves to a position in microseconds. A request for another
// track than the current one arrived too late and is ignored, and so is a
// position outside the track.
func (p playerMethods) SetPosition(track dbus.ObjectPath, position int64) *dbus.Error {
	v, _ := p.m.snapshot()
	if !v.canSeek || !v.hasTrack || track != trackPath(v.trackID) {
		return nil
	}
	ms := position / 1000
	if position < 0 || (v.durationMs > 0 && ms > v.durationMs) {
		return nil
	}
	p.m.emit(Command{Kind: CmdSeekTo, PositionMs: ms})
	return nil
}

func (p playerMethods) OpenUri(string) *dbus.Error {
	return dbus.NewError("org.freedesktop.DBus.Error.NotSupported", []any{"Swara does not open addresses from other programs"})
}

// propMethods is org.freedesktop.DBus.Properties. It is written by hand
// because Position has to be worked out at the moment somebody asks.
type propMethods struct{ m *mpris }

func (p propMethods) rootProps() map[string]dbus.Variant {
	props := map[string]dbus.Variant{
		"CanQuit":             dbus.MakeVariant(true),
		"CanRaise":            dbus.MakeVariant(true),
		"CanSetFullscreen":    dbus.MakeVariant(false),
		"Fullscreen":          dbus.MakeVariant(false),
		"HasTrackList":        dbus.MakeVariant(false),
		"Identity":            dbus.MakeVariant(p.m.opts.AppName),
		"SupportedUriSchemes": dbus.MakeVariant([]string{}),
		"SupportedMimeTypes":  dbus.MakeVariant([]string{}),
	}
	if p.m.opts.DesktopEntry != "" {
		props["DesktopEntry"] = dbus.MakeVariant(p.m.opts.DesktopEntry)
	}
	return props
}

func (p propMethods) playerProps() map[string]dbus.Variant {
	v, art := p.m.snapshot()
	return map[string]dbus.Variant{
		"PlaybackStatus": dbus.MakeVariant(playbackStatus(&v)),
		"LoopStatus":     dbus.MakeVariant(loopStatus(v.repeat)),
		"Rate":           dbus.MakeVariant(1.0),
		"Shuffle":        dbus.MakeVariant(v.shuffle),
		"Metadata":       dbus.MakeVariant(metadata(&v, art)),
		"Volume":         dbus.MakeVariant(v.volume),
		"Position":       dbus.MakeVariant(v.position(p.m.now()) * 1000),
		"MinimumRate":    dbus.MakeVariant(1.0),
		"MaximumRate":    dbus.MakeVariant(1.0),
		"CanGoNext":      dbus.MakeVariant(v.canNext),
		"CanGoPrevious":  dbus.MakeVariant(v.canPrevious),
		"CanPlay":        dbus.MakeVariant(v.hasTrack),
		"CanPause":       dbus.MakeVariant(v.hasTrack),
		"CanSeek":        dbus.MakeVariant(v.canSeek),
		"CanControl":     dbus.MakeVariant(true),
	}
}

func (p propMethods) props(iface string) (map[string]dbus.Variant, *dbus.Error) {
	switch iface {
	case mprisRoot:
		return p.rootProps(), nil
	case mprisPlayer:
		return p.playerProps(), nil
	}
	return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{"no such interface: " + iface})
}

func (p propMethods) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	props, err := p.props(iface)
	if err != nil {
		return dbus.Variant{}, err
	}
	value, ok := props[name]
	if !ok {
		return dbus.Variant{}, unknownProperty(iface, name)
	}
	return value, nil
}

func (p propMethods) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	return p.props(iface)
}

// Set turns a write into a command. The property itself only changes when
// the player reports the new state through Update.
func (p propMethods) Set(iface, name string, value dbus.Variant) *dbus.Error {
	props, err := p.props(iface)
	if err != nil {
		return err
	}
	if _, ok := props[name]; !ok {
		return unknownProperty(iface, name)
	}
	bad := dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"wrong type or value for " + name})
	if iface == mprisPlayer {
		switch name {
		case "Volume":
			volume, ok := value.Value().(float64)
			if !ok || volume != volume { // NaN
				return bad
			}
			p.m.emit(Command{Kind: CmdSetVolume, Volume: min(max(volume, 0), 1)})
			return nil
		case "Shuffle":
			shuffle, ok := value.Value().(bool)
			if !ok {
				return bad
			}
			p.m.emit(Command{Kind: CmdSetShuffle, Shuffle: shuffle})
			return nil
		case "LoopStatus":
			status, _ := value.Value().(string)
			modes := map[string]core.RepeatMode{"None": core.RepeatOff, "Track": core.RepeatOne, "Playlist": core.RepeatAll}
			mode, ok := modes[status]
			if !ok {
				return bad
			}
			p.m.emit(Command{Kind: CmdSetRepeat, Repeat: mode})
			return nil
		case "Rate":
			// Only normal speed exists; the specification says to ignore the rest.
			if _, ok := value.Value().(float64); !ok {
				return bad
			}
			return nil
		}
	}
	return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{name + " cannot be written"})
}

func unknownProperty(iface, name string) *dbus.Error {
	return dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{"no property " + name + " on " + iface})
}

// mprisIntrospection describes the object for tools such as d-feet and
// busctl. Media controls do not need it, but a bus object without it looks
// broken to anyone who inspects it.
const mprisIntrospection = `<!DOCTYPE node PUBLIC "-//freedesktop//DTD D-BUS Object Introspection 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/introspect.dtd">
<node>
  <interface name="org.freedesktop.DBus.Introspectable">
    <method name="Introspect"><arg name="xml" type="s" direction="out"/></method>
  </interface>
  <interface name="org.freedesktop.DBus.Properties">
    <method name="Get"><arg name="interface" type="s" direction="in"/><arg name="property" type="s" direction="in"/><arg name="value" type="v" direction="out"/></method>
    <method name="GetAll"><arg name="interface" type="s" direction="in"/><arg name="properties" type="a{sv}" direction="out"/></method>
    <method name="Set"><arg name="interface" type="s" direction="in"/><arg name="property" type="s" direction="in"/><arg name="value" type="v" direction="in"/></method>
    <signal name="PropertiesChanged"><arg name="interface" type="s"/><arg name="changed" type="a{sv}"/><arg name="invalidated" type="as"/></signal>
  </interface>
  <interface name="org.mpris.MediaPlayer2">
    <method name="Raise"/>
    <method name="Quit"/>
    <property name="CanQuit" type="b" access="read"/>
    <property name="Fullscreen" type="b" access="read"/>
    <property name="CanSetFullscreen" type="b" access="read"/>
    <property name="CanRaise" type="b" access="read"/>
    <property name="HasTrackList" type="b" access="read"/>
    <property name="Identity" type="s" access="read"/>
    <property name="DesktopEntry" type="s" access="read"/>
    <property name="SupportedUriSchemes" type="as" access="read"/>
    <property name="SupportedMimeTypes" type="as" access="read"/>
  </interface>
  <interface name="org.mpris.MediaPlayer2.Player">
    <method name="Next"/>
    <method name="Previous"/>
    <method name="Pause"/>
    <method name="PlayPause"/>
    <method name="Stop"/>
    <method name="Play"/>
    <method name="Seek"><arg name="Offset" type="x" direction="in"/></method>
    <method name="SetPosition"><arg name="TrackId" type="o" direction="in"/><arg name="Position" type="x" direction="in"/></method>
    <method name="OpenUri"><arg name="Uri" type="s" direction="in"/></method>
    <signal name="Seeked"><arg name="Position" type="x"/></signal>
    <property name="PlaybackStatus" type="s" access="read"/>
    <property name="LoopStatus" type="s" access="readwrite"/>
    <property name="Rate" type="d" access="readwrite"/>
    <property name="Shuffle" type="b" access="readwrite"/>
    <property name="Metadata" type="a{sv}" access="read"/>
    <property name="Volume" type="d" access="readwrite"/>
    <property name="Position" type="x" access="read"><annotation name="org.freedesktop.DBus.Property.EmitsChangedSignal" value="false"/></property>
    <property name="MinimumRate" type="d" access="read"/>
    <property name="MaximumRate" type="d" access="read"/>
    <property name="CanGoNext" type="b" access="read"/>
    <property name="CanGoPrevious" type="b" access="read"/>
    <property name="CanPlay" type="b" access="read"/>
    <property name="CanPause" type="b" access="read"/>
    <property name="CanSeek" type="b" access="read"/>
    <property name="CanControl" type="b" access="read"><annotation name="org.freedesktop.DBus.Property.EmitsChangedSignal" value="false"/></property>
  </interface>
</node>`
