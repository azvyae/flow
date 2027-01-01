package spotify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/azvyae/flow/internal/core"
)

// PremiumState is what Flow knows about the account's subscription.
type PremiumState int

// Premium states. The Web API's Personal tier does not return the user's
// subscription, so the state starts unknown and is settled by the answer to
// the first playback request, which Spotify documents as Premium only.
const (
	PremiumUnknown  PremiumState = iota // not checked yet
	PremiumVerified                     // Spotify accepted a Premium-only request, or reported "premium"
	PremiumMissing                      // Spotify said the account is not Premium
)

// PlayerEvent says what changed. The values are read with State and Queue;
// several changes in quick succession arrive as one event.
type PlayerEvent struct {
	State bool // State() changed
	Queue bool // Queue() changed
}

// Player controls Spotify playback on the Soloist device. Everything goes
// over Soloist's socket except what the socket cannot do: starting an album
// or playlist at a chosen track, starting an artist or Liked Songs, and
// confirming that the account is Premium. Those go through the Web API's
// "Start/Resume Playback", aimed at the Soloist device.
//
// It is safe for concurrent use.
type Player struct {
	soloist *Soloist
	api     *Client
	auth    *authenticator
	log     *slog.Logger
	// activateWait is how long Play waits for Soloist to report itself as
	// the active device before it asks the Web API to play there.
	activateWait time.Duration
	// retryWait is how long a refused start may still turn out to have worked
	// before it is asked for again. It grows with every try.
	retryWait time.Duration
	// onPremium is called, without locks held, when what is known about the
	// account's subscription changes.
	onPremium func()

	mu        sync.Mutex
	connected bool
	loggedIn  bool
	active    bool
	have      bool // a playback_state snapshot has arrived
	st        PlaybackStateEvent
	queue     QueueChangedEvent
	premium   PremiumState
	run       int // the Soloist process last reported, 0 = none
	syncing   bool
	waiters   []chan struct{} // closed when the device becomes active

	feed *feed
}

func newPlayer(soloist *Soloist, api *Client, auth *authenticator, log *slog.Logger) *Player {
	p := &Player{
		soloist:      soloist,
		api:          api,
		auth:         auth,
		log:          log,
		activateWait: 5 * time.Second,
		retryWait:    700 * time.Millisecond,
		feed:         newFeed(),
	}
	soloist.onEvent(p.handle)
	soloist.onStatus(p.processChanged)
	return p
}

// Events returns the channel of change notifications. There is one channel
// and it is meant for one reader (the player coordinator). It is closed by
// Close.
func (p *Player) Events() <-chan PlayerEvent { return p.feed.events }

// Close stops the notifications. It does not stop Soloist.
func (p *Player) Close() { p.feed.close() }

// changedLocked records a change; the caller holds p.mu.
func (p *Player) changedLocked(state, queue bool) { p.feed.changed(state, queue) }

// handle applies one Soloist event. It runs on the socket's reader
// goroutine, so it only updates memory and never waits.
func (p *Player) handle(ev Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch e := ev.(type) {
	case ConnectionEvent:
		p.connected = e.Connected
		if !e.Connected {
			p.resetLocked()
		}
	case AuthStateEvent:
		was := p.loggedIn
		p.loggedIn = e.LoggedIn
		p.setActiveLocked(e.IsActive)
		if !e.LoggedIn {
			p.resetLocked()
		} else if !was {
			p.changedLocked(true, false)
			// A new session: fetch the snapshot and the queue. Soloist sends
			// the snapshot by itself on connect, but not the queue, and the
			// reference does not say either follows a login.
			if !p.syncing {
				p.syncing = true
				go p.sync()
			}
		}
	case PlaybackStateEvent:
		trackChanged := p.st.Item.URI != e.Item.URI
		p.st = e
		p.have = true
		p.setActiveLocked(e.IsActive)
		p.changedLocked(true, trackChanged)
	case TrackChangedEvent:
		if p.st.Item.URI != e.Item.URI {
			// Quality and position belong to the track that just ended. The
			// snapshot Soloist sends on every track change brings the new
			// ones; until then they are unknown, not carried over.
			p.st.AudioQuality = AudioQuality{}
			p.st.Position = Position{}
		}
		p.st.Item = e.Item
		p.changedLocked(true, true)
	case PlaybackChangedEvent:
		p.st.Status = e.Status
		p.changedLocked(true, false)
	case VolumeChangedEvent:
		p.st.Volume = e.Volume
		p.changedLocked(true, false)
	case DeviceChangedEvent:
		p.setActiveLocked(e.IsActive)
		p.changedLocked(true, false)
	case ContextChangedEvent:
		p.st.Context = e.Context
		p.changedLocked(true, false)
	case OptionsChangedEvent:
		p.st.Options = e.Options
		p.changedLocked(true, false)
	case PositionSyncEvent:
		p.st.Position = e.Position
		p.changedLocked(true, false)
	case QueueChangedEvent:
		p.queue = e
		p.changedLocked(false, true)
	}
}

