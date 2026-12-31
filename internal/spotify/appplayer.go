package spotify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/azvyae/flow/internal/core"
)

// The two programs that can play Spotify for Flow (core.Settings.SpotifyPlayer).
const (
	PlayerApp     = "app"
	PlayerSoloist = "soloist"
)

// appLink is a direct line to the Spotify app on this computer, on systems
// that have one (MPRIS on Linux). It reports every change by itself, so
// nothing has to be asked for.
type appLink interface {
	Play(ctx context.Context) error
	Pause(ctx context.Context) error
	Next(ctx context.Context) error
	Previous(ctx context.Context) error
	Seek(ctx context.Context, ms int64) error
	SetVolume(ctx context.Context, volume float64) error
	SetShuffle(ctx context.Context, on bool) error
	SetRepeat(ctx context.Context, mode core.RepeatMode) error
	OpenURI(ctx context.Context, uri string) error
	Close()
}

// appHost finds and starts the Spotify app on this system.
type appHost interface {
	found() bool
	running() bool
	// start opens the app, in the background as far as the system allows.
	start() error
}

// appTiming holds the app player's waits. Tests shorten them.
type appTiming struct {
	afterCommand []time.Duration // reads after a command: Spotify's servers need a moment to notice
	playing      time.Duration   // longest gap between two reads while playing
	paused       time.Duration   // and while nothing plays
	trackEnd     time.Duration   // how long after the expected end of a track to look
	queue        time.Duration   // how long a new track settles before the queue is read
	volume       time.Duration   // shortest gap between two volume requests
	launch       time.Duration   // how long the app may take to come up
	device       []time.Duration // waits between looks at the device list after a start
	confirm      time.Duration   // how long a just started app may take to act on OpenUri
	request      time.Duration   // longest Web API call when there is another way to play
	fresh        time.Duration   // how long the answer about the installed app is good
}

var defaultAppTiming = appTiming{
	afterCommand: []time.Duration{500 * time.Millisecond, 2 * time.Second},
	playing:      5 * time.Second,
	paused:       30 * time.Second,
	trackEnd:     700 * time.Millisecond,
	queue:        time.Second,
	volume:       300 * time.Millisecond,
	launch:       25 * time.Second,
	device:       []time.Duration{time.Second, time.Second, 2 * time.Second, 3 * time.Second, 4 * time.Second},
	confirm:      3 * time.Second,
	request:      6 * time.Second,
	fresh:        5 * time.Second,
}

// next is how long after a read of the playback state the next one is due.
func (t appTiming) next(st core.PlaybackState) time.Duration {
	if st.Status != core.StatusPlaying {
		return t.paused
	}
	if st.DurationMs > 0 {
		left := time.Duration(max(0, st.DurationMs-st.PositionMs))*time.Millisecond + t.trackEnd
		return min(left, t.playing)
	}
	return t.playing
}

// AppPlayer controls the user's own Spotify app on this computer. Sound
// quality and downloads are chosen there; Flow only presses its buttons.
//
// Where the system has a direct line to the app (MPRIS on Linux), that line
// carries the state and every command it can, and the Web API only starts
// what it cannot. Elsewhere everything goes through the Web API, aimed at
// this computer. The Web API sends no events, so the state is read after
// commands and at slow intervals, and only while Flow shows this player.
//
// It is safe for concurrent use.
type AppPlayer struct {
	api        *Client
	auth       *authenticator
	log        *slog.Logger
	host       appHost
	bus        string // address of the session bus, "" = the user's
	hostname   string
	timing     appTiming
	premium    func() PremiumState
	setPremium func(PremiumState)
	onStatus   func() // called without locks held when found or running changes

	feed *feed
	wake chan struct{}

	mu         sync.Mutex
	epoch      int // bumped when the player is turned on or off
	stop       context.CancelFunc
	ended      chan struct{} // closed when the loop of the current epoch is over
	linked     chan struct{} // closed when it is known whether there is a link
	link       appLink
	inUse      bool
	found      bool
	running    bool
	lookedAt   time.Time
	startedAt  time.Time
	strict     bool // the app is coming up: another computer may be listed before this one
	run        int
	launching  chan struct{}
	launchErr  error
	st         core.PlaybackState
	rich       *core.Track // the playing track as the Web API describes it
	here       bool        // what st describes plays on this computer
	upcoming   []core.Track
	device     string
	commands   int // bumped by every command, so an older read is dropped
	reads      []time.Time
	readQueue  time.Time
	volume     *float64
	sendVolume time.Time
	silencedAt time.Time
	news       chan struct{} // closed and replaced on every change
}

