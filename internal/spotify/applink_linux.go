package spotify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/azvyae/flow/internal/core"
)

const (
	// The snap, the deb and the flatpak all use this name.
	mprisSpotify = "org.mpris.MediaPlayer2.spotify"
	mprisPath    = "/org/mpris/MediaPlayer2"
	mprisPlayer  = "org.mpris.MediaPlayer2.Player"
	dbusProps    = "org.freedesktop.DBus.Properties"
	dbusBus      = "org.freedesktop.DBus"
	mprisTimeout = 3 * time.Second
	// mprisSettle is when the position is read a second time after a new
	// track: right at the change the app can still report the old one.
	mprisSettle = time.Second
)

// mprisLink speaks MPRIS, the media player interface of Linux desktops, to
// the Spotify app.
type mprisLink struct {
	conn   *dbus.Conn
	player dbus.BusObject
	log    *slog.Logger
	report func(bool, core.PlaybackState)
	done   chan struct{}
	settle chan string

	// Only the listening goroutine touches these.
	owner string
	props map[string]dbus.Variant
	st    core.PlaybackState
}

func openAppLink(ctx context.Context, address string, log *slog.Logger, report func(bool, core.PlaybackState)) (appLink, error) {
	var conn *dbus.Conn
	var err error
	if address == "" {
		conn, err = dbus.ConnectSessionBus()
	} else {
		conn, err = dbus.Connect(address)
	}
	if err != nil {
		return nil, fmt.Errorf("spotify: session bus: %w", err)
	}
	l := &mprisLink{
		conn: conn, player: conn.Object(mprisSpotify, mprisPath), log: log, report: report,
		done: make(chan struct{}), settle: make(chan string, 1), st: stoppedState(),
	}
	signals := make(chan *dbus.Signal, 256)
	conn.Signal(signals)
	ctx, cancel := context.WithTimeout(ctx, mprisTimeout)
	defer cancel()
	for _, match := range [][]dbus.MatchOption{
		{dbus.WithMatchSender(dbusBus), dbus.WithMatchInterface(dbusBus), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, mprisSpotify)},
		{dbus.WithMatchSender(mprisSpotify), dbus.WithMatchInterface(dbusProps), dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchObjectPath(mprisPath)},
		{dbus.WithMatchSender(mprisSpotify), dbus.WithMatchInterface(mprisPlayer), dbus.WithMatchMember("Seeked"), dbus.WithMatchObjectPath(mprisPath)},
	} {
		if err := conn.AddMatchSignalContext(ctx, match...); err != nil {
			conn.Close()
			return nil, fmt.Errorf("spotify: watch the Spotify app: %w", err)
		}
	}
	var owner string
	_ = conn.BusObject().CallWithContext(ctx, dbusBus+".GetNameOwner", 0, mprisSpotify).Store(&owner)
	go l.listen(owner, signals)
	return l, nil
}

func (l *mprisLink) Close() {
	l.conn.Close() // closes the signal channel, which ends listen
	<-l.done
}

func (l *mprisLink) listen(owner string, signals <-chan *dbus.Signal) {
	defer close(l.done)
	l.setOwner(owner)
	for {
		select {
		case s, ok := <-signals:
			if !ok {
				return
			}
			switch {
			case s.Name == dbusBus+".NameOwnerChanged":
				var name, before, now string
				if dbus.Store(s.Body, &name, &before, &now) == nil && name == mprisSpotify {
					l.setOwner(now)
				}
			case s.Sender != l.owner:
			case s.Name == dbusProps+".PropertiesChanged":
				var iface string
				var changed map[string]dbus.Variant
				var gone []string
				if dbus.Store(s.Body, &iface, &changed, &gone) == nil && iface == mprisPlayer {
					l.merge(changed)
				}
			case s.Name == mprisPlayer+".Seeked":
				if len(s.Body) == 1 {
					l.setPosition(number(s.Body[0]))
					l.report(true, l.st)
				}
			}
		case id := <-l.settle:
			if l.owner != "" && trackID(l.st.Track) == id {
				l.readPosition()
				l.report(true, l.st)
			}
		}
	}
}

