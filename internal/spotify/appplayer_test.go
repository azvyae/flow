package spotify

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/core"
)

// fakeHost is a computer with or without the Spotify app.
type fakeHost struct {
	mu        sync.Mutex
	installed bool
	up        bool
	starts    int
	onStart   func()
}

func (h *fakeHost) found() bool   { h.mu.Lock(); defer h.mu.Unlock(); return h.installed }
func (h *fakeHost) running() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.up }
func (h *fakeHost) start() error {
	h.mu.Lock()
	h.starts++
	h.up = true
	fn := h.onStart
	h.mu.Unlock()
	if fn != nil {
		fn()
	}
	return nil
}

func (h *fakeHost) set(up bool) { h.mu.Lock(); h.up = up; h.mu.Unlock() }

// fakeConnect is the part of Spotify's servers that knows the devices.
type fakeConnect struct {
	mu      sync.Mutex
	device  string // current ID of this computer, "" = not listed
	name    string
	uri     string
	playing bool
	pos     int64
	volume  int
	shuffle bool
	repeat  string
	fail    func(action string) (status int, message, reason string)
	next    []string
}

func (c *fakeConnect) edit(fn func()) { c.mu.Lock(); fn(); c.mu.Unlock() }

func wireTrack(uri string) map[string]any {
	return map[string]any{
		"type": "track", "uri": uri, "id": uri[strings.LastIndex(uri, ":")+1:], "name": "Song " + uri, "duration_ms": 200000,
		"explicit": true, "artists": []any{map[string]any{"uri": "spotify:artist:a1", "name": "Artist"}},
		"album": map[string]any{"uri": "spotify:album:al1", "name": "Album"},
	}
}

func (c *fakeConnect) deviceObject() map[string]any {
	return map[string]any{"id": c.device, "name": c.name, "type": "Computer", "volume_percent": c.volume, "is_active": c.playing}
}

func (c *fakeConnect) serve(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	action := strings.TrimPrefix(r.URL.Path, "/v1/me/player")
	if c.fail != nil {
		if status, message, reason := c.fail(r.Method + action); status != 0 {
			if status == http.StatusTooManyRequests {
				w.Header().Set("Retry-After", "120")
			}
			apiError(w, status, message, reason)
			return
		}
	}
	q := r.URL.Query()
	if r.Method != http.MethodGet && (c.device == "" || q.Get("device_id") != c.device) {
		apiError(w, http.StatusNotFound, "Device not found", "")
		return
	}
	switch r.Method + action {
	case "GET":
		if c.uri == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"device": c.deviceObject(), "is_playing": c.playing, "progress_ms": c.pos,
			"shuffle_state": c.shuffle, "repeat_state": c.repeat, "item": wireTrack(c.uri),
			"actions": map[string]any{"disallows": map[string]any{"skipping_prev": true}}})
		return
	case "GET/devices":
		list := []any{map[string]any{"id": "phone", "name": "Phone", "type": "Smartphone"}, map[string]any{"id": "tab", "name": "Web Player (Chrome)", "type": "Computer"}}
		if c.device != "" {
			list = append(list, c.deviceObject())
		}
		writeJSON(w, http.StatusOK, map[string]any{"devices": list})
		return
	case "GET/queue":
		var next []any
		for _, uri := range c.next {
			next = append(next, wireTrack(uri))
		}
		writeJSON(w, http.StatusOK, map[string]any{"currently_playing": wireTrack(c.uri), "queue": next})
		return
	case "PUT/play":
		var body apiPlayBody
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case body.Offset != nil:
			c.uri, c.pos = body.Offset.URI, 0
		case body.ContextURI != "":
			c.uri, c.pos = "spotify:track:first", 0
		case len(body.URIs) > 0:
			c.uri, c.pos = body.URIs[0], 0
		}
		c.playing = true
	case "PUT/pause":
		c.playing = false
	case "POST/next":
		if len(c.next) > 0 {
			c.uri, c.next, c.pos = c.next[0], c.next[1:], 0
		}
	case "PUT/seek":
		c.pos = 0
		_ = json.Unmarshal([]byte(q.Get("position_ms")), &c.pos)
	case "PUT/volume":
		_ = json.Unmarshal([]byte(q.Get("volume_percent")), &c.volume)
	case "PUT/shuffle":
		c.shuffle = q.Get("state") == "true"
	case "PUT/repeat":
		c.repeat = q.Get("state")
	}
	w.WriteHeader(http.StatusNoContent)
}