func newAppPlayer(api *Client, auth *authenticator, log *slog.Logger) *AppPlayer {
	name, _ := os.Hostname()
	return &AppPlayer{
		api: api, auth: auth, log: log, host: newAppHost(), hostname: name, timing: defaultAppTiming,
		premium: func() PremiumState { return PremiumUnknown }, setPremium: func(PremiumState) {}, onStatus: func() {},
		feed: newFeed(), wake: make(chan struct{}, 1), news: make(chan struct{}),
		st: stoppedState(),
	}
}

func stoppedState() core.PlaybackState {
	return core.PlaybackState{Source: core.SourceSpotify, Status: core.StatusStopped, Repeat: core.RepeatOff}
}

// Events returns the channel of change notifications, for one reader. It is
// closed by Close.
func (p *AppPlayer) Events() <-chan PlayerEvent { return p.feed.events }

// Close lets go of the Spotify app. It keeps running and playing.
func (p *AppPlayer) Close() {
	p.setActive(false)
	p.feed.close()
}

// setActive turns the player on or off. Off, it holds no connection, reads
// nothing and forgets what was playing.
func (p *AppPlayer) setActive(on bool) {
	p.mu.Lock()
	if on == (p.stop != nil) {
		p.mu.Unlock()
		return
	}
	p.epoch++
	if !on {
		stop, ended := p.stop, p.ended
		p.stop, p.link, p.inUse = nil, nil, false
		p.goneLocked()
		p.mu.Unlock()
		stop()
		<-ended
		p.onStatus()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.stop, p.ended, p.linked = cancel, make(chan struct{}), make(chan struct{})
	epoch, ended, linked := p.epoch, p.ended, p.linked
	p.mu.Unlock()
	go p.loop(ctx, epoch, linked, ended)
}

// changedLocked tells the reader and everyone who waits for something.
func (p *AppPlayer) changedLocked(state, queue bool) {
	close(p.news)
	p.news = make(chan struct{})
	p.feed.changed(state, queue)
}

func (p *AppPlayer) poke() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// goneLocked forgets everything about an app that is no longer there.
func (p *AppPlayer) goneLocked() {
	had := p.running || p.st.Track != nil
	p.running, p.here, p.device, p.rich, p.upcoming = false, false, "", nil, nil
	p.st = stoppedState()
	p.reads, p.readQueue, p.volume = nil, time.Time{}, nil
	if had {
		p.changedLocked(true, true)
	}
}

// setRunningLocked notes whether the app runs and reports a change.
func (p *AppPlayer) setRunningLocked(running bool) bool {
	if p.running == running {
		return false
	}
	if !running {
		p.goneLocked()
		return true
	}
	p.running, p.found = true, true
	p.run++
	p.changedLocked(true, true)
	return true
}

// loop owns the link and does whatever is due. With nothing due it sleeps.
func (p *AppPlayer) loop(ctx context.Context, epoch int, linked, ended chan struct{}) {
	defer close(ended)
	link, err := openAppLink(ctx, p.bus, p.log, func(running bool, st core.PlaybackState) { p.fromLink(epoch, running, st) })
	if err != nil {
		p.log.Info("spotify: no direct line to the Spotify app, using the Web API", "error", err)
	}
	if link != nil {
		defer link.Close()
	}
	p.mu.Lock()
	if p.epoch == epoch {
		p.link = link
	}
	p.mu.Unlock()
	close(linked)
	if link == nil {
		p.look()
	}
	p.onStatus()

	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		p.mu.Lock()
		var state time.Time
		if len(p.reads) > 0 && p.inUse && p.link == nil {
			state = p.reads[0]
		}
		queue, volume := p.readQueue, p.sendVolume
		if !p.inUse {
			queue = time.Time{}
		}
		if p.volume == nil {
			volume = time.Time{}
		}
		p.mu.Unlock()
		wait, due := time.Hour, false
		now := time.Now()
		for _, at := range []time.Time{state, queue, volume} {
			if !at.IsZero() {
				wait, due = min(wait, max(0, at.Sub(now))), true
			}
		}
		var tick <-chan time.Time
		if due {
			timer.Reset(wait)
			tick = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
			continue
		case <-tick:
		}
		now = time.Now()
		ready := func(at time.Time) bool { return !at.IsZero() && !at.After(now) }
		if ready(volume) {
			p.flushVolume(ctx)
		}
		if ready(state) {
			p.readState(ctx)
		}
		if ready(queue) {
			p.readUpcoming(ctx)
		}
	}
}