func (l *mprisLink) setOwner(owner string) {
	l.owner = owner
	l.props, l.st = map[string]dbus.Variant{}, stoppedState()
	if owner == "" {
		l.report(false, l.st)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), mprisTimeout)
	defer cancel()
	var all map[string]dbus.Variant
	if err := l.player.CallWithContext(ctx, dbusProps+".GetAll", 0, mprisPlayer).Store(&all); err != nil {
		// A starting app can own the name before it answers; it reports its
		// properties by itself when it has them.
		l.log.Debug("spotify: the Spotify app did not answer yet", "error", err)
	}
	l.merge(all)
}

// merge applies changed properties and reports the result.
func (l *mprisLink) merge(changed map[string]dbus.Variant) {
	for name, v := range changed {
		l.props[name] = v
	}
	before, status := trackID(l.st.Track), l.st.Status
	str := func(name string) string { s, _ := l.props[name].Value().(string); return s }
	yes := func(name string) bool { b, _ := l.props[name].Value().(bool); return b }

	st := l.st
	metadata, _ := l.props["Metadata"].Value().(map[string]dbus.Variant)
	st.Track = trackFromMPRIS(metadata)
	st.Volume = 0
	if v, ok := l.props["Volume"].Value().(float64); ok {
		st.Volume = max(0, min(1, v))
	}
	st.Shuffle = yes("Shuffle")
	st.Repeat = map[string]core.RepeatMode{"Track": core.RepeatOne, "Playlist": core.RepeatAll}[str("LoopStatus")]
	if st.Repeat == "" {
		st.Repeat = core.RepeatOff
	}
	st.Status, st.DurationMs = core.StatusStopped, 0
	st.CanNext, st.CanPrevious, st.CanSeek = false, false, false
	if st.Track != nil {
		st.DurationMs = st.Track.DurationMs
		st.CanNext, st.CanPrevious, st.CanSeek = yes("CanGoNext"), yes("CanGoPrevious"), yes("CanSeek")
		switch str("PlaybackStatus") {
		case "Playing":
			st.Status = core.StatusPlaying
		case "Paused":
			st.Status = core.StatusPaused
		}
	}
	l.st = st
	switch now := trackID(st.Track); {
	case now == "":
		l.st.PositionMs, l.st.PositionAt = 0, 0
	case now != before:
		l.readPosition()
		time.AfterFunc(mprisSettle, func() {
			select {
			case l.settle <- now:
			default:
			}
		})
	case st.Status != status:
		l.readPosition()
	}
	l.report(true, l.st)
}

func (l *mprisLink) readPosition() {
	ctx, cancel := context.WithTimeout(context.Background(), mprisTimeout)
	defer cancel()
	var v dbus.Variant
	if err := l.player.CallWithContext(ctx, dbusProps+".Get", 0, mprisPlayer, "Position").Store(&v); err != nil {
		l.log.Debug("spotify: could not read the position", "error", err)
		l.setPosition(0)
		return
	}
	l.setPosition(number(v.Value()))
}

func (l *mprisLink) setPosition(us int64) {
	l.st.PositionMs, l.st.PositionAt = max(0, us/1000), time.Now().UnixMilli()
	if l.st.DurationMs > 0 {
		l.st.PositionMs = min(l.st.PositionMs, l.st.DurationMs)
	}
}

// number reads any integer type: players disagree on which one to send.
func number(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case uint64:
		return int64(n)
	case int32:
		return int64(n)
	case uint32:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}

// trackFromMPRIS reads the metadata of the Spotify app. Names are passed
// through as they are.
func trackFromMPRIS(m map[string]dbus.Variant) *core.Track {
	str := func(key string) string {
		switch v := m[key].Value().(type) {
		case string:
			return v
		case dbus.ObjectPath:
			return string(v)
		}
		return ""
	}
	uri := uriFromMPRIS(str("mpris:trackid"), str("xesam:url"))
	if uri == "" {
		return nil
	}
	t := &core.Track{
		ID: uri, Source: core.SourceSpotify, Title: str("xesam:title"), Artists: []core.ArtistRef{},
		Album: core.AlbumRef{Title: str("xesam:album")}, DurationMs: number(m["mpris:length"].Value()) / 1000,
		TrackNumber: int(number(m["xesam:trackNumber"].Value())), DiscNumber: int(number(m["xesam:discNumber"].Value())),
		// Older apps name a host that no longer serves images.
		ArtworkURL:  strings.Replace(str("mpris:artUrl"), "https://open.spotify.com/image/", "https://i.scdn.co/image/", 1),
		ExternalURL: OpenURL(uri), Playable: true,
	}
	if !strings.HasPrefix(t.ArtworkURL, "https://") {
		t.ArtworkURL = ""
	}
	artists, _ := m["xesam:artist"].Value().([]string)
	for _, name := range artists {
		if name != "" {
			t.Artists = append(t.Artists, core.ArtistRef{Name: name})
		}
	}
	albumArtists, _ := m["xesam:albumArtist"].Value().([]string)
	t.AlbumArtist = strings.Join(albumArtists, ", ")
	return t
}