// processChanged reports that Soloist started or ended. The socket closes a
// moment before the process is known to be gone, so its event is not enough.
func (p *Player) processChanged() {
	run := p.soloist.Status().run()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run != run {
		p.run = run
		p.changedLocked(true, false)
	}
}

func (p *Player) setActiveLocked(active bool) {
	p.active = active
	p.st.IsActive = active
	if active {
		for _, w := range p.waiters {
			close(w)
		}
		p.waiters = nil
	}
}

// resetLocked forgets what was playing: the session or the connection is
// gone, and nothing from Spotify is kept beyond that.
func (p *Player) resetLocked() {
	had := p.have || len(p.queue.Previous) > 0 || len(p.queue.Upcoming) > 0 || p.loggedIn
	p.loggedIn = false
	p.active = false
	p.have = false
	p.st = PlaybackStateEvent{}
	p.queue = QueueChangedEvent{}
	if had {
		p.changedLocked(true, true)
	}
}

// sync asks Soloist for the snapshot and the queue after a login. The
// answers are applied by handle like any other event.
func (p *Player) sync() {
	defer func() {
		p.mu.Lock()
		p.syncing = false
		p.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := p.soloist.PlaybackState(ctx); err != nil {
		p.log.Debug("spotify: could not read the playback state after login", "error", err)
		return
	}
	if _, err := p.soloist.Queue(ctx, 0); err != nil {
		p.log.Debug("spotify: could not read the queue after login", "error", err)
	}
}

// SetProduct tells the player what the Web API said about the account's
// subscription, when it says anything ("premium", "free", "open"). An empty
// value changes nothing.
func (p *Player) SetProduct(product string) {
	switch product {
	case "":
	case "premium":
		p.setPremium(PremiumVerified)
	default:
		p.setPremium(PremiumMissing)
	}
}

func (p *Player) setPremium(state PremiumState) {
	p.mu.Lock()
	changed := p.premium != state
	p.premium = state
	fn := p.onPremium
	p.mu.Unlock()
	if changed && fn != nil {
		fn()
	}
}

// Premium reports what is known about the account's subscription.
func (p *Player) Premium() PremiumState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.premium
}

// forgetAccount is called on sign-out: what was learned about one account
// must not carry over to the next.
func (p *Player) forgetAccount() { p.setPremium(PremiumUnknown) }

// ready reports why a playback command cannot be sent right now.
func (p *Player) ready() error {
	p.mu.Lock()
	connected, loggedIn, premium := p.connected, p.loggedIn, p.premium
	p.mu.Unlock()
	switch {
	case premium == PremiumMissing:
		return ErrPremiumRequired
	case !connected:
		if st := p.soloist.Status(); st.Err != nil {
			return fmt.Errorf("%w: %w", ErrSoloistNotRunning, st.Err)
		}
		return ErrSoloistNotRunning
	case !loggedIn:
		return ErrDeviceNotLoggedIn
	}
	return nil
}