// fromLink takes the app's own report. It runs on the link's goroutine.
func (p *AppPlayer) fromLink(epoch int, running bool, st core.PlaybackState) {
	p.mu.Lock()
	if p.epoch != epoch {
		p.mu.Unlock()
		return
	}
	turned := p.setRunningLocked(running)
	if running {
		next := trackID(p.st.Track) != trackID(st.Track)
		p.st = st
		p.here = st.Track != nil
		if next {
			p.newTrackLocked()
		}
		p.changedLocked(true, next)
	}
	p.mu.Unlock()
	if turned {
		p.onStatus()
	}
}

func trackID(t *core.Track) string {
	if t == nil {
		return ""
	}
	return t.ID
}

// newTrackLocked plans a look at the queue, which moved with the track.
func (p *AppPlayer) newTrackLocked() {
	if len(p.upcoming) > 0 && p.upcoming[0].ID == trackID(p.st.Track) {
		p.upcoming = p.upcoming[1:]
	}
	p.readQueue = time.Now().Add(p.timing.queue)
	p.poke()
}

// SetInUse tells the player whether Flow shows and controls it. Otherwise it
// asks Spotify's servers for nothing.
func (p *AppPlayer) SetInUse(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.inUse == on || p.stop == nil {
		return
	}
	p.inUse = on
	p.commands++
	p.reads, p.readQueue = nil, time.Time{}
	if on {
		p.reads, p.readQueue = []time.Time{time.Now()}, time.Now().Add(p.timing.queue)
	}
	p.poke()
}

// commanded plans the reads that show what a command did.
func (p *AppPlayer) commanded(change func(*core.PlaybackState)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.commands++
	if change != nil {
		change(&p.st)
		p.changedLocked(true, false)
	}
	p.reads = p.reads[:0]
	for _, d := range p.timing.afterCommand {
		p.reads = append(p.reads, time.Now().Add(d))
	}
	p.poke()
}

// look asks the system whether the app is installed and running.
func (p *AppPlayer) look() {
	found, running := p.host.found(), p.host.running()
	p.mu.Lock()
	changed := p.found != (found || running)
	p.found, p.lookedAt = found || running, time.Now()
	if p.link == nil && p.setRunningLocked(running) {
		changed = true
	}
	p.mu.Unlock()
	if changed {
		p.onStatus()
	}
}

