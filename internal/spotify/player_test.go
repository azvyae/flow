package spotify

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/core"
)

// rig is a player wired to a fake Soloist and a fake Web API.
type rig struct {
	t    *testing.T
	fake *fakeInstall
	web  *fakeWeb
	m    *Soloist
	w    *watcher
	p    *Player
	ctl  *fakeControl

	mu     sync.Mutex
	answer func(w http.ResponseWriter) bool // decides a playback request; false = the fake handles it
	events []PlayerEvent
}

// newRig starts everything. With signedIn the Web API client holds a token.
func newRig(t *testing.T, s fakeSettings, signedIn bool) *rig {
	t.Helper()
	token := ""
	if signedIn {
		token = "access-1"
	}
	r := &rig{t: t, fake: installFake(t, s), web: newFakeWeb(t, token)}
	r.m, r.w = testManager(t, ManagerConfig{})
	r.p = newPlayer(r.m, r.web.client, r.web.auth, quietLogger())
	r.p.retryWait = 20 * time.Millisecond
	t.Cleanup(r.p.Close)
	go func() {
		for ev := range r.p.Events() {
			r.mu.Lock()
			r.events = append(r.events, ev)
			r.mu.Unlock()
			r.w.poke()
		}
	}()
	r.m.Configure(r.fake.path, Options{DeviceName: "Rig"})
	r.m.Start()
	r.w.until(t, "Soloist to run", func() bool { return r.m.Status().Connected })
	// The player learns of the connection, and then of the session, a moment
	// after the manager connects.
	r.w.until(t, "the player to hear of it", func() bool { return r.p.Detail().Connected })
	if !s.LoggedOut {
		r.w.until(t, "the device session", func() bool { return r.p.ready() == nil })
	}
	r.ctl = dialControl(t, r.m.Status().Endpoint)

	// Start/Resume Playback: by default Spotify accepts it and tells the
	// active device to play, which the fake stands in for through a second
	// socket connection.
	r.web.mux.HandleFunc("/v1/me/player/play", func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		answer := r.answer
		r.mu.Unlock()
		if answer != nil && answer(w) {
			return
		}
		var body apiPlayBody
		raw := r.web.seen()
		_ = json.Unmarshal([]byte(raw[len(raw)-1].Body), &body)
		if err := r.spotifyPlays(body); err != nil {
			t.Errorf("simulating Spotify: %v", err)
			apiError(w, http.StatusInternalServerError, err.Error(), "")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return r
}

// spotifyPlays makes the fake device do what Spotify would tell it after an
// accepted playback request.
func (r *rig) spotifyPlays(body apiPlayBody) error {
	uri := body.ContextURI
	if uri == "" && len(body.URIs) > 0 {
		uri = body.URIs[0]
	}
	if strings.HasPrefix(uri, "spotify:artist:") {
		uri = "spotify:album:" + strings.TrimPrefix(uri, "spotify:artist:")
	}
	if err := r.ctl.try(map[string]any{"type": "command", "command": "play", "uri": uri}, "command_result"); err != nil {
		return err
	}
	if body.Offset != nil && body.Offset.URI != "" {
		// Tracks of a fake context end in their number, 1 to 5.
		for n := int(body.Offset.URI[len(body.Offset.URI)-1] - '1'); n > 0; n-- {
			if err := r.ctl.try(map[string]any{"type": "command", "command": "skip_next"}, "command_result"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *rig) setAnswer(fn func(w http.ResponseWriter) bool) {
	r.mu.Lock()
	r.answer = fn
	r.mu.Unlock()
}

func (r *rig) plays() []recorded {
	var out []recorded
	for _, req := range r.web.seen() {
		if req.Path == "/me/player/play" {
			out = append(out, req)
		}
	}
	return out
}

// state waits until the player's state satisfies cond and returns it.
func (r *rig) state(what string, cond func(core.PlaybackState) bool) core.PlaybackState {
	r.t.Helper()
	var st core.PlaybackState
	r.w.until(r.t, what, func() bool {
		st = r.p.State()
		return cond(st)
	})
	return st
}

func playing(uri string) func(core.PlaybackState) bool {
	return func(st core.PlaybackState) bool {
		return st.Track != nil && st.Track.ID == uri && st.Status == core.StatusPlaying
	}
}

func TestPlayerStartsThroughTheWebAPIUntilPremiumIsConfirmed(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)

	if got := r.p.Premium(); got != PremiumUnknown {
		t.Fatalf("premium before any playback = %v", got)
	}
	if err := r.p.Play(ctx, "spotify:album:abc", "spotify:track:abc3"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	st := r.state("track 3 of the album", playing("spotify:track:abc3"))
	plays := r.plays()
	if len(plays) != 1 {
		t.Fatalf("%d playback requests, want 1", len(plays))
	}
	if plays[0].Method != http.MethodPut || plays[0].Body != `{"context_uri":"spotify:album:abc","offset":{"uri":"spotify:track:abc3"}}` {
		t.Errorf("playback request = %s %s", plays[0].Method, plays[0].Body)
	}
	if plays[0].Query.Has("device_id") {
		t.Error("device_id was sent; the request is meant for the active device")
	}
	if d := r.p.Detail(); !d.DeviceActive || d.Premium != PremiumVerified || d.Context.URI != "spotify:album:abc" {
		t.Errorf("detail = %+v", d)
	}
	if st.Source != core.SourceSpotify || st.DurationMs != 200000 || !st.CanNext || !st.CanPrevious || !st.CanSeek {
		t.Errorf("state = %+v", st)
	}

	// Premium is confirmed: what the socket can start no longer costs a
	// Web API request.
	if err := r.p.Play(ctx, "spotify:album:xyz", ""); err != nil {
		t.Fatal(err)
	}
	r.state("the second album", playing("spotify:track:xyz1"))
	if err := r.p.Play(ctx, "spotify:track:solo", ""); err != nil {
		t.Fatal(err)
	}
	r.state("the single track", playing("spotify:track:solo"))
	if n := len(r.plays()); n != 1 {
		t.Errorf("%d playback requests after socket plays, want still 1", n)
	}

	// What the socket cannot start still goes through the Web API.
	if err := r.p.Play(ctx, "spotify:playlist:mix", "spotify:track:mix2"); err != nil {
		t.Fatal(err)
	}
	r.state("track 2 of the playlist", playing("spotify:track:mix2"))
	if err := r.p.Play(ctx, "spotify:artist:who", ""); err != nil {
		t.Fatal(err)
	}
	plays = r.plays()
	if len(plays) != 3 || plays[2].Body != `{"context_uri":"spotify:artist:who"}` {
		t.Errorf("playback requests = %+v", plays)
	}
	if err := r.p.Play(ctx, "spotify:artist:who", "spotify:track:x"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("artist with a start track: %v, want ErrUnsupported", err)
	}
	for _, bad := range []string{"spotify:show:abc", "not a uri", "spotify:user:x:collection"} {
		if err := r.p.Play(ctx, bad, ""); err == nil {
			t.Errorf("Play(%q) was accepted", bad)
		}
	}
	if err := r.p.Play(ctx, "spotify:album:abc", "spotify:album:abc"); !errors.Is(err, ErrInvalidURI) {
		t.Errorf("an album as start track: %v, want ErrInvalidURI", err)
	}
}

func TestPlayerRefusesAFreeAccount(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	r.setAnswer(func(w http.ResponseWriter) bool {
		apiError(w, http.StatusForbidden, "Player command failed: Premium required", "PREMIUM_REQUIRED")
		return true
	})

	err := r.p.Play(ctx, "spotify:album:abc", "")
	if !errors.Is(err, ErrPremiumRequired) {
		t.Fatalf("Play on a free account: %v, want ErrPremiumRequired", err)
	}
	if got := r.p.Premium(); got != PremiumMissing {
		t.Fatalf("premium = %v, want missing", got)
	}
	// Nothing plays, and nothing is sent to Soloist any more: no workaround
	// through the socket, which would play for a free account.
	checks := map[string]error{
		"Play":       r.p.Play(ctx, "spotify:track:solo", ""),
		"Resume":     r.p.Resume(ctx),
		"Next":       r.p.Next(ctx),
		"Previous":   r.p.Previous(ctx),
		"Seek":       r.p.Seek(ctx, 1000),
		"SetShuffle": r.p.SetShuffle(ctx, true),
		"SetRepeat":  r.p.SetRepeat(ctx, core.RepeatAll),
		"AddToQueue": r.p.AddToQueue(ctx, "spotify:track:solo"),
		"PlayTracks": r.p.PlayTracks(ctx, []string{"spotify:track:solo"}, 0),
	}
	for name, err := range checks {
		if !errors.Is(err, ErrPremiumRequired) {
			t.Errorf("%s on a free account: %v, want ErrPremiumRequired", name, err)
		}
	}
	if n := len(r.plays()); n != 1 {
		t.Errorf("%d playback requests, want only the one that was refused", n)
	}
	state, err := r.m.PlaybackState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Status != "idle" || state.Item.URI != "" {
		t.Errorf("Soloist is playing for a free account: %+v", state)
	}

	// A different account signs in: the verdict does not carry over.
	r.p.forgetAccount()
	r.setAnswer(nil)
	if err := r.p.Play(ctx, "spotify:album:abc", ""); err != nil {
		t.Fatalf("Play after signing in with a Premium account: %v", err)
	}
}

func TestPlayerProductFromTheProfile(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	r.p.SetProduct("") // the Personal tier says nothing
	if r.p.Premium() != PremiumUnknown {
		t.Fatal("an empty product settled the question")
	}
	r.p.SetProduct("free")
	if err := r.p.Play(ctx, "spotify:album:abc", ""); !errors.Is(err, ErrPremiumRequired) || len(r.plays()) != 0 {
		t.Fatalf("free product: %v, %d requests", err, len(r.plays()))
	}
	r.p.SetProduct("premium")
	if err := r.p.Play(ctx, "spotify:album:abc", ""); err != nil {
		t.Fatal(err)
	}
	r.state("the album", playing("spotify:track:abc1"))
	if n := len(r.plays()); n != 0 {
		t.Errorf("%d playback requests for something the socket can start", n)
	}
}

func TestPlayerRefusalWithoutAReason(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	r.setAnswer(func(w http.ResponseWriter) bool {
		apiError(w, http.StatusForbidden, "Forbidden", "")
		return true
	})
	err := r.p.Play(testContext(t), "spotify:album:abc", "")
	if !errors.Is(err, ErrPlaybackRefused) || errors.Is(err, ErrPremiumRequired) {
		t.Fatalf("err = %v, want ErrPlaybackRefused", err)
	}
	if r.p.Premium() != PremiumUnknown {
		t.Error("a refusal without a reason must not be recorded as \"not Premium\"")
	}
}

func TestPlayerRetriesWhenSpotifyHasNotSeenTheDevice(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	var calls int
	r.setAnswer(func(w http.ResponseWriter) bool {
		calls++
		if calls == 1 {
			apiError(w, http.StatusNotFound, "Player command failed: No active device found", "NO_ACTIVE_DEVICE")
			return true
		}
		return false
	})
	if err := r.p.Play(ctx, "spotify:album:abc", "spotify:track:abc2"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	r.state("track 2", playing("spotify:track:abc2"))
	if n := len(r.plays()); n != 2 {
		t.Errorf("%d playback requests, want 2", n)
	}

	r.setAnswer(func(w http.ResponseWriter) bool {
		apiError(w, http.StatusNotFound, "Player command failed: No active device found", "NO_ACTIVE_DEVICE")
		return true
	})
	if err := r.p.Play(ctx, "spotify:album:abc", "spotify:track:abc4"); !errors.Is(err, ErrNoActiveDevice) {
		t.Fatalf("err = %v, want ErrNoActiveDevice", err)
	}
	if n := len(r.plays()); n != 2+1+startRetries {
		t.Errorf("%d playback requests, want %d", n, 2+1+startRetries)
	}
}

func TestPlayerBelievesTheMusicOverAGatewayError(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	r.setAnswer(func(w http.ResponseWriter) bool {
		if err := r.spotifyPlays(apiPlayBody{ContextURI: "spotify:album:abc"}); err != nil {
			t.Error(err)
		}
		apiError(w, http.StatusBadGateway, "Bad gateway.", "")
		return true
	})
	if err := r.p.Play(testContext(t), "spotify:album:abc", ""); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if n := len(r.plays()); n != 1 {
		t.Errorf("%d playback requests, want 1: the music already played", n)
	}
}

func TestPlayerAfterThePhoneTookOver(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	if err := r.p.Play(ctx, "spotify:album:abc", ""); err != nil {
		t.Fatal(err)
	}
	r.state("the music", playing("spotify:track:abc1"))
	// The phone pauses and becomes the active device.
	for _, command := range []string{"pause", "deactivate"} {
		if err := r.ctl.try(map[string]any{"type": "command", "command": command}, "command_result"); err != nil {
			t.Fatal(err)
		}
	}
	r.state("the pause", func(st core.PlaybackState) bool { return st.Status != core.StatusPlaying && !r.p.Detail().DeviceActive })
	if err := r.p.Pause(ctx); err != nil {
		t.Errorf("Pause while it is paused already: %v", err)
	}
	if err := r.p.Resume(ctx); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	r.state("the music again", playing("spotify:track:abc1"))
	if !r.p.Detail().DeviceActive {
		t.Error("Resume did not take the playback back")
	}
}

func TestPlayerControlsAndState(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	r.p.SetProduct("premium")

	if st := r.p.State(); st.Source != core.SourceSpotify || st.Status != core.StatusStopped || st.Track != nil || st.SignalPath.Reasons == nil {
		t.Fatalf("idle state = %+v", st)
	}
	before := time.Now().UnixMilli()
	if err := r.p.Play(ctx, "spotify:album:lossless", ""); err != nil {
		t.Fatal(err)
	}
	st := r.state("playback", playing("spotify:track:lossless1"))

	want := core.Track{
		ID: "spotify:track:lossless1", Source: core.SourceSpotify, Title: "Track 1 of lossless",
		Artists:    []core.ArtistRef{{ID: "spotify:artist:lossless", Name: "Artist lossless"}},
		Album:      core.AlbumRef{ID: "spotify:album:lossless", Title: "Album lossless"},
		DurationMs: 200000, ArtworkURL: "https://images.invalid/lossless-xlarge",
		ExternalURL: "https://open.spotify.com/track/lossless1", Playable: true,
		Format: &core.AudioFormat{Codec: "spotify", Lossless: true, BitDepth: 24, Tier: "lossless"},
	}
	if got, w := fmt.Sprintf("%+v %+v", *st.Track, *st.Track.Format), fmt.Sprintf("%+v %+v", want, *want.Format); !strings.EqualFold(got[:40], w[:40]) {
		t.Errorf("track\n got %s\nwant %s", got, w)
	}
	if *st.Track.Format != *want.Format || st.Track.Title != want.Title || st.Track.ArtworkURL != want.ArtworkURL ||
		st.Track.ExternalURL != want.ExternalURL || st.Track.Album != want.Album || st.Track.Artists[0] != want.Artists[0] {
		t.Errorf("track = %+v (format %+v)", *st.Track, *st.Track.Format)
	}
	if st.SignalPath.Source == nil || *st.SignalPath.Source != *want.Format || st.SignalPath.Quality != "hires" {
		t.Errorf("signal path = %+v", st.SignalPath)
	}
	if st.PositionAt < before || st.PositionAt > time.Now().UnixMilli() || st.PositionMs != 0 {
		t.Errorf("position %d at %d", st.PositionMs, st.PositionAt)
	}
	if st.Volume != 0.40 || st.Muted || st.Shuffle || st.Repeat != core.RepeatOff {
		t.Errorf("state = %+v", st)
	}

	// A lossy stream.
	if err := r.p.Play(ctx, "spotify:album:abc", ""); err != nil {
		t.Fatal(err)
	}
	// Between the track change and Soloist's next snapshot the quality is
	// unknown; it must not be the previous track's.
	st = r.state("the lossy album", func(st core.PlaybackState) bool {
		if st.Track != nil && st.Track.ID == "spotify:track:abc1" && st.Track.Format != nil && st.Track.Format.Lossless {
			t.Errorf("the new track shows the quality of the one before: %+v", st.Track.Format)
		}
		return playing("spotify:track:abc1")(st) && st.Track.Format != nil
	})
	if f := st.Track.Format; f == nil || f.Lossless || f.Tier != "very_high" || f.BitDepth != 0 || st.SignalPath.Quality != "lossy" {
		t.Errorf("lossy format = %+v, quality %q", st.Track.Format, st.SignalPath.Quality)
	}

	if err := r.p.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	r.state("pause", func(st core.PlaybackState) bool { return st.Status == core.StatusPaused })
	if err := r.p.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	r.state("resume", playing("spotify:track:abc1"))
	if err := r.p.Play(ctx, "", ""); err != nil { // Play with nothing resumes
		t.Fatal(err)
	}
	if err := r.p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	r.state("next", playing("spotify:track:abc2"))
	if err := r.p.Previous(ctx); err != nil {
		t.Fatal(err)
	}
	r.state("previous", playing("spotify:track:abc1"))
	if err := r.p.Seek(ctx, 61000); err != nil {
		t.Fatal(err)
	}
	r.state("seek", func(st core.PlaybackState) bool { return st.PositionMs == 61000 })
	var ce *CommandError
	if err := r.p.Seek(ctx, 900000); !errors.As(err, &ce) {
		t.Errorf("seek past the end: %v, want Soloist's error", err)
	}
	if err := r.p.SetVolume(ctx, 0.55); err != nil {
		t.Fatal(err)
	}
	r.state("volume", func(st core.PlaybackState) bool { return st.Volume == 0.55 })
	if err := r.p.SetVolume(ctx, 7); err != nil { // out of range is clamped
		t.Fatal(err)
	}
	r.state("clamped volume", func(st core.PlaybackState) bool { return st.Volume == 1 })
	if err := r.p.SetShuffle(ctx, true); err != nil {
		t.Fatal(err)
	}
	r.state("shuffle", func(st core.PlaybackState) bool { return st.Shuffle })
	for _, mode := range []core.RepeatMode{core.RepeatAll, core.RepeatOne, core.RepeatOff, core.RepeatOne, core.RepeatAll, core.RepeatOff} {
		if err := r.p.SetRepeat(ctx, mode); err != nil {
			t.Fatal(err)
		}
		r.state("repeat "+string(mode), func(st core.PlaybackState) bool { return st.Repeat == mode })
	}
	if err := r.p.SetRepeat(ctx, "sometimes"); err == nil {
		t.Error("an unknown repeat mode was accepted")
	}
	if d := r.p.Detail(); !d.Actions[ActionSeek] || !d.Actions[ActionSkipNext] || !d.Actions[ActionPause] || d.Actions[ActionPlay] {
		t.Errorf("actions = %v", d.Actions)
	}

	// On the last track there is nothing to skip to.
	for i := 0; i < 4; i++ {
		if err := r.p.Next(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// available_actions arrives with the snapshot that follows the change.
	st = r.state("the last track without a next", func(st core.PlaybackState) bool {
		return playing("spotify:track:abc5")(st) && !st.CanNext
	})
	if !st.CanPrevious {
		t.Errorf("on the last track: canPrevious %v", st.CanPrevious)
	}
}

func TestPlayerQueue(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	r.p.SetProduct("premium")

	if q := r.p.Queue(); q.Source != core.SourceSpotify || q.Editable || q.Current != nil || q.Previous == nil || q.Upcoming == nil {
		t.Fatalf("empty queue = %+v", q)
	}
	if err := r.p.Play(ctx, "spotify:album:abc", ""); err != nil {
		t.Fatal(err)
	}
	for _, uri := range []string{"spotify:track:extra", "spotify:track:extra"} { // the same track twice
		if err := r.p.AddToQueue(ctx, uri); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.p.AddToQueue(ctx, "spotify:album:abc"); !errors.Is(err, ErrInvalidURI) {
		t.Errorf("queueing an album: %v, want ErrInvalidURI", err)
	}
	for i := 0; i < 2; i++ {
		if err := r.p.Next(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var q core.Queue
	r.w.until(t, "the queue after two skips", func() bool {
		q = r.p.Queue()
		return q.Current != nil && q.Current.Track.ID == "spotify:track:extra" && len(q.Previous) == 2 && len(q.Upcoming) == 4
	})
	if q.Editable {
		t.Error("the Spotify queue must not be editable")
	}
	// Previous in play order, oldest first; upcoming from the next onward.
	if q.Previous[0].Track.ID != "spotify:track:abc1" || q.Previous[1].Track.ID != "spotify:track:extra" {
		t.Errorf("previous = %s, %s", q.Previous[0].Track.ID, q.Previous[1].Track.ID)
	}
	if q.Upcoming[0].Track.ID != "spotify:track:abc2" || q.Upcoming[3].Track.ID != "spotify:track:abc5" {
		t.Errorf("upcoming = %s ... %s", q.Upcoming[0].Track.ID, q.Upcoming[3].Track.ID)
	}
	uids := map[string]bool{}
	for _, it := range append(append(append([]core.QueueItem{}, q.Previous...), *q.Current), q.Upcoming...) {
		if it.UID == "" || uids[it.UID] {
			t.Errorf("uid %q is empty or repeated", it.UID)
		}
		uids[it.UID] = true
		if it.Track.Source != core.SourceSpotify || it.Track.ExternalURL == "" {
			t.Errorf("queue item = %+v", it.Track)
		}
	}
	full, err := r.p.RefreshQueue(ctx)
	if err != nil || len(full.Upcoming) != 4 {
		t.Fatalf("RefreshQueue = %d upcoming, %v", len(full.Upcoming), err)
	}
}

func TestPlayerEventsAreMergedNotLost(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	r.p.SetProduct("premium")
	if err := r.p.Play(ctx, "spotify:album:abc", ""); err != nil {
		t.Fatal(err)
	}
	r.state("playback", playing("spotify:track:abc1"))
	r.w.until(t, "a state and a queue notification", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		var state, queue bool
		for _, ev := range r.events {
			state = state || ev.State
			queue = queue || ev.Queue
		}
		return state && queue
	})
	// A change made from elsewhere (the Spotify app) arrives the same way.
	r.ctl.command("set_volume", map[string]any{"volume": 12})
	r.state("the volume set from elsewhere", func(st core.PlaybackState) bool { return st.Volume == 0.12 })
}

func TestPlayerNeedsTheDeviceSession(t *testing.T) {
	r := newRig(t, fakeSettings{LoggedOut: true}, true)
	ctx := testContext(t)
	r.p.SetProduct("premium")

	if err := r.p.Play(ctx, "spotify:album:abc", ""); !errors.Is(err, ErrDeviceNotLoggedIn) {
		t.Fatalf("Play before the device is paired: %v, want ErrDeviceNotLoggedIn", err)
	}
	if d := r.p.Detail(); d.DeviceLoggedIn || !d.Connected {
		t.Errorf("detail = %+v", d)
	}
	// The user picks the device in the Spotify app.
	r.ctl.fake("login", nil)
	r.w.until(t, "the device session", func() bool { return r.p.Detail().DeviceLoggedIn })
	if err := r.p.Play(ctx, "spotify:album:abc", ""); err != nil {
		t.Fatalf("Play after pairing: %v", err)
	}
	r.state("playback", playing("spotify:track:abc1"))

	// The session ends: what was playing is forgotten.
	r.ctl.fake("logout", nil)
	st := r.state("the cleared state", func(st core.PlaybackState) bool { return st.Track == nil })
	if st.Status != core.StatusStopped || r.p.Queue().Current != nil {
		t.Errorf("after logout: %+v", st)
	}
	if err := r.p.Pause(ctx); !errors.Is(err, ErrDeviceNotLoggedIn) {
		t.Errorf("Pause after logout: %v", err)
	}
}

func TestPlayerWhenSoloistIsNotRunning(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	r.p.SetProduct("premium")
	if err := r.p.Play(ctx, "spotify:album:abc", ""); err != nil {
		t.Fatal(err)
	}
	r.state("playback", playing("spotify:track:abc1"))
	if err := r.m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	r.state("the cleared state", func(st core.PlaybackState) bool { return st.Track == nil && st.Status == core.StatusStopped })
	for name, err := range map[string]error{
		"Play":  r.p.Play(ctx, "spotify:album:abc", ""),
		"Pause": r.p.Pause(ctx),
	} {
		if !errors.Is(err, ErrSoloistNotRunning) {
			t.Errorf("%s without Soloist: %v, want ErrSoloistNotRunning", name, err)
		}
	}
}

func TestPlayerLikedSongs(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	const total = 170
	r.web.mux.HandleFunc("/v1/me/tracks", func(w http.ResponseWriter, req *http.Request) {
		writeJSON(w, http.StatusOK, page(req, "x", total, func(i int) any {
			tr := trackJSON(fmt.Sprintf("t%03d", i), true)
			if i == 62 {
				tr["is_playable"] = false
			}
			return map[string]any{"added_at": "2026-01-01T00:00:00Z", "track": tr}
		}))
	})
	uris := func(n int) []string {
		var body apiPlayBody
		_ = json.Unmarshal([]byte(r.plays()[n].Body), &body)
		if body.ContextURI != "" {
			t.Errorf("Liked Songs was sent as a context: %q", body.ContextURI)
		}
		return body.URIs
	}

	if err := r.p.Play(ctx, LikedSongsURI, "spotify:track:t060"); err != nil {
		t.Fatalf("Play Liked Songs: %v", err)
	}
	got := uris(0)
	if len(got) != 100 || got[0] != "spotify:track:t060" || got[1] != "spotify:track:t061" || got[2] != "spotify:track:t063" {
		t.Fatalf("%d uris starting %v", len(got), got[:3])
	}
	r.state("the chosen liked song", playing("spotify:track:t060"))

	r.p.forgetAccount() // through the Web API again
	if err := r.p.Play(ctx, LikedSongsURI, ""); err != nil {
		t.Fatal(err)
	}
	if got := uris(1); len(got) != 100 || got[0] != "spotify:track:t000" {
		t.Fatalf("from the top: %d uris starting %s", len(got), got[0])
	}
	// A start that is not among the first 200: that one track is played.
	if err := r.p.Play(ctx, LikedSongsURI, "spotify:track:elsewhere"); err != nil {
		t.Fatal(err)
	}
	if got := uris(2); len(got) != 1 || got[0] != "spotify:track:elsewhere" {
		t.Fatalf("unknown start: %v", got)
	}
}

func TestPlayTracks(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	list := []string{"spotify:track:a", "spotify:album:skipme", "spotify:track:b", "spotify:track:c"}
	if err := r.p.PlayTracks(ctx, list, 2); err != nil {
		t.Fatal(err)
	}
	if body := r.plays()[0].Body; body != `{"uris":["spotify:track:b","spotify:track:c"]}` {
		t.Errorf("body = %s", body)
	}
	if err := r.p.PlayTracks(ctx, []string{"spotify:album:x"}, 0); !errors.Is(err, ErrInvalidURI) {
		t.Errorf("no tracks: %v", err)
	}
}

func TestPlayerNeedsASignInForItsFirstPlay(t *testing.T) {
	r := newRig(t, fakeSettings{}, false)
	if err := r.p.Play(testContext(t), "spotify:album:abc", ""); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("err = %v, want ErrNotLoggedIn", err)
	}
	if st := r.p.State(); st.Track != nil {
		t.Errorf("something is playing without a sign-in: %+v", st)
	}
}

func TestPlayerNeedsThePlaybackScope(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	ctx := testContext(t)
	tok, _ := r.web.store.Load(ctx)
	tok.Scope = "user-library-read playlist-read-private" // a sign-in from before the scope was asked for
	_ = r.web.store.Save(ctx, tok)
	if err := r.p.Play(ctx, "spotify:album:abc", ""); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("err = %v, want ErrReauthRequired", err)
	}
	if n := len(r.plays()); n != 0 {
		t.Errorf("%d playback requests without the scope", n)
	}
}

func TestEntityMapping(t *testing.T) {
	if trackFromEntity(Entity{}) != nil {
		t.Error("an empty entity is not a track")
	}
	// An entry Soloist sends before it knows the details: only the URI.
	bare := trackFromEntity(Entity{URI: "spotify:track:abc", EntityType: "track"})
	if bare == nil || bare.Title != "" || bare.Artists == nil || bare.ExternalURL != "https://open.spotify.com/track/abc" {
		t.Errorf("bare entity = %+v", bare)
	}
	var e Entity
	raw := `{"uri":"spotify:episode:ep1","entity_type":"episode","decorations":{"identity":{"name":"Episode one"},
		"parent":{"entity":{"uri":"spotify:show:sh1","entity_type":"show","decorations":{"identity":{"name":"The show"},
		"visual_identity":{"cover":[{"url":"https://images.invalid/show","size":"default"}]}}}},
		"playback":{"duration_ms":1800000.0,"content_ratings":["explicit","south_korea_19"]}}}`
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		t.Fatal(err)
	}
	ep := trackFromEntity(e)
	if ep.Title != "Episode one" || ep.Album.ID != "spotify:show:sh1" || ep.Album.Title != "The show" || !ep.Explicit ||
		ep.DurationMs != 1800000 || ep.ArtworkURL != "https://images.invalid/show" || ep.ExternalURL != "https://open.spotify.com/episode/ep1" {
		t.Errorf("episode = %+v", ep)
	}
	if got := pickCover([]Cover{{URL: "s", Size: "small"}, {URL: "l", Size: "large"}, {URL: "d", Size: "default"}}); got != "l" {
		t.Errorf("pickCover = %q, want the largest", got)
	}
	depth := 16
	tests := []struct {
		q       AudioQuality
		want    *core.AudioFormat
		quality string
	}{
		{AudioQuality{Tier: "lossless", SourceBitDepth: &depth}, &core.AudioFormat{Codec: "spotify", Tier: "lossless", Lossless: true, BitDepth: 16}, "lossless"},
		{AudioQuality{Tier: "lossless"}, &core.AudioFormat{Codec: "spotify", Tier: "lossless", Lossless: true}, "lossless"},
		{AudioQuality{Tier: "high", SourceBitDepth: &depth}, &core.AudioFormat{Codec: "spotify", Tier: "high"}, "lossy"},
		{AudioQuality{Tier: "unknown"}, nil, ""},
		{AudioQuality{}, nil, ""},
	}
	for _, tt := range tests {
		got := formatFromQuality(tt.q)
		if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) || qualityWord(got) != tt.quality {
			t.Errorf("formatFromQuality(%+v) = %+v (%q), want %+v (%q)", tt.q, got, qualityWord(got), tt.want, tt.quality)
		}
	}
}

func TestPlayerDetailFollowsTheProcess(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	if run := r.p.Detail().Run; run != 1 {
		t.Fatalf("run = %d, want 1", run)
	}
	r.mu.Lock()
	r.events = nil
	r.mu.Unlock()
	if err := r.m.Stop(testContext(t)); err != nil {
		t.Fatal(err)
	}
	// The last event must come once the process is known to be gone.
	r.w.until(t, "an event after the end of the process", func() bool {
		r.p.mu.Lock()
		run := r.p.run
		r.p.mu.Unlock()
		r.mu.Lock()
		defer r.mu.Unlock()
		return run == 0 && len(r.events) > 0
	})
	if d := r.p.Detail(); d.Run != 0 || d.Connected {
		t.Fatalf("detail after the end = %+v", d)
	}
}

func TestPlayerPausesForAFreeAccount(t *testing.T) {
	r := newRig(t, fakeSettings{}, true)
	r.p.SetProduct("free")
	r.ctl.command("play", map[string]any{"uri": "spotify:track:solo"})
	r.state("music started elsewhere", playing("spotify:track:solo"))
	if err := r.p.Pause(testContext(t)); err != nil {
		t.Fatalf("Pause: %v", err)
	}
}
