package spotify

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/azvyae/swara/internal/core"
)

// serviceRig is a whole Service against a fake Soloist and fake Spotify
// servers.
type serviceRig struct {
	t    *testing.T
	fake *fakeInstall
	web  *authServer
	svc  *Service
	w    *watcher
}

func newServiceRig(t *testing.T, s fakeSettings) *serviceRig {
	t.Helper()
	return newServiceRigWithProfile(t, s, func(w http.ResponseWriter, req *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"id": "user1", "display_name": "User One"})
	})
}

// newServiceRigWithProfile lets a test decide what "Get Current User's
// Profile" answers.
func newServiceRigWithProfile(t *testing.T, s fakeSettings, profile http.HandlerFunc) *serviceRig {
	t.Helper()
	// No real Soloist on this machine's PATH may be picked up by a test.
	t.Setenv("PATH", t.TempDir())
	r := &serviceRig{t: t, fake: installFake(t, s), web: newAuthServer(t), w: newWatcher()}
	r.web.mux.HandleFunc("/v1/me", profile)
	svc, err := New(Config{
		Store:      r.web.store,
		Logger:     quietLogger(),
		HTTPClient: r.web.srv.Client(),
		Endpoints: Endpoints{
			AuthorizeURL: r.web.srv.URL + "/authorize",
			TokenURL:     r.web.srv.URL + "/api/token",
			APIBaseURL:   r.web.srv.URL + "/v1",
		},
		Manager: ManagerConfig{
			Logger:  quietLogger(),
			Backoff: func(int) time.Duration { return time.Millisecond },
		},
		LoginTimeout: waitTimeout,
		now:          r.web.clock.Now,
		sleep:        r.web.clock.Sleep,
		redirectPort: -1, // never the registered port: it may be in use here
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	r.svc = svc
	changes, cancel := svc.StatusChanges()
	t.Cleanup(cancel)
	go func() {
		for range changes {
			r.w.poke()
		}
	}()
	return r
}

// status waits until the status satisfies cond and returns it.
func (r *serviceRig) status(what string, cond func(core.SpotifyStatus) bool) core.SpotifyStatus {
	r.t.Helper()
	var st core.SpotifyStatus
	r.w.until(r.t, what, func() bool {
		st = r.svc.Status()
		return cond(st)
	})
	return st
}

// signIn plays the user and the browser.
func (r *serviceRig) signIn() {
	r.t.Helper()
	err := r.svc.Login(testContext(r.t), func(pageURL string) error {
		go func() {
			resp, err := browser().Get(pageURL)
			if err != nil {
				r.t.Errorf("browser: %v", err)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}()
		return nil
	})
	if err != nil {
		r.t.Fatalf("Login: %v", err)
	}
}

func TestServiceFromSetupToLogout(t *testing.T) {
	r := newServiceRig(t, fakeSettings{})
	ctx := testContext(t)

	// Nothing configured: nothing runs and nothing is wrong.
	if st := r.svc.Status(); st.Configured || st.LoggedIn || st.SoloistRunning || st.Error != "" {
		t.Fatalf("fresh status = %+v", st)
	}
	if err := r.svc.Login(ctx, nil); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Login without a client ID: %v", err)
	}

	// The user enters the client ID and picks the Soloist file. Soloist is
	// inspected but not started: there is no sign-in yet.
	st := r.svc.Configure(ctx, core.SpotifyConfig{ClientID: "  " + testClientID + " ", SoloistPath: r.fake.path, DeviceName: "Den"})
	if !st.Configured || st.ClientID != testClientID || st.LoggedIn || !st.SoloistFound || st.SoloistVersion != "2.1.0.0" ||
		st.SoloistPath != r.fake.path || st.SoloistRunning || st.DeviceName != "Den" || st.Error != "" {
		t.Fatalf("status after Configure = %+v", st)
	}
	if left := time.Until(time.UnixMilli(st.SoloistExpiresAt)); left < 79*24*time.Hour || left > 81*24*time.Hour {
		t.Errorf("Soloist expires in %v, want about 80 days", left)
	}
	if d := r.svc.Detail(); d.RedirectURI != RedirectURI || len(d.Scopes) != 4 || d.TokenStorage != StoreMemory || !d.RefreshExpiresAt.IsZero() {
		t.Errorf("detail = %+v", d)
	}

	r.signIn()
	st = r.status("the signed-in, running state", func(st core.SpotifyStatus) bool {
		return st.LoggedIn && st.SoloistRunning && st.DeviceLoggedIn && st.User != nil
	})
	if st.User.ID != "user1" || st.User.DisplayName != "User One" || st.User.Product != "" || st.DeviceName != "Den" || st.Error != "" {
		t.Errorf("status after sign-in = %+v (user %+v)", st, st.User)
	}
	if rec := r.fake.start(1); rec.Options["device-name"] != "Den" || !strings.HasPrefix(rec.Options["ws"], "127.0.0.1:") {
		t.Errorf("Soloist was started with %v", rec.Options)
	}
	if d := r.svc.Detail(); d.RefreshExpiresAt.IsZero() || d.Soloist.State != SoloistRunning {
		t.Errorf("detail after sign-in = %+v", d)
	}

	// Changing an output option restarts Soloist with it.
	r.svc.SetOptions(Options{AudioDevice: "usb-dac", Exclusive: true, Normalization: NormalizationFor(false)})
	r.w.until(t, "the restart with the new options", func() bool {
		so := r.svc.Soloist().Status()
		return so.Starts == 2 && so.Connected
	})
	if rec := r.fake.start(2); rec.Options["audio-device"] != "usb-dac" || !rec.hasFlag("exclusive") ||
		rec.Options["volume-normalization"] != "off" || rec.Options["device-name"] != "Den" {
		t.Errorf("second start = %+v", rec)
	}

	// Disconnect: the token is gone, Soloist is stopped, nothing is kept.
	if _, err := r.svc.API().Me(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Logout(ctx); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	st = r.svc.Status()
	if st.LoggedIn || st.User != nil || st.SoloistRunning || st.DeviceLoggedIn || !st.Configured {
		t.Errorf("status after Logout = %+v", st)
	}
	if tok, _ := r.web.store.Load(ctx); tok != nil {
		t.Error("the token survived Logout")
	}
	if n := r.svc.API().cache.len(); n != 0 {
		t.Errorf("%d cached answers survived Logout", n)
	}
	if _, err := r.svc.API().Me(ctx); !errors.Is(err, ErrNotLoggedIn) {
		t.Errorf("request after Logout: %v", err)
	}
}

func TestServiceStartsWithAStoredToken(t *testing.T) {
	r := newServiceRig(t, fakeSettings{})
	ctx := testContext(t)
	_ = r.web.store.Save(ctx, &Token{
		ClientID: testClientID, AccessToken: "access-1", RefreshToken: "refresh-1", Scope: strings.Join(Scopes, " "),
		Expiry: r.web.clock.Now().Add(time.Hour), AuthorizedAt: r.web.clock.Now(),
	})
	r.svc.Configure(ctx, core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path})
	st := r.status("Soloist to run from a stored sign-in", func(st core.SpotifyStatus) bool {
		return st.LoggedIn && st.SoloistRunning && st.DeviceLoggedIn && st.User != nil
	})
	if st.DeviceName != DefaultDeviceName {
		t.Errorf("device name = %q, want the default", st.DeviceName)
	}

	// Another client ID: the token belongs to the old one and is removed.
	st = r.svc.Configure(ctx, core.SpotifyConfig{ClientID: "ffffffffffffffffffffffffffffffff", SoloistPath: r.fake.path})
	if st.LoggedIn || st.User != nil || st.ClientID != "ffffffffffffffffffffffffffffffff" {
		t.Errorf("status after changing the client ID = %+v", st)
	}
	if tok, _ := r.web.store.Load(ctx); tok != nil {
		t.Error("the old client's token was kept")
	}
	r.status("Soloist to stop", func(st core.SpotifyStatus) bool { return !st.SoloistRunning })
}

func TestServiceIgnoresATokenOfAnotherClientID(t *testing.T) {
	r := newServiceRig(t, fakeSettings{})
	ctx := testContext(t)
	_ = r.web.store.Save(ctx, &Token{ClientID: "someone-else", AccessToken: "a", RefreshToken: "r", Expiry: r.web.clock.Now().Add(time.Hour)})
	st := r.svc.Configure(ctx, core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path})
	if st.LoggedIn {
		t.Fatalf("signed in with another client's token: %+v", st)
	}
}

func TestServiceStatusErrors(t *testing.T) {
	stored := func(r *serviceRig) {
		_ = r.web.store.Save(testContext(r.t), &Token{
			ClientID: testClientID, AccessToken: "access-1", RefreshToken: "refresh-1", Scope: strings.Join(Scopes, " "),
			Expiry: r.web.clock.Now().Add(time.Hour), AuthorizedAt: r.web.clock.Now(),
		})
	}
	t.Run("expired build", func(t *testing.T) {
		r := newServiceRig(t, fakeSettings{ExitOnStart: []int{10}})
		stored(r)
		r.svc.Configure(testContext(t), core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path})
		st := r.status("the expiry message", func(st core.SpotifyStatus) bool { return strings.Contains(st.Error, "expired") })
		if st.SoloistRunning || !st.SoloistFound || r.svc.Detail().ErrorCode != "soloist_expired" {
			t.Errorf("status = %+v, code %q", st, r.svc.Detail().ErrorCode)
		}
		// The user replaces the build.
		r.fake.configure(fakeSettings{})
		r.svc.RetrySoloist()
		r.status("the replaced build to run", func(st core.SpotifyStatus) bool { return st.SoloistRunning && st.Error == "" })
	})
	t.Run("Soloist missing", func(t *testing.T) {
		r := newServiceRig(t, fakeSettings{})
		stored(r)
		r.svc.Configure(testContext(t), core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path + "-gone"})
		st := r.status("the not-found message", func(st core.SpotifyStatus) bool { return strings.Contains(st.Error, "not found") })
		if st.SoloistFound || r.svc.Detail().ErrorCode != "soloist_not_found" {
			t.Errorf("status = %+v", st)
		}
	})
	t.Run("Soloist keeps failing, with its own words", func(t *testing.T) {
		r := newServiceRig(t, fakeSettings{RequireAPIKey: true})
		stored(r)
		r.svc.Configure(testContext(t), core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path})
		st := r.status("the failure message", func(st core.SpotifyStatus) bool { return strings.Contains(st.Error, "setup-api-key") })
		if r.svc.Detail().ErrorCode != "soloist_failed" || !strings.Contains(st.Error, "exit code 1") {
			t.Errorf("status = %+v", st)
		}
	})
	t.Run("account not on the user list", func(t *testing.T) {
		r := newServiceRigWithProfile(t, fakeSettings{}, func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "Check settings on https://developer.spotify.com/dashboard, the user may not be registered.")
		})
		stored(r)
		r.svc.Configure(testContext(t), core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path})
		r.status("the user-list message", func(st core.SpotifyStatus) bool { return strings.Contains(st.Error, "user list") })
		if code := r.svc.Detail().ErrorCode; code != "not_allowlisted" {
			t.Errorf("code = %q", code)
		}
	})
	t.Run("free account", func(t *testing.T) {
		r := newServiceRig(t, fakeSettings{})
		stored(r)
		r.web.mux.HandleFunc("/v1/me/player/play", func(w http.ResponseWriter, req *http.Request) {
			apiError(w, http.StatusForbidden, "Player command failed: Premium required", "PREMIUM_REQUIRED")
		})
		r.svc.Configure(testContext(t), core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path})
		r.status("Soloist to run", func(st core.SpotifyStatus) bool { return st.DeviceLoggedIn })
		if err := r.svc.Player().Play(testContext(t), "spotify:album:abc", ""); !errors.Is(err, ErrPremiumRequired) {
			t.Fatalf("Play = %v, want ErrPremiumRequired", err)
		}
		st := r.svc.Status()
		if !strings.Contains(st.Error, "Premium") || r.svc.Detail().ErrorCode != "premium_required" {
			t.Errorf("status = %+v", st)
		}
	})
}