// ensureActive makes Soloist the active Connect device and waits, briefly,
// until Soloist reports that it is.
func (p *Player) ensureActive(ctx context.Context) error {
	p.mu.Lock()
	if p.active {
		p.mu.Unlock()
		return nil
	}
	w := make(chan struct{})
	p.waiters = append(p.waiters, w)
	p.mu.Unlock()

	if err := p.soloist.Activate(ctx); err != nil {
		return err
	}
	t := time.NewTimer(p.activateWait)
	defer t.Stop()
	select {
	case <-w:
	case <-t.C:
		// Not confirmed in time. The next step will show whether it worked.
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

// Play starts playback on the Soloist device.
//
// uri is what to play: a track, album, playlist or artist URI, or
// LikedSongsURI. startTrackURI optionally names the track to start at
// inside an album, a playlist or Liked Songs. With both empty, Play resumes.
//
// The account must be Premium: ErrPremiumRequired (or ErrPlaybackRefused
// when Spotify does not give the reason) is returned otherwise, and nothing
// is played.
func (p *Player) Play(ctx context.Context, uri, startTrackURI string) error {
	if uri == "" && startTrackURI == "" {
		return p.Resume(ctx)
	}
	if uri == "" {
		uri, startTrackURI = startTrackURI, ""
	}
	if err := p.ready(); err != nil {
		return err
	}
	req, kind, err := playRequest(ctx, p.api, uri, startTrackURI)
	if err != nil {
		return err
	}
	// The socket's "play" has no start position and does not list artists.
	socketCan := startTrackURI == "" && kind != "" && kind != KindArtist

	// Once Spotify has confirmed Premium for this sign-in, whatever the
	// socket can start is started over the socket. Until then the Web API
	// starts it, because its answer is that confirmation.
	if socketCan && p.Premium() == PremiumVerified {
		if err := p.ensureActive(ctx); err != nil {
			return err
		}
		return p.soloist.Play(ctx, uri)
	}
	return p.startViaAPI(ctx, req)
}

// playRequest turns what the interface asked for into a Web API request. The
// kind is "" for Liked Songs.
func playRequest(ctx context.Context, api *Client, uri, startTrackURI string) (PlaybackRequest, URIKind, error) {
	var req PlaybackRequest
	if startTrackURI != "" {
		if kind, _, err := ParseURI(startTrackURI); err != nil || (kind != KindTrack && kind != KindEpisode) {
			return req, "", fmt.Errorf("%w: the start must be a track: %q", ErrInvalidURI, startTrackURI)
		}
	}
	if uri == LikedSongsURI {
		if api == nil {
			return req, "", ErrNotLoggedIn
		}
		// Liked Songs has no context URI in Spotify's public interfaces, so
		// it is played as a list of its tracks.
		uris, err := api.likedURIs(ctx, startTrackURI, maxLikedPlayback)
		req.URIs = uris
		return req, "", err
	}
	kind, _, err := ParseURI(uri)
	if err != nil {
		return req, "", err
	}
	switch kind {
	case KindTrack, KindEpisode:
		req.URIs = []string{uri}
	case KindAlbum, KindPlaylist:
		req.ContextURI, req.OffsetURI = uri, startTrackURI
	case KindArtist:
		// The Web API takes an artist as a context but documents the start
		// offset for albums and playlists only.
		if startTrackURI != "" {
			return req, kind, fmt.Errorf("%w: an artist cannot be started at a chosen track", ErrUnsupported)
		}
		req.ContextURI = uri
	default:
		return req, kind, fmt.Errorf("%w: cannot play %q", ErrUnsupported, uri)
	}
	return req, kind, nil
}

// playableTracks is the part of an explicit list that a request can carry.
func playableTracks(uris []string, startIndex int) ([]string, error) {
	if startIndex < 0 || startIndex >= len(uris) {
		startIndex = 0
	}
	list := make([]string, 0, min(len(uris), maxLikedPlayback))
	for _, u := range uris[startIndex:] {
		if kind, _, err := ParseURI(u); err != nil || kind != KindTrack {
			continue
		}
		if list = append(list, u); len(list) == maxLikedPlayback {
			break
		}
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: no playable track in the list", ErrInvalidURI)
	}
	return list, nil
}

// PlayTracks plays an explicit list of track URIs, starting at startIndex
// (for example the tracks of a search result). At most 100 are sent.
func (p *Player) PlayTracks(ctx context.Context, uris []string, startIndex int) error {
	if err := p.ready(); err != nil {
		return err
	}
	list, err := playableTracks(uris, startIndex)
	if err != nil {
		return err
	}
	return p.startViaAPI(ctx, PlaybackRequest{URIs: list})
}

func (p *Player) startViaAPI(ctx context.Context, req PlaybackRequest) error {
	if p.api == nil {
		return ErrNotLoggedIn
	}
	// This also loads and renews the token, so the scope check below sees
	// what Spotify actually granted.
	if _, err := p.auth.accessToken(ctx); err != nil {
		return err
	}
	if !p.auth.hasScope(scopeModifyPlayback) {
		return fmt.Errorf("%w: the current sign-in may not control playback", ErrReauthRequired)
	}
	if err := p.ensureActive(ctx); err != nil {
		return err
	}
	err := p.api.StartPlayback(ctx, req)
	// Right after another device had the playback, Spotify's servers may not
	// have seen the activation yet, or answer with a gateway error although
	// the music starts. Look first, then ask again: starting the same thing
	// twice does no harm.
	for try := 1; try <= startRetries && passing(err); try++ {
		p.log.Debug("spotify: playback did not start at once", "try", try, "error", logReason(err))
		if p.waitPlaying(ctx, req, time.Duration(try)*p.retryWait) {
			return nil
		}
		if ctx.Err() != nil {
			break
		}
		if aerr := p.soloist.Activate(ctx); aerr != nil {
			return aerr
		}
		err = p.api.StartPlayback(ctx, req)
	}
	if passing(err) && p.waitPlaying(ctx, req, p.retryWait) {
		return nil
	}
	switch {
	case err == nil:
		p.setPremium(PremiumVerified)
	case errors.Is(err, ErrPremiumRequired):
		p.setPremium(PremiumMissing)
	}
	return err
}

// startRetries is how often a start is asked for again.
const startRetries = 3

// passing reports whether an answer is about the moment, not the request.
func passing(err error) bool {
	var api *APIError
	return errors.Is(err, ErrNoActiveDevice) || errors.As(err, &api) && api.Status >= 500
}

// waitPlaying waits until Soloist plays what was asked for, at most d.
func (p *Player) waitPlaying(ctx context.Context, req PlaybackRequest, d time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	tick := time.NewTicker(max(d/10, time.Millisecond))
	defer tick.Stop()
	for !p.plays(req) {
		select {
		case <-tick.C:
		case <-ctx.Done():
			return p.plays(req)
		}
	}
	return true
}

func (p *Player) plays(req PlaybackRequest) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.active || !p.have || p.st.Status != soloistPlaying {
		return false
	}
	want := req.OffsetURI
	if len(req.URIs) > 0 {
		want = req.URIs[0]
	}
	return (want == "" || want == p.st.Item.URI) && (req.ContextURI == "" || req.ContextURI == p.st.Context.URI)
}

// Resume continues playback. Another device may have taken over meanwhile, so
// Soloist is made the active one first.
func (p *Player) Resume(ctx context.Context) error {
	if err := p.ready(); err != nil {
		return err
	}
	if err := p.ensureActive(ctx); err != nil {
		return err
	}
	return p.soloist.Play(ctx, "")
}

// Pause pauses playback. It works for every account: another Spotify app can
// start music on the device, and Flow must be able to silence it.
func (p *Player) Pause(ctx context.Context) error {
	if err := p.ready(); err != nil && !errors.Is(err, ErrPremiumRequired) {
		return err
	}
	err := p.soloist.Pause(ctx)
	var refused *CommandError
	if errors.As(err, &refused) {
		// Paused from the phone a moment ago: what was asked for is so.
		p.mu.Lock()
		quiet := !p.active || p.st.Status != soloistPlaying && p.st.Status != soloistBuffering
		p.mu.Unlock()
		if quiet {
			return nil
		}
	}
	return err
}

// Release pauses playback and gives up the device, so that Spotify does not
// wait for a player that is about to fall silent. Resume takes it up again.
func (p *Player) Release(ctx context.Context) error { return p.soloist.Release(ctx) }

// Next skips to the next track.
func (p *Player) Next(ctx context.Context) error {
	if err := p.ready(); err != nil {
		return err
	}
	return p.soloist.SkipNext(ctx)
}

// Previous goes to the previous track, or restarts the current one.
func (p *Player) Previous(ctx context.Context) error {
	if err := p.ready(); err != nil {
		return err
	}
	return p.soloist.SkipPrev(ctx)
}

// Seek moves to a position in the current track.
func (p *Player) Seek(ctx context.Context, positionMs int64) error {
	if err := p.ready(); err != nil {
		return err
	}
	return p.soloist.Seek(ctx, positionMs)
}

// SetVolume sets the volume, 0 to 1.
func (p *Player) SetVolume(ctx context.Context, volume float64) error {
	if math.IsNaN(volume) {
		volume = 0
	}
	// Volume needs no Premium check and, with volume passthrough, no login.
	return p.soloist.SetVolume(ctx, int(math.Round(math.Max(0, math.Min(1, volume))*100)))
}

// SetShuffle turns shuffle on or off.
func (p *Player) SetShuffle(ctx context.Context, on bool) error {
	if err := p.ready(); err != nil {
		return err
	}
	return p.soloist.SetShuffle(ctx, on)
}

// SetRepeat sets the repeat mode with the two commands and in the order
// the WebSocket reference gives for each mode.
func (p *Player) SetRepeat(ctx context.Context, mode core.RepeatMode) error {
	if err := p.ready(); err != nil {
		return err
	}
	switch mode {
	case core.RepeatOff:
		if err := p.soloist.SetRepeatTrack(ctx, false); err != nil {
			return err
		}
		return p.soloist.SetRepeatContext(ctx, false)
	case core.RepeatAll:
		if err := p.soloist.SetRepeatTrack(ctx, false); err != nil {
			return err
		}
		return p.soloist.SetRepeatContext(ctx, true)
	case core.RepeatOne:
		if err := p.soloist.SetRepeatContext(ctx, false); err != nil {
			return err
		}
		return p.soloist.SetRepeatTrack(ctx, true)
	}
	return fmt.Errorf("spotify: unknown repeat mode %q", mode)
}

// AddToQueue adds one track to the queue. Soloist accepts tracks only.
func (p *Player) AddToQueue(ctx context.Context, trackURI string) error {
	if kind, _, err := ParseURI(trackURI); err != nil || kind != KindTrack {
		return fmt.Errorf("%w: only tracks can be queued: %q", ErrInvalidURI, trackURI)
	}
	if err := p.ready(); err != nil {
		return err
	}
	return p.soloist.AddToQueue(ctx, trackURI)
}

// RefreshQueue asks Soloist for its whole queue (broadcasts carry ten
// entries each way) and returns it.
func (p *Player) RefreshQueue(ctx context.Context) (core.Queue, error) {
	if err := p.ready(); err != nil {
		return p.Queue(), err
	}
	if _, err := p.soloist.Queue(ctx, 0); err != nil {
		return p.Queue(), err
	}
	return p.Queue(), nil
}

// coverOrder is the preference among Soloist's named cover sizes. The
// reference names the sizes but not their pixels; the largest is taken to
// be the one nearest the 640 px Flow shows.
var coverOrder = []string{"xlarge", "large", "default", "small"}

func pickCover(covers []Cover) string {
	for _, size := range coverOrder {
		for _, c := range covers {
			if c.Size == size && c.URL != "" {
				return c.URL
			}
		}
	}
	for _, c := range covers {
		if c.URL != "" {
			return c.URL
		}
	}
	return ""
}

// trackFromEntity maps a Soloist item to a core.Track, or nil when there is
// no item. Names are passed through exactly as Soloist reports them.
func trackFromEntity(e Entity) *core.Track {
	if e.URI == "" {
		return nil
	}
	d := e.Decorations
	t := &core.Track{
		ID:          e.URI,
		Source:      core.SourceSpotify,
		Title:       d.Identity.Name,
		Artists:     make([]core.ArtistRef, 0, len(d.Creators)),
		DurationMs:  int64(math.Round(d.Playback.DurationMs)),
		ArtworkURL:  pickCover(d.VisualIdentity.Cover),
		ExternalURL: OpenURL(e.URI),
		Playable:    true,
	}
	for _, c := range d.Creators {
		t.Artists = append(t.Artists, core.ArtistRef{ID: c.Entity.URI, Name: c.Entity.Decorations.Identity.Name})
	}
	if d.Parent != nil {
		// The album of a track, or the show of an episode.
		t.Album = core.AlbumRef{ID: d.Parent.Entity.URI, Title: d.Parent.Entity.Decorations.Identity.Name}
		if t.ArtworkURL == "" {
			t.ArtworkURL = pickCover(d.Parent.Entity.Decorations.VisualIdentity.Cover)
		}
	}
	for _, r := range d.Playback.ContentRatings {
		if r == "explicit" {
			t.Explicit = true
		}
	}
	return t
}

// formatFromQuality maps Soloist's audio_quality to a core.AudioFormat, or
// nil when Soloist does not know the quality. Sample rate and channels are
// not reported by Soloist and stay 0 (unknown).
func formatFromQuality(q AudioQuality) *core.AudioFormat {
	switch q.Tier {
	case "low", "normal", "high", "very_high", "lossless":
	default:
		return nil
	}
	f := &core.AudioFormat{Codec: "spotify", Tier: q.Tier, Lossless: q.Tier == "lossless"}
	if f.Lossless && q.SourceBitDepth != nil {
		f.BitDepth = *q.SourceBitDepth
	}
	return f
}

func qualityWord(f *core.AudioFormat) string {
	switch {
	case f == nil:
		return ""
	case f.Lossless && f.BitDepth > 16:
		return "hires"
	case f.Lossless:
		return "lossless"
	}
	return "lossy"
}

func repeatMode(s string) core.RepeatMode {
	switch s {
	case "context":
		return core.RepeatAll
	case "track":
		return core.RepeatOne
	}
	return core.RepeatOff
}

// State returns what is playing on the Soloist device.
//
// SignalPath carries only what Soloist knows: the source format and the
// one-word quality. Device, output format and the bit-perfect verdict are
// for the player coordinator to fill in. Muted is always false: Soloist has
// no mute, only volume.
func (p *Player) State() core.PlaybackState {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := core.PlaybackState{
		Source: core.SourceSpotify,
		Status: core.StatusStopped,
		Repeat: core.RepeatOff,
		SignalPath: core.SignalPath{
			Reasons: []string{},
		},
	}
	if !p.have {
		return out
	}
	st := p.st
	out.Volume = float64(st.Volume) / 100
	out.Shuffle = st.Options.Shuffle
	out.Repeat = repeatMode(st.Options.Repeat)
	out.Track = trackFromEntity(st.Item)
	if out.Track == nil {
		return out
	}
	switch st.Status {
	case soloistPlaying:
		out.Status = core.StatusPlaying
		if st.Position.Speed == 0 {
			// "Playing" with a position that does not advance: the
			// interface must not extrapolate, which is what buffering means.
			out.Status = core.StatusBuffering
		}
	case soloistPaused:
		out.Status = core.StatusPaused
	case soloistBuffering:
		out.Status = core.StatusBuffering
	}
	out.PositionMs = int64(math.Round(st.Position.PositionMs))
	out.PositionAt = int64(math.Round(st.Position.TimestampMs))
	out.DurationMs = out.Track.DurationMs
	_, out.CanNext = st.AvailableActions[ActionSkipNext]
	_, out.CanPrevious = st.AvailableActions[ActionSkipPrev]
	_, out.CanSeek = st.AvailableActions[ActionSeek]
	if f := formatFromQuality(st.AudioQuality); f != nil {
		// The quality of a Spotify track is known only while it plays.
		track := *f
		out.Track.Format = &track
		out.SignalPath.Source = f
		out.SignalPath.Quality = qualityWord(f)
	}
	return out
}

// PlayerDetail is what State does not have room for.
type PlayerDetail struct {
	Connected      bool            // the socket to Soloist is open
	DeviceLoggedIn bool            // Soloist has a Spotify Connect session
	DeviceActive   bool            // Soloist is the account's active device
	Context        Entity          // album, playlist or other context being played
	Actions        map[string]bool // available_actions, by the names in the Action constants
	Premium        PremiumState
	Run            int   // number of the Soloist process that is alive, 0 = none
	Err            error // why Soloist is not running, when it should be
	// ComingBack is true while Soloist is wanted and being started again.
	ComingBack bool
}

// Detail returns the rest of the player's picture.
func (p *Player) Detail() PlayerDetail {
	soloist := p.soloist.Status()
	p.mu.Lock()
	defer p.mu.Unlock()
	d := PlayerDetail{
		Connected:      p.connected,
		DeviceLoggedIn: p.loggedIn,
		DeviceActive:   p.active,
		Context:        p.st.Context,
		Actions:        make(map[string]bool, len(p.st.AvailableActions)),
		Premium:        p.premium,
		Run:            soloist.run(),
		Err:            soloist.Err,
		ComingBack:     soloist.Wanted,
	}
	for name := range p.st.AvailableActions {
		d.Actions[name] = true
	}
	return d
}

// Queue returns Soloist's queue as last reported. Previous runs from the
// oldest to the most recently played, Upcoming from the next onward, so the
// three parts read top to bottom in play order. It is never editable: the
// only queue operation Soloist offers is AddToQueue.
func (p *Player) Queue() core.Queue {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := core.Queue{
		Source:   core.SourceSpotify,
		Previous: make([]core.QueueItem, 0, len(p.queue.Previous)),
		Upcoming: make([]core.QueueItem, 0, len(p.queue.Upcoming)),
		Editable: false,
	}
	seen := make(map[string]int)
	// Soloist uses the item URI as uid when it has no stable one, so the
	// same track twice would give two entries the same uid. Lists in the
	// interface need unique keys.
	uid := func(e QueueEntry) string {
		id := e.UID
		if id == "" {
			id = e.Item.URI
		}
		seen[id]++
		if n := seen[id]; n > 1 {
			return fmt.Sprintf("%s#%d", id, n)
		}
		return id
	}
	// Soloist lists previous entries newest first.
	for i := len(p.queue.Previous) - 1; i >= 0; i-- {
		e := p.queue.Previous[i]
		if t := trackFromEntity(e.Item); t != nil {
			out.Previous = append(out.Previous, core.QueueItem{UID: uid(e), Track: *t})
		}
	}
	if p.have {
		if t := trackFromEntity(p.st.Item); t != nil {
			out.Current = &core.QueueItem{UID: uid(QueueEntry{UID: "current:" + p.st.Item.URI}), Track: *t}
		}
	}
	for _, e := range p.queue.Upcoming {
		if t := trackFromEntity(e.Item); t != nil {
			out.Upcoming = append(out.Upcoming, core.QueueItem{UID: uid(e), Track: *t})
		}
	}
	return out
}