type appRig struct {
	t       *testing.T
	web     *fakeWeb
	host    *fakeHost
	connect *fakeConnect
	p       *AppPlayer
	w       *watcher
	premium PremiumState
	mu      sync.Mutex
}

func (r *appRig) getPremium() PremiumState  { r.mu.Lock(); defer r.mu.Unlock(); return r.premium }
func (r *appRig) setPremium(s PremiumState) { r.mu.Lock(); r.premium = s; r.mu.Unlock() }

// quickTiming has no wait a test would notice, and no read a test did not
// ask for.
func quickTiming() appTiming {
	t := defaultAppTiming
	t.afterCommand = []time.Duration{time.Millisecond}
	t.playing, t.paused = time.Hour, time.Hour
	t.queue, t.volume = time.Millisecond, 50*time.Millisecond
	t.device = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	return t
}

func newAppRig(t *testing.T, bus string, timing appTiming) *appRig {
	t.Helper()
	r := &appRig{t: t, web: newFakeWeb(t, "access-1"), host: &fakeHost{installed: true}, w: newWatcher(),
		connect: &fakeConnect{name: "Ann’s Desk", volume: 50, repeat: "off"}}
	tok, _ := r.web.store.Load(t.Context())
	tok.Scope = strings.Join(scopesFor(true), " ")
	_ = r.web.store.Save(t.Context(), tok)
	if _, err := r.web.auth.accessToken(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.web.mux.HandleFunc("/v1/me/player", r.connect.serve)
	r.web.mux.HandleFunc("/v1/me/player/", r.connect.serve)
	r.p = newAppPlayer(r.web.client, r.web.auth, quietLogger())
	r.p.host, r.p.bus, r.p.hostname, r.p.timing = r.host, bus, "Anns-Desk.local", timing
	r.p.premium, r.p.setPremium = r.getPremium, r.setPremium
	t.Cleanup(r.p.Close)
	go func() {
		for range r.p.Events() {
			r.w.poke()
		}
	}()
	r.p.setActive(true)
	if _, err := r.p.connection(testContext(t)); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *appRig) state(what string, cond func(core.PlaybackState) bool) core.PlaybackState {
	r.t.Helper()
	var st core.PlaybackState
	r.w.until(r.t, what, func() bool { st = r.p.State(); return cond(st) })
	return st
}

func (r *appRig) ok(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

// commandsSeen lists the player requests as "PUT/seek", without reads.
func (r *appRig) commandsSeen() []string {
	var out []string
	for _, q := range r.web.seen() {
		if a, ok := strings.CutPrefix(q.Path, "/me/player"); ok && q.Method != http.MethodGet {
			out = append(out, q.Method+a)
		}
	}
	return out
}

func TestAppPlayerOverTheWebAPI(t *testing.T) {
	r := newAppRig(t, noBus, quickTiming())
	ctx := testContext(t)
	r.connect.edit(func() { r.connect.next = []string{"spotify:track:two", "spotify:track:three"} })
	r.host.onStart = func() { r.connect.edit(func() { r.connect.device = "desk-1" }) }

	if err := r.p.Play(ctx, "spotify:album:abc", ""); !errors.Is(err, ErrAppNotRunning) {
		t.Fatalf("play with the app closed = %v", err)
	}
	r.ok(r.p.Prepare(ctx))
	if d := r.p.Detail(); !d.Connected || d.Run != 1 || !d.StartsItself || r.host.starts != 1 {
		t.Fatalf("detail after the start = %+v, starts %d", d, r.host.starts)
	}
	r.p.SetInUse(true)
	r.ok(r.p.Play(ctx, "spotify:playlist:mix", "spotify:track:one"))
	st := r.state("the track", playing("spotify:track:one"))
	if st.Volume != 0.5 || st.DurationMs != 200000 || !st.CanNext || st.CanPrevious || !st.Track.Explicit || st.Track.Artists[0].ID != "spotify:artist:a1" {
		t.Errorf("state = %+v", st)
	}
	sp := st.SignalPath
	if sp.Source == nil || sp.Source.Codec != "spotify" || sp.Source.Tier != "" || sp.Quality != "" || sp.BitPerfect {
		t.Errorf("signal path claims more than Flow knows: %+v", sp)
	}
	for _, q := range r.web.seen() {
		if q.Path == "/me/player/play" && (q.Query.Get("device_id") != "desk-1" || q.Body != `{"context_uri":"spotify:playlist:mix","offset":{"uri":"spotify:track:one"}}`) {
			t.Errorf("play request = %+v", q)
		}
	}
	if r.getPremium() != PremiumVerified {
		t.Error("an accepted playback request did not confirm Premium")
	}
	r.w.until(t, "the queue", func() bool { return len(r.p.Queue().Upcoming) == 2 })

	r.ok(r.p.Next(ctx))
	r.state("the next track", playing("spotify:track:two"))
	r.ok(r.p.Seek(ctx, 5000))
	r.state("the new position", func(st core.PlaybackState) bool { return st.PositionMs >= 5000 })
	r.ok(r.p.Previous(ctx)) // past 3 s it restarts, as the app does
	r.state("the start of the track", func(st core.PlaybackState) bool { return st.PositionMs < 1000 })
	r.ok(r.p.SetShuffle(ctx, true))
	r.ok(r.p.SetRepeat(ctx, core.RepeatOne))
	r.ok(r.p.AddToQueue(ctx, "spotify:track:extra"))
	r.ok(r.p.Pause(ctx))
	r.state("the pause", func(st core.PlaybackState) bool {
		return st.Status == core.StatusPaused && st.Shuffle && st.Repeat == core.RepeatOne
	})
	want := []string{"PUT/play", "POST/next", "PUT/seek", "PUT/seek", "PUT/shuffle", "PUT/repeat", "POST/queue", "PUT/pause"}
	if got := r.commandsSeen(); !slices.Equal(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}

	// The device ID is only good for a while.
	r.connect.edit(func() { r.connect.device = "desk-2" })
	r.ok(r.p.Resume(ctx))
	r.state("playback on the new ID", playing("spotify:track:two"))

	// Spotify refuses "pause" when nothing plays; that is what was wanted.
	r.connect.edit(func() {
		r.connect.playing = false
		r.connect.fail = func(a string) (int, string, string) {
			if a == "PUT/pause" {
				return 403, "Player command failed: Restriction violated", "UNKNOWN"
			}
			return 0, "", ""
		}
	})
	r.ok(r.p.Pause(ctx))

	// The user quits the app: no more state, no more requests.
	r.host.set(false)
	r.connect.edit(func() { r.connect.device, r.connect.uri = "", "" })
	r.ok(r.p.Pause(ctx))
	if st := r.p.State(); st.Track != nil || r.p.Detail().Run != 0 {
		t.Errorf("state after the app was closed = %+v", st)
	}
}

func TestAppPlayerFreeAccount(t *testing.T) {
	r := newAppRig(t, noBus, quickTiming())
	ctx := testContext(t)
	r.host.set(true)
	r.connect.edit(func() {
		r.connect.device = "desk"
		r.connect.fail = func(a string) (int, string, string) {
			if a == "PUT/play" {
				return 403, "Player command failed: Premium required", "PREMIUM_REQUIRED"
			}
			return 0, "", ""
		}
	})
	if err := r.p.Play(ctx, "spotify:album:abc", ""); !errors.Is(err, ErrPremiumRequired) {
		t.Fatalf("play = %v", err)
	}
	if err := r.p.Next(ctx); !errors.Is(err, ErrPremiumRequired) {
		t.Fatalf("next = %v", err)
	}
	r.ok(r.p.Pause(ctx))
}

func TestAppPlayerReadsRarely(t *testing.T) {
	// An idle player asks for nothing, one in use only what its timing says.
	r := newAppRig(t, noBus, quickTiming())
	ctx := testContext(t)
	r.host.set(true)
	r.connect.edit(func() { r.connect.device, r.connect.uri, r.connect.playing = "desk", "spotify:track:one", true })
	r.ok(r.p.Resume(ctx))
	if n := r.web.count("/me/player"); n != 0 {
		t.Fatalf("%d reads while Flow does not show Spotify", n)
	}
	r.p.SetInUse(true)
	r.state("the first read", playing("spotify:track:one"))
	r.p.mu.Lock()
	next := time.Until(r.p.reads[0])
	r.p.mu.Unlock()
	if n := r.web.count("/me/player"); n != 1 || next < 100*time.Second {
		t.Errorf("%d reads, the next one in %v", n, next)
	}

	// 429: silence for as long as Spotify asks.
	r.connect.edit(func() {
		r.connect.fail = func(a string) (int, string, string) { return 429, "slow down", "" }
	})
	r.p.timing.paused = 30 * time.Second
	r.p.mu.Lock()
	r.p.reads = []time.Time{time.Now()}
	r.p.mu.Unlock()
	r.p.poke()
	deadline := time.Now().Add(waitTimeout)
	for r.web.count("/me/player") < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	for time.Now().Before(deadline) {
		r.p.mu.Lock()
		if len(r.p.reads) > 0 {
			next = time.Until(r.p.reads[0])
			r.p.mu.Unlock()
			break
		}
		r.p.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	if next < 100*time.Second {
		t.Errorf("the next read after a 429 with Retry-After 120 is in %v", next)
	}
}

func TestAppPlayerVolumeSendsOnlyTheLatest(t *testing.T) {
	r := newAppRig(t, noBus, quickTiming())
	ctx := testContext(t)
	r.host.set(true)
	r.connect.edit(func() { r.connect.device, r.connect.uri, r.connect.playing = "desk", "spotify:track:one", true })
	r.p.SetInUse(true)
	for v := 0; v <= 100; v++ {
		r.ok(r.p.SetVolume(ctx, float64(v)/100))
	}
	deadline := time.Now().Add(waitTimeout)
	for time.Now().Before(deadline) {
		var got int
		r.connect.edit(func() { got = r.connect.volume })
		if got == 100 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if n := r.web.count("/me/player/volume"); n == 0 || n > 10 {
		t.Errorf("%d volume requests for 101 steps", n)
	}
	r.state("the volume", func(st core.PlaybackState) bool { return st.Volume == 1 })
}

func TestAppPlayerSilencesAnUnnoticedApp(t *testing.T) {
	r := newAppRig(t, noBus, quickTiming())
	r.host.set(true)
	r.connect.edit(func() { r.connect.device, r.connect.uri, r.connect.playing = "desk", "spotify:track:one", true })
	r.p.Silence()
	deadline := time.Now().Add(waitTimeout)
	for r.web.count("/me/player/pause") == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	r.p.Silence() // right after, there is no need to ask again
	if n := r.web.count("/me/player/pause"); n != 1 {
		t.Errorf("%d pause requests", n)
	}
}

func TestAppPlayerNeedsConsentAndTheApp(t *testing.T) {
	r := newAppRig(t, noBus, quickTiming())
	ctx := testContext(t)
	r.host.installed = false
	if err := r.p.Prepare(ctx); !errors.Is(err, ErrAppNotFound) {
		t.Errorf("prepare without the app = %v", err)
	}
	r.host.installed = true
	r.web.auth.mu.Lock()
	r.web.auth.token.Scope = strings.Join(Scopes, " ")
	r.web.auth.mu.Unlock()
	if err := r.p.Prepare(ctx); !errors.Is(err, ErrConsentRequired) || r.host.starts != 0 {
		t.Errorf("prepare with an old sign-in = %v, starts %d", err, r.host.starts)
	}
	r.p.setActive(false)
	if err := r.p.Resume(ctx); !errors.Is(err, ErrNotLoggedIn) {
		t.Errorf("resume while signed out = %v", err)
	}
}

func TestPickDevice(t *testing.T) {
	pc := func(id, name string) apiDevice { return apiDevice{ID: id, Name: name, Type: "Computer"} }
	restricted := pc("r", "desk")
	restricted.IsRestricted = true
	for _, tc := range []struct {
		name  string
		list  []apiDevice
		host  string
		alone bool
		want  string
	}{
		{"by name", []apiDevice{pc("a", "other"), pc("b", "DESK")}, "desk", false, "b"},
		{"mac name", []apiDevice{pc("a", "Ann’s MacBook Pro")}, "Anns-MacBook-Pro.local", false, "a"},
		{"alone", []apiDevice{pc("a", "renamed"), pc("w", "Web Player (Firefox)"), {ID: "p", Name: "x", Type: "Smartphone"}}, "desk", true, "a"},
		{"alone but coming up", []apiDevice{pc("a", "renamed")}, "desk", false, ""},
		{"two strangers", []apiDevice{pc("a", "x"), pc("b", "y")}, "desk", true, ""},
		{"restricted", []apiDevice{restricted}, "desk", true, ""},
		{"a speaker with the name", []apiDevice{{ID: "s", Name: "desk", Type: "Speaker"}}, "desk", true, ""},
	} {
		got := ""
		if d := pickDevice(tc.list, tc.host, tc.alone); d != nil {
			got = d.ID
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAppTiming(t *testing.T) {
	d := defaultAppTiming
	for _, tc := range []struct {
		st   core.PlaybackState
		want time.Duration
	}{
		{core.PlaybackState{Status: core.StatusPlaying, DurationMs: 200000}, 5 * time.Second},
		{core.PlaybackState{Status: core.StatusPlaying, DurationMs: 200000, PositionMs: 198000}, 2700 * time.Millisecond},
		{core.PlaybackState{Status: core.StatusPlaying}, 5 * time.Second},
		{core.PlaybackState{Status: core.StatusPaused, DurationMs: 200000}, 30 * time.Second},
	} {
		if got := d.next(tc.st); got != tc.want {
			t.Errorf("next(%+v) = %v, want %v", tc.st, got, tc.want)
		}
	}
}

func TestServiceSwitchesPlayers(t *testing.T) {
	r := newServiceRig(t, fakeSettings{})
	ctx := testContext(t)
	host := &fakeHost{installed: true}
	r.svc.app.host, r.svc.app.bus = host, noBus
	_ = r.web.store.Save(ctx, &Token{
		ClientID: testClientID, AccessToken: "access-1", RefreshToken: "refresh-1", Scope: strings.Join(Scopes, " "),
		Expiry: r.web.clock.Now().Add(time.Hour), AuthorizedAt: r.web.clock.Now(),
	})
	r.svc.SetPlayer("")
	// Undecided, and Soloist is set up: Soloist.
	st := r.svc.Configure(ctx, core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path})
	if st.Player != PlayerSoloist || st.NeedsConsent {
		t.Fatalf("undecided with Soloist = %+v", st)
	}
	r.status("Soloist to run", func(st core.SpotifyStatus) bool { return st.DeviceLoggedIn })

	r.svc.SetPlayer(PlayerApp)
	st = r.status("Soloist to stop", func(st core.SpotifyStatus) bool { return !st.SoloistRunning })
	if st.Player != PlayerApp || !st.NeedsConsent || !st.AppFound || st.AppRunning || st.Error != "" {
		t.Errorf("app mode with an old sign-in = %+v", st)
	}
	select {
	case <-r.svc.PlayerMoved():
	default:
		t.Error("the change was not announced")
	}
	r.svc.RetrySoloist()
	r.signIn() // now asks for the new scope
	if st = r.svc.Status(); st.NeedsConsent || r.svc.Soloist().Status().Starts != 1 {
		t.Errorf("after signing in again = %+v, Soloist starts %d", st, r.svc.Soloist().Status().Starts)
	}
	r.svc.SetPlayer(PlayerSoloist)
	r.status("Soloist to run again", func(st core.SpotifyStatus) bool { return st.DeviceLoggedIn })

	// No Soloist, no choice: the app.
	r.svc.SetPlayer("")
	if st = r.svc.Configure(ctx, core.SpotifyConfig{ClientID: testClientID}); st.Player != PlayerApp {
		t.Errorf("undecided without Soloist = %q", st.Player)
	}
}