func TestServiceCloseStopsSoloist(t *testing.T) {
	r := newServiceRig(t, fakeSettings{})
	ctx := testContext(t)
	_ = r.web.store.Save(ctx, &Token{
		ClientID: testClientID, AccessToken: "access-1", RefreshToken: "refresh-1",
		Expiry: r.web.clock.Now().Add(time.Hour), AuthorizedAt: r.web.clock.Now(),
	})
	r.svc.Configure(ctx, core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path})
	r.status("Soloist to run", func(st core.SpotifyStatus) bool { return st.SoloistRunning && st.DeviceLoggedIn })
	endpoint := r.svc.Soloist().Status().Endpoint

	if err := r.svc.Close(); err != nil {
		t.Fatal(err)
	}
	waitGone(t, endpoint) // the socket of the stopped Soloist
	if so := r.svc.Soloist().Status(); so.Running || so.Connected {
		t.Errorf("Soloist after Close = %+v", so)
	}
	if _, err := r.svc.StartLogin(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("StartLogin after Close: %v", err)
	}
	if err := r.svc.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	// The token stays: closing Swara is not signing out.
	if tok, _ := r.web.store.Load(ctx); tok == nil {
		t.Error("Close removed the token")
	}
}

// failingStore is a keychain that cannot be written.
type failingStore struct{ MemoryStore }