// uriFromMPRIS makes a Spotify URI of "/com/spotify/track/<id>", of the
// "spotify:track:<id>" older apps send, or of the item's link.
func uriFromMPRIS(id, link string) string {
	if strings.HasPrefix(id, "spotify:") {
		return id
	}
	if rest, ok := strings.CutPrefix(id, "/com/spotify/"); ok {
		return "spotify:" + strings.ReplaceAll(rest, "/", ":")
	}
	if rest, ok := strings.CutPrefix(link, "https://open.spotify.com/"); ok {
		rest, _, _ = strings.Cut(rest, "?")
		if uri := "spotify:" + strings.ReplaceAll(rest, "/", ":"); OpenURL(uri) != "" {
			return uri
		}
	}
	return ""
}

func (l *mprisLink) call(ctx context.Context, method string, args ...any) error {
	ctx, cancel := context.WithTimeout(ctx, mprisTimeout)
	defer cancel()
	// NoAutoStart: only Prepare may start the app.
	err := l.player.CallWithContext(ctx, method, dbus.FlagNoAutoStart, args...).Err
	if err == nil {
		return nil
	}
	var refused dbus.Error
	if errors.As(err, &refused) && (refused.Name == dbusBus+".Error.ServiceUnknown" || refused.Name == dbusBus+".Error.NameHasNoOwner") {
		return ErrAppNotRunning
	}
	return fmt.Errorf("spotify: the Spotify app did not take %s: %w", method[strings.LastIndexByte(method, '.')+1:], err)
}

func (l *mprisLink) set(ctx context.Context, name string, value any) error {
	return l.call(ctx, dbusProps+".Set", mprisPlayer, name, dbus.MakeVariant(value))
}

func (l *mprisLink) Play(ctx context.Context) error     { return l.call(ctx, mprisPlayer+".Play") }
func (l *mprisLink) Pause(ctx context.Context) error    { return l.call(ctx, mprisPlayer+".Pause") }
func (l *mprisLink) Next(ctx context.Context) error     { return l.call(ctx, mprisPlayer+".Next") }
func (l *mprisLink) Previous(ctx context.Context) error { return l.call(ctx, mprisPlayer+".Previous") }

func (l *mprisLink) OpenURI(ctx context.Context, uri string) error {
	return l.call(ctx, mprisPlayer+".OpenUri", uri)
}

func (l *mprisLink) SetVolume(ctx context.Context, volume float64) error {
	return l.set(ctx, "Volume", volume)
}

func (l *mprisLink) SetShuffle(ctx context.Context, on bool) error { return l.set(ctx, "Shuffle", on) }

func (l *mprisLink) SetRepeat(ctx context.Context, mode core.RepeatMode) error {
	return l.set(ctx, "LoopStatus", map[core.RepeatMode]string{core.RepeatOff: "None", core.RepeatOne: "Track", core.RepeatAll: "Playlist"}[mode])
}

// Seek asks for the track ID first: SetPosition is ignored by the app when
// it names another track than the one playing.
func (l *mprisLink) Seek(ctx context.Context, ms int64) error {
	gctx, cancel := context.WithTimeout(ctx, mprisTimeout)
	defer cancel()
	var v dbus.Variant
	if err := l.player.CallWithContext(gctx, dbusProps+".Get", dbus.FlagNoAutoStart, mprisPlayer, "Metadata").Store(&v); err != nil {
		return fmt.Errorf("spotify: the Spotify app did not say what plays: %w", err)
	}
	m, _ := v.Value().(map[string]dbus.Variant)
	var id string
	switch t := m["mpris:trackid"].Value().(type) {
	case string:
		id = t
	case dbus.ObjectPath:
		id = string(t)
	}
	if !dbus.ObjectPath(id).IsValid() {
		return fmt.Errorf("%w: this item has no position to set", ErrUnsupported)
	}
	return l.call(ctx, mprisPlayer+".SetPosition", dbus.ObjectPath(id), ms*1000)
}