// presence says whether the app is installed and running. It looks again
// only when someone asks and the last answer is old.
func (p *AppPlayer) presence() (found, running bool) {
	p.mu.Lock()
	old := p.lookedAt.IsZero() || time.Since(p.lookedAt) > p.timing.fresh
	linked := p.link != nil
	if old {
		p.lookedAt = time.Now()
	}
	found, running = p.found, p.running
	p.mu.Unlock()
	if !old {
		return found, running
	}
	found = p.host.found()
	if !linked {
		running = p.host.running()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.found = found || running
	if p.link == nil {
		p.setRunningLocked(running)
	}
	return p.found, p.running
}

// readState reads what plays from the Web API.
func (p *AppPlayer) readState(ctx context.Context) {
	p.mu.Lock()
	commands := p.commands
	if len(p.reads) > 0 {
		p.reads = p.reads[1:]
	}
	p.mu.Unlock()
	started := time.Now()
	got, err := p.api.playback(ctx)
	// The answer is about a moment between the question and now.
	at := started.Add(time.Since(started) / 2)
	here := err == nil && got != nil && (p.isDevice(got.Device))
	running := here
	if err == nil && !here {
		running = p.host.running()
	}

	p.mu.Lock()
	if ctx.Err() != nil || !p.inUse || p.commands != commands {
		p.mu.Unlock()
		return // a newer command has planned its own reads
	}
	if err != nil {
		p.log.Debug("spotify: could not read the playback state", "error", err)
		wait := p.timing.paused
		var limit *RateLimitError
		if errors.As(err, &limit) {
			wait = max(wait, limit.RetryAfter)
		}
		p.reads = []time.Time{time.Now().Add(wait)}
		p.mu.Unlock()
		return
	}
	turned := p.setRunningLocked(running)
	if running {
		before := trackID(p.st.Track)
		p.here = here
		if here {
			p.device = got.Device.ID
			p.st = stateFromAPI(got, at)
			if got.Item != nil {
				p.rich = p.st.Track
			}
		} else if p.st.Track != nil {
			// Something else plays now, or nothing: this app is silent.
			p.st.Status = core.StatusPaused
		}
		next := before != trackID(p.st.Track)
		if next {
			p.newTrackLocked()
		}
		p.changedLocked(true, next)
		if len(p.reads) == 0 {
			p.reads = append(p.reads, time.Now().Add(p.timing.next(p.st)))
		}
	}
	p.mu.Unlock()
	if turned {
		p.onStatus()
	}
}

func stateFromAPI(got *apiPlayback, at time.Time) core.PlaybackState {
	st := stoppedState()
	st.Shuffle, st.Repeat = got.ShuffleState, repeatMode(got.RepeatState)
	if got.Device.Volume != nil {
		st.Volume = float64(*got.Device.Volume) / 100
	}
	if got.Item == nil {
		return st
	}
	track := mapTrack(got.Item, nil, "")
	track.Playable = true
	st.Track, st.DurationMs = &track, track.DurationMs
	st.Status = core.StatusPaused
	if got.IsPlaying {
		st.Status = core.StatusPlaying
	}
	if got.ProgressMs != nil {
		st.PositionMs = *got.ProgressMs
	}
	st.PositionAt = at.UnixMilli()
	no := got.Actions.Disallows
	st.CanNext, st.CanPrevious, st.CanSeek = !no.SkippingNext, !no.SkippingPrev, !no.Seeking
	return st
}

// readUpcoming reads the queue, which the app itself does not report.
func (p *AppPlayer) readUpcoming(ctx context.Context) {
	p.mu.Lock()
	p.readQueue = time.Time{}
	want := trackID(p.st.Track)
	running := p.running
	p.mu.Unlock()
	if want == "" || !running || !p.auth.hasScope(scopeReadPlayback) {
		return
	}
	got, err := p.api.playQueue(ctx)
	if err != nil {
		p.log.Debug("spotify: could not read the queue", "error", err)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil || trackID(p.st.Track) != want {
		return
	}
	if got.Current != nil && got.Current.URI == want {
		// The Web API knows more than the app says: the explicit mark, and
		// the IDs of the album and the artists.
		track := mapTrack(got.Current, nil, "")
		track.Playable = true
		p.rich = &track
	}
	p.upcoming = p.upcoming[:0:0]
	for _, t := range got.Queue {
		if t != nil && t.URI != "" {
			p.upcoming = append(p.upcoming, mapTrack(t, nil, ""))
		}
	}
	p.changedLocked(true, true)
}

// settled learns from the answer to a Premium-only request.
func (p *AppPlayer) settled(err error) {
	switch {
	case err == nil:
		p.setPremium(PremiumVerified)
	case errors.Is(err, ErrPremiumRequired):
		p.setPremium(PremiumMissing)
	}
}

// connection returns the link, or nil for the Web API, or why there is none.
func (p *AppPlayer) connection(ctx context.Context) (appLink, error) {
	p.mu.Lock()
	on, linked := p.stop != nil, p.linked
	p.mu.Unlock()
	if !on {
		return nil, ErrNotLoggedIn
	}
	select {
	case <-linked:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.link, nil
}

// ready returns the link to use, or why nothing can be sent.
func (p *AppPlayer) ready(ctx context.Context) (appLink, error) {
	if p.premium() == PremiumMissing {
		return nil, ErrPremiumRequired
	}
	link, err := p.connection(ctx)
	if err != nil {
		return nil, err
	}
	if link == nil {
		p.look()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return nil, ErrAppNotRunning
	}
	return link, nil
}

// await waits until ok holds, looking again after every change.
func (p *AppPlayer) await(ctx context.Context, limit time.Duration, ok func() bool) bool {
	t := time.NewTimer(limit)
	defer t.Stop()
	for {
		p.mu.Lock()
		done, news := ok(), p.news
		p.mu.Unlock()
		if done {
			return true
		}
		select {
		case <-news:
		case <-t.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// unreachable reports that the Web API did not answer, as opposed to
// answering no.
func unreachable(err error) bool {
	var request *url.Error
	var network net.Error
	var limit *RateLimitError
	var api *APIError
	return errors.As(err, &request) || errors.As(err, &network) || errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &limit) || errors.As(err, &api) && api.Status >= 500
}

// consent loads the token and checks that it carries both player scopes.
func (p *AppPlayer) consent(ctx context.Context) error {
	if _, err := p.auth.accessToken(ctx); err != nil {
		return err
	}
	if !p.auth.hasScope(scopeReadPlayback) || !p.auth.hasScope(scopeModifyPlayback) {
		return ErrConsentRequired
	}
	return nil
}

// Prepare starts the Spotify app when it is not running and waits until it
// can take commands. It may take many seconds, so it is a step of its own.
func (p *AppPlayer) Prepare(ctx context.Context) error {
	link, err := p.ready(ctx)
	if !errors.Is(err, ErrAppNotRunning) {
		return err
	}
	if link, err = p.connection(ctx); err != nil {
		return err
	}
	if err := p.consent(ctx); err != nil && !(link != nil && unreachable(err)) {
		return err
	}
	p.mu.Lock()
	running := p.launching
	if running == nil {
		running = make(chan struct{})
		p.launching = running
		go func() {
			lctx, cancel := context.WithTimeout(context.Background(), p.timing.launch)
			defer cancel()
			err := p.launch(lctx, link)
			p.mu.Lock()
			p.launchErr, p.launching = err, nil
			p.mu.Unlock()
			close(running)
		}()
	}
	p.mu.Unlock()
	select {
	case <-running:
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.launchErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *AppPlayer) launch(ctx context.Context, link appLink) error {
	if !p.host.found() {
		return ErrAppNotFound
	}
	p.mu.Lock()
	p.startedAt, p.strict, p.device = time.Now(), true, ""
	p.mu.Unlock()
	if err := p.host.start(); err != nil {
		return fmt.Errorf("%w: %w", ErrAppNotRunning, err)
	}
	if link != nil && !p.await(ctx, p.timing.launch, func() bool { return p.running }) {
		return ErrAppNotRunning
	}
	// The app is useful once Spotify lists it as a device of the account.
	defer p.lenient()
	for i, wait := range p.timing.device {
		if sleepContext(ctx, wait) != nil {
			break
		}
		if i == len(p.timing.device)-1 {
			p.lenient()
		}
		if link == nil {
			p.look()
		}
		_, err := p.findDevice(ctx)
		switch {
		case err == nil:
			return nil
		case link != nil && unreachable(err):
			return nil // offline: the app plays what it has downloaded
		case !errors.Is(err, ErrAppDevice):
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return ErrAppNotRunning
	}
	if link != nil {
		return nil // it answers here, whatever the device list says
	}
	return ErrAppDevice
}

// lenient lets a lone computer in the device list be this one, whatever it
// is called.
func (p *AppPlayer) lenient() {
	p.mu.Lock()
	p.strict = false
	p.mu.Unlock()
}

// findDevice returns the Connect device ID of the app on this computer.
func (p *AppPlayer) findDevice(ctx context.Context) (string, error) {
	p.mu.Lock()
	id := p.device
	settled := !p.strict
	p.mu.Unlock()
	if id != "" {
		return id, nil
	}
	if err := p.consent(ctx); err != nil {
		return "", err
	}
	list, err := p.api.devices(ctx)
	if err != nil {
		return "", err
	}
	d := pickDevice(list, p.hostname, settled)
	if d == nil {
		return "", ErrAppDevice
	}
	p.mu.Lock()
	p.device = d.ID
	p.mu.Unlock()
	return d.ID, nil
}

func (p *AppPlayer) isDevice(d apiDevice) bool {
	p.mu.Lock()
	id := p.device
	p.mu.Unlock()
	return d.ID != "" && d.ID == id || pickDevice([]apiDevice{d}, p.hostname, false) != nil
}

// command runs one Web API command against this computer. Only "not found",
// which means that nothing happened, is tried once more with a fresh ID.
func (p *AppPlayer) command(ctx context.Context, send func(context.Context, string) error) error {
	device, err := p.findDevice(ctx)
	if err != nil {
		return err
	}
	err = send(ctx, device)
	if errors.Is(err, ErrNoActiveDevice) {
		p.mu.Lock()
		p.device = ""
		p.mu.Unlock()
		if device, err = p.findDevice(ctx); err != nil {
			return err
		}
		if err = send(ctx, device); errors.Is(err, ErrNoActiveDevice) {
			err = fmt.Errorf("%w: %w", ErrAppDevice, err)
		}
	}
	p.settled(err)
	return err
}

// simple is a command without a body.
func (p *AppPlayer) simple(method, action string, args ...string) func(context.Context, string) error {
	return func(ctx context.Context, device string) error {
		q := url.Values{"device_id": {device}}
		for i := 0; i+1 < len(args); i += 2 {
			q.Set(args[i], args[i+1])
		}
		return p.api.playerCommand(ctx, method, action, q, nil)
	}
}

// Play starts a track, album, playlist, artist or Liked Songs on this
// computer, optionally at a chosen track. With both empty it resumes.
//
// Until Spotify has confirmed that the account is Premium, everything starts
// through the Web API, whose answer is that confirmation (as with Soloist).
// Without a connection to Spotify the app is asked directly, so downloaded
// music still plays; then only the chosen track can be named, not its list.
func (p *AppPlayer) Play(ctx context.Context, uri, startTrackURI string) error {
	if uri == "" && startTrackURI == "" {
		return p.Resume(ctx)
	}
	if uri == "" {
		uri, startTrackURI = startTrackURI, ""
	}
	link, err := p.ready(ctx)
	if err != nil {
		return err
	}
	rctx, cancel := p.requestContext(ctx, link)
	req, kind, err := playRequest(rctx, p.api, uri, startTrackURI)
	cancel()
	open := startTrackURI
	if open == "" && kind != "" {
		open = uri
	}
	if err != nil {
		if link == nil || open == "" || !unreachable(err) {
			return err
		}
		return p.open(ctx, link, open)
	}
	return p.start(ctx, link, req, open, startTrackURI == "" && kind != "")
}

// PlayTracks plays an explicit list of tracks, at most 100, from startIndex.
func (p *AppPlayer) PlayTracks(ctx context.Context, uris []string, startIndex int) error {
	link, err := p.ready(ctx)
	if err != nil {
		return err
	}
	list, err := playableTracks(uris, startIndex)
	if err != nil {
		return err
	}
	return p.start(ctx, link, PlaybackRequest{URIs: list}, list[0], len(list) == 1)
}

// requestContext bounds a Web API call when there is another way to play.
func (p *AppPlayer) requestContext(ctx context.Context, link appLink) (context.Context, context.CancelFunc) {
	if link == nil {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, p.timing.request)
}

// start plays req. open is what the link can be told instead, and complete
// says whether that is the whole request.
func (p *AppPlayer) start(ctx context.Context, link appLink, req PlaybackRequest, open string, complete bool) error {
	if link != nil && complete && p.premium() == PremiumVerified {
		return p.open(ctx, link, open)
	}
	rctx, cancel := p.requestContext(ctx, link)
	defer cancel()
	err := p.command(rctx, func(ctx context.Context, device string) error {
		req.DeviceID = device
		return p.api.StartPlayback(ctx, req)
	})
	if err != nil && ctx.Err() == nil && link != nil && open != "" && unreachable(err) {
		p.log.Info("spotify: the Web API cannot be reached, asking the Spotify app directly", "error", logReason(err))
		return p.open(ctx, link, open)
	}
	if err == nil {
		p.commanded(nil)
	}
	return err
}

// open asks the app itself. An app that has just come up can miss the first
// request, so it is asked once more when nothing starts.
func (p *AppPlayer) open(ctx context.Context, link appLink, uri string) error {
	if err := link.OpenURI(ctx, uri); err != nil {
		return err
	}
	p.mu.Lock()
	young := time.Since(p.startedAt) < p.timing.launch
	p.mu.Unlock()
	if young && !p.await(ctx, p.timing.confirm, func() bool { return p.st.Status == core.StatusPlaying }) && ctx.Err() == nil {
		return link.OpenURI(ctx, uri)
	}
	return nil
}

// control sends one command over the link or, without one, the Web API.
func (p *AppPlayer) control(ctx context.Context, viaLink func(appLink) error, viaWeb func(context.Context, string) error, change func(*core.PlaybackState)) error {
	link, err := p.ready(ctx)
	if err != nil {
		return err
	}
	if link != nil {
		return viaLink(link)
	}
	if err := p.command(ctx, viaWeb); err != nil {
		return err
	}
	p.commanded(change)
	return nil
}

// already reports whether a refused command asked for what is the case: the
// Web API answers 403 to "pause" while paused and to "play" while playing.
func (p *AppPlayer) already(ctx context.Context, err error, playing bool) bool {
	if !errors.Is(err, ErrPlaybackRefused) {
		return false
	}
	got, rerr := p.api.playback(ctx)
	if rerr != nil {
		return false
	}
	return (got != nil && got.IsPlaying && p.isDevice(got.Device)) == playing
}

// Resume continues playback.
func (p *AppPlayer) Resume(ctx context.Context) error {
	play := func(st *core.PlaybackState) { setPlaying(st, true) }
	err := p.control(ctx, func(l appLink) error { return l.Play(ctx) }, p.simple(http.MethodPut, "/play"), play)
	if err != nil && p.already(ctx, err, true) {
		p.commanded(play)
		return nil
	}
	return err
}

// Pause pauses playback, for every account.
func (p *AppPlayer) Pause(ctx context.Context) error {
	link, err := p.connection(ctx)
	if err != nil {
		return err
	}
	if link == nil {
		p.look()
	}
	p.mu.Lock()
	running := p.running
	p.mu.Unlock()
	if !running {
		return nil
	}
	if link != nil {
		return link.Pause(ctx)
	}
	err = p.command(ctx, p.simple(http.MethodPut, "/pause"))
	if err != nil && !p.already(ctx, err, false) {
		return err
	}
	p.commanded(func(st *core.PlaybackState) { setPlaying(st, false) })
	return nil
}

func setPlaying(st *core.PlaybackState, on bool) {
	if st.Track == nil || (st.Status == core.StatusPlaying) == on {
		return
	}
	now := time.Now()
	st.PositionMs, st.PositionAt = positionAt(*st, now), now.UnixMilli()
	st.Status = core.StatusPaused
	if on {
		st.Status = core.StatusPlaying
	}
}

// positionAt is where playback stands at the given time.
func positionAt(st core.PlaybackState, now time.Time) int64 {
	pos := st.PositionMs
	if st.Status == core.StatusPlaying && st.PositionAt > 0 {
		pos += max(0, now.UnixMilli()-st.PositionAt)
	}
	if st.DurationMs > 0 {
		pos = min(pos, st.DurationMs)
	}
	return pos
}

// Next skips to the next track.
func (p *AppPlayer) Next(ctx context.Context) error {
	return p.control(ctx, func(l appLink) error { return l.Next(ctx) }, p.simple(http.MethodPost, "/next"), nil)
}

// Previous restarts the track or, near its start, goes to the one before.
func (p *AppPlayer) Previous(ctx context.Context) error {
	p.mu.Lock()
	restart := p.link == nil && positionAt(p.st, time.Now()) > 3000
	p.mu.Unlock()
	if restart {
		return p.Seek(ctx, 0)
	}
	return p.control(ctx, func(l appLink) error { return l.Previous(ctx) }, p.simple(http.MethodPost, "/previous"), nil)
}

// Seek moves to a position in the current track.
func (p *AppPlayer) Seek(ctx context.Context, positionMs int64) error {
	positionMs = max(0, positionMs)
	return p.control(ctx, func(l appLink) error { return l.Seek(ctx, positionMs) },
		p.simple(http.MethodPut, "/seek", "position_ms", strconv.FormatInt(positionMs, 10)),
		func(st *core.PlaybackState) { st.PositionMs, st.PositionAt = positionMs, time.Now().UnixMilli() })
}

// SetVolume sets the app's volume, 0 to 1. Over the Web API a dragged slider
// becomes a few requests: only the latest value is sent.
func (p *AppPlayer) SetVolume(ctx context.Context, volume float64) error {
	if math.IsNaN(volume) {
		volume = 0
	}
	volume = max(0, min(1, volume))
	link, err := p.ready(ctx)
	if err != nil {
		return err
	}
	if link != nil {
		if err := link.SetVolume(ctx, volume); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.st.Volume = volume
	if link == nil {
		p.volume = &volume
		if now := time.Now(); p.sendVolume.Before(now) {
			p.sendVolume = now
		}
		p.poke()
	}
	p.changedLocked(true, false)
	return nil
}

func (p *AppPlayer) flushVolume(ctx context.Context) {
	p.mu.Lock()
	volume := p.volume
	p.volume, p.sendVolume = nil, time.Now().Add(p.timing.volume)
	p.mu.Unlock()
	if volume == nil {
		return
	}
	percent := strconv.Itoa(int(math.Round(*volume * 100)))
	if err := p.command(ctx, p.simple(http.MethodPut, "/volume", "volume_percent", percent)); err != nil {
		p.log.Info("spotify: could not set the volume of the Spotify app", "error", logReason(err))
	}
	p.commanded(nil)
}

// SetShuffle turns shuffle on or off.
func (p *AppPlayer) SetShuffle(ctx context.Context, on bool) error {
	return p.control(ctx, func(l appLink) error { return l.SetShuffle(ctx, on) },
		p.simple(http.MethodPut, "/shuffle", "state", strconv.FormatBool(on)),
		func(st *core.PlaybackState) { st.Shuffle = on })
}

// SetRepeat sets the repeat mode.
func (p *AppPlayer) SetRepeat(ctx context.Context, mode core.RepeatMode) error {
	state := map[core.RepeatMode]string{core.RepeatOff: "off", core.RepeatAll: "context", core.RepeatOne: "track"}[mode]
	if state == "" {
		return fmt.Errorf("spotify: unknown repeat mode %q", mode)
	}
	return p.control(ctx, func(l appLink) error { return l.SetRepeat(ctx, mode) },
		p.simple(http.MethodPut, "/repeat", "state", state),
		func(st *core.PlaybackState) { st.Repeat = mode })
}

// AddToQueue adds one track to the queue. Only the Web API can.
func (p *AppPlayer) AddToQueue(ctx context.Context, trackURI string) error {
	if kind, _, err := ParseURI(trackURI); err != nil || kind != KindTrack {
		return fmt.Errorf("%w: only tracks can be queued: %q", ErrInvalidURI, trackURI)
	}
	if _, err := p.ready(ctx); err != nil {
		return err
	}
	if err := p.command(ctx, p.simple(http.MethodPost, "/queue", "uri", trackURI)); err != nil {
		return err
	}
	p.mu.Lock()
	p.readQueue = time.Now().Add(p.timing.queue)
	p.mu.Unlock()
	p.poke()
	return nil
}

// Silence pauses the app when it plays although Flow never started it, for
// the moment local music begins. Where the app reports its state itself
// there is nothing to find out. It returns at once.
func (p *AppPlayer) Silence() {
	p.mu.Lock()
	if p.stop == nil || p.link != nil || time.Since(p.silencedAt) < p.timing.paused {
		p.mu.Unlock()
		return
	}
	p.silencedAt = time.Now()
	p.mu.Unlock()
	go func() {
		if !p.host.running() || !p.auth.hasScope(scopeReadPlayback) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), p.timing.launch)
		defer cancel()
		got, err := p.api.playback(ctx)
		p.mu.Lock()
		used := p.inUse
		p.mu.Unlock()
		if err != nil || used || got == nil || !got.IsPlaying || !p.isDevice(got.Device) {
			return
		}
		if err := p.api.playerCommand(ctx, http.MethodPut, "/pause", url.Values{"device_id": {got.Device.ID}}, nil); err != nil {
			p.log.Warn("spotify: the Spotify app keeps playing over local music", "error", logReason(err))
		}
	}()
}

// State returns what the Spotify app plays. The app does not say in which
// quality it plays, so neither does Flow.
func (p *AppPlayer) State() core.PlaybackState {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.st
	out.SignalPath = core.SignalPath{Reasons: []string{}}
	if t := p.trackLocked(); t != nil {
		out.Track = t
		out.SignalPath.Source = &core.AudioFormat{Codec: "spotify"}
	}
	return out
}

func (p *AppPlayer) trackLocked() *core.Track {
	t := p.st.Track
	if t == nil {
		return nil
	}
	if p.rich != nil && p.rich.ID == t.ID {
		t = p.rich
	}
	out := *t
	out.Artists = append([]core.ArtistRef{}, t.Artists...)
	return &out
}

// Queue returns the playing track and what follows. Spotify's interfaces do
// not say what came before it.
func (p *AppPlayer) Queue() core.Queue {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := core.Queue{Source: core.SourceSpotify, Previous: []core.QueueItem{}, Upcoming: make([]core.QueueItem, 0, len(p.upcoming))}
	if t := p.trackLocked(); t != nil {
		out.Current = &core.QueueItem{UID: "current:" + t.ID, Track: *t}
	}
	for i, t := range p.upcoming {
		t.Artists = append([]core.ArtistRef{}, t.Artists...)
		out.Upcoming = append(out.Upcoming, core.QueueItem{UID: strconv.Itoa(i) + ":" + t.ID, Track: t})
	}
	return out
}

// Detail returns the rest of the player's picture.
func (p *AppPlayer) Detail() PlayerDetail {
	premium := p.premium()
	p.mu.Lock()
	defer p.mu.Unlock()
	d := PlayerDetail{
		Connected: p.running, DeviceLoggedIn: p.running, DeviceActive: p.here,
		Actions: map[string]bool{}, Premium: premium, StartsItself: true,
	}
	if p.running {
		d.Run = p.run
	}
	return d
}