func (*failingStore) Save(context.Context, *Token) error { return errors.New("no secret service") }

func TestServiceTellsWhatIsWrongWithTheSignIn(t *testing.T) {
	r := newServiceRig(t, fakeSettings{})
	r.svc.auth.store = &failingStore{}
	ctx := testContext(t)
	r.svc.Configure(ctx, core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path})
	r.signIn()
	st := r.status("the keychain warning", func(st core.SpotifyStatus) bool { return st.LoggedIn && st.User != nil })
	if !strings.Contains(st.Error, "could not save") {
		t.Errorf("status with a broken keychain = %q", st.Error)
	}

	// What the first playback showed about the subscription reaches the interface.
	r.svc.Player().SetProduct("premium")
	if st := r.svc.Status(); st.User.Product != "premium" {
		t.Errorf("product after a Premium-only request = %q", st.User.Product)
	}

	r.svc.auth.mu.Lock()
	r.svc.auth.token, r.svc.auth.needReauth = nil, true // what invalid_grant leaves
	r.svc.auth.mu.Unlock()
	if st := r.svc.Status(); st.LoggedIn || !strings.Contains(st.Error, "expired") {
		t.Errorf("status after an expired sign-in = %+v", st)
	}
}

func TestServiceExplainsABadSoloistBeforeSignIn(t *testing.T) {
	r := newServiceRig(t, fakeSettings{VersionExit: 3})
	st := r.svc.Configure(testContext(t), core.SpotifyConfig{ClientID: testClientID, SoloistPath: r.fake.path})
	if st.SoloistFound || !strings.Contains(st.Error, "not a working Soloist") {
		t.Errorf("status = %+v", st)
	}
}
