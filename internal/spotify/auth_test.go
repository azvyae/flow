package spotify

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// authServer adds Spotify's two account endpoints to the fake: the
// authorization page (which here approves at once and redirects, like a
// user clicking "Agree") and the token endpoint, which checks PKCE the way
// RFC 7636 says a server must.
type authServer struct {
	*fakeWeb
	mu         sync.Mutex
	authorize  []url.Values // queries the authorization page received
	challenges map[string]string
	redirects  map[string]string
	decline    bool
}

func newAuthServer(t *testing.T) *authServer {
	a := &authServer{fakeWeb: newFakeWeb(t, ""), challenges: map[string]string{}, redirects: map[string]string{}}
	a.mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		a.mu.Lock()
		a.authorize = append(a.authorize, q)
		code := "code-" + strconv.Itoa(len(a.authorize))
		a.challenges[code] = q.Get("code_challenge")
		a.redirects[code] = q.Get("redirect_uri")
		decline := a.decline
		a.mu.Unlock()
		back := url.Values{"state": {q.Get("state")}}
		if decline {
			back.Set("error", "access_denied")
		} else {
			back.Set("code", code)
		}
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
	})
	a.mux.HandleFunc("/api/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form := r.PostForm
		a.fakeWeb.mu.Lock()
		a.tokens = append(a.tokens, form)
		a.fakeWeb.mu.Unlock()
		a.mu.Lock()
		challenge, known := a.challenges[form.Get("code")]
		redirect := a.redirects[form.Get("code")]
		delete(a.challenges, form.Get("code")) // a code works once
		a.mu.Unlock()
		switch {
		case r.Header.Get("Authorization") != "" || form.Get("client_secret") != "":
			t.Error("a client secret reached the token endpoint")
			writeJSON(w, 400, map[string]any{"error": "invalid_request"})
		case form.Get("grant_type") != "authorization_code" || form.Get("client_id") != testClientID:
			writeJSON(w, 400, map[string]any{"error": "invalid_request"})
		case !known || form.Get("redirect_uri") != redirect || challengeS256(form.Get("code_verifier")) != challenge:
			writeJSON(w, 400, map[string]any{"error": "invalid_grant", "error_description": "code or verifier not accepted"})
		default:
			tokenAnswer("access-fresh", "refresh-fresh")(w)
		}
	})
	return a
}

// browser stands in for the user's browser: it opens the page and follows
// the redirect back to Swara's callback.
func browser() *http.Client {
	return &http.Client{Timeout: waitTimeout, Transport: &http.Transport{Proxy: nil}}
}

func (a *authServer) queries() []url.Values {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]url.Values(nil), a.authorize...)
}

func TestLoginWithPKCE(t *testing.T) {
	a := newAuthServer(t)
	a.auth.redirectPort = 0 // any free port: the registered one may be in use on this machine
	ctx := testContext(t)

	login, err := a.auth.startLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	redirect, err := url.Parse(login.RedirectURI)
	if err != nil {
		t.Fatal(err)
	}
	if redirect.Scheme != "http" || redirect.Hostname() != "127.0.0.1" || redirect.Port() == "" || redirect.Path != "/callback" {
		t.Fatalf("redirect URI = %q, want http://127.0.0.1:<port>/callback", login.RedirectURI)
	}

	resp, err := browser().Get(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), "You are signed in") {
		t.Fatalf("callback page: %d %s", resp.StatusCode, page)
	}
	if strings.Contains(string(page), "http") || strings.Contains(string(page), "<script") {
		t.Errorf("the callback page must load nothing: %s", page)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	if err := login.Wait(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}

	// What went to the authorization page.
	q := a.queries()[0]
	if q.Get("client_id") != testClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		q.Get("redirect_uri") != login.RedirectURI || len(q.Get("state")) < 16 || len(q.Get("code_challenge")) != 43 {
		t.Errorf("authorization request = %v", q)
	}
	if q.Get("scope") != "user-library-read playlist-read-private playlist-read-collaborative user-modify-playback-state" {
		t.Errorf("scope = %q", q.Get("scope"))
	}
	if q.Has("client_secret") || q.Has("code_verifier") {
		t.Error("a secret was sent to the authorization page")
	}
	// What went to the token endpoint.
	form := a.tokenForms()[0]
	if v := form.Get("code_verifier"); len(v) < 43 || len(v) > 128 || challengeS256(v) != q.Get("code_challenge") {
		t.Errorf("code verifier %q does not match the challenge", v)
	}
	if form.Get("redirect_uri") != login.RedirectURI {
		t.Errorf("token redirect_uri = %q", form.Get("redirect_uri"))
	}

	stored, _ := a.store.Load(ctx)
	if stored == nil || stored.AccessToken != "access-fresh" || stored.RefreshToken != "refresh-fresh" || stored.ClientID != testClientID {
		t.Fatalf("stored token = %+v", stored)
	}
	if want := a.clock.Now().Add(RefreshTokenLifetime); !stored.RefreshExpiry().Equal(want) {
		t.Errorf("refresh expiry = %v, want %v", stored.RefreshExpiry(), want)
	}
	if !a.auth.hasScope(scopeModifyPlayback) {
		t.Error("granted scopes were not kept")
	}

	// The callback server exists only during the login.
	waitGone(t, redirect.Host)
}

// waitGone waits until nothing listens on addr any more.
func waitGone(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			return
		}
		conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("the callback server on %s is still listening after the login", addr)
		}
		// The server is shutting down; let it.
		<-time.After(10 * time.Millisecond)
	}
}

func TestLoginRejectsAWrongState(t *testing.T) {
	a := newAuthServer(t)
	a.auth.redirectPort = 0
	ctx := testContext(t)
	login, err := a.auth.startLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Somebody other than Spotify calls the callback with a code of theirs.
	resp, err := browser().Get(login.RedirectURI + "?code=stolen&state=guess")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
	if err := login.Wait(ctx); !errors.Is(err, ErrStateMismatch) {
		t.Fatalf("login = %v, want ErrStateMismatch", err)
	}
	if n := len(a.tokenForms()); n != 0 {
		t.Errorf("%d token requests: the code must not be exchanged", n)
	}
	if stored, _ := a.store.Load(ctx); stored != nil {
		t.Error("a token was stored")
	}
}

func TestLoginDeclined(t *testing.T) {
	a := newAuthServer(t)
	a.auth.redirectPort = 0
	a.decline = true
	ctx := testContext(t)
	login, err := a.auth.startLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := browser().Get(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(page), "did not finish") {
		t.Errorf("page = %s", page)
	}
	if err := login.Wait(ctx); !errors.Is(err, ErrLoginDenied) {
		t.Fatalf("login = %v, want ErrLoginDenied", err)
	}
}

func TestLoginIgnoresStrayRequestsAndForeignHosts(t *testing.T) {
	a := newAuthServer(t)
	a.auth.redirectPort = 0
	ctx := testContext(t)
	login, err := a.auth.startLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	base := strings.TrimSuffix(login.RedirectURI, "/callback")

	status := func(req *http.Request) int {
		t.Helper()
		resp, err := browser().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	get := func(u string) *http.Request {
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		return req
	}
	if s := status(get(base + "/")); s != http.StatusNotFound {
		t.Errorf("GET / = %d, want 404", s)
	}
	if s := status(get(base + "/callback")); s != http.StatusBadRequest {
		t.Errorf("GET /callback without parameters = %d, want 400", s)
	}
	post, _ := http.NewRequest(http.MethodPost, base+"/callback?code=x&state=y", nil)
	if s := status(post); s != http.StatusMethodNotAllowed {
		t.Errorf("POST /callback = %d, want 405", s)
	}
	// A page on another site that points a host name at 127.0.0.1.
	rebound := get(base + "/callback?code=x&state=y")
	rebound.Host = "evil.example:" + strings.Split(base, ":")[2]
	if s := status(rebound); s != http.StatusBadRequest {
		t.Errorf("foreign Host = %d, want 400", s)
	}
	select {
	case <-login.Done():
		t.Fatalf("a stray request ended the login: %v", login.Err())
	default:
	}

	// The real answer still works afterwards.
	resp, err := browser().Get(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if err := login.Wait(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}
}

func TestLoginFallsBackToAFreePortWhenTheRegisteredOneIsTaken(t *testing.T) {
	a := newAuthServer(t)
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	taken := busy.Addr().(*net.TCPAddr).Port
	a.auth.redirectPort = taken

	ctx := testContext(t)
	login, err := a.auth.startLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(login.RedirectURI)
	if u.Port() == strconv.Itoa(taken) || u.Hostname() != "127.0.0.1" || u.Path != RedirectPath {
		t.Fatalf("redirect URI = %q", login.RedirectURI)
	}
	resp, err := browser().Get(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if err := login.Wait(ctx); err != nil {
		t.Fatalf("login on the fallback port: %v", err)
	}
}

func TestLoginUsesTheRegisteredPortWhenItIsFree(t *testing.T) {
	a := newAuthServer(t)
	free, err := freeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	a.auth.redirectPort = free
	login, err := a.auth.startLogin(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	defer login.Cancel()
	if want := "http://127.0.0.1:" + strconv.Itoa(free) + "/callback"; login.RedirectURI != want {
		t.Errorf("redirect URI = %q, want %q", login.RedirectURI, want)
	}
}

func TestLoginCancelAndTimeoutCloseTheServer(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		a := newAuthServer(t)
		a.auth.redirectPort = 0
		login, err := a.auth.startLogin(testContext(t))
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(login.RedirectURI)
		login.Cancel()
		if err := login.Wait(testContext(t)); !errors.Is(err, ErrLoginCancelled) {
			t.Fatalf("login = %v, want ErrLoginCancelled", err)
		}
		waitGone(t, u.Host)
	})
	t.Run("context ends", func(t *testing.T) {
		a := newAuthServer(t)
		a.auth.redirectPort = 0
		login, err := a.auth.startLogin(testContext(t))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := login.Wait(ctx); !errors.Is(err, ErrLoginCancelled) {
			t.Fatalf("login = %v, want ErrLoginCancelled", err)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		a := newAuthServer(t)
		a.auth.redirectPort = 0
		a.auth.loginTimeout = 50 * time.Millisecond
		login, err := a.auth.startLogin(testContext(t))
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(login.RedirectURI)
		if err := login.Wait(testContext(t)); !errors.Is(err, ErrLoginCancelled) {
			t.Fatalf("login = %v, want ErrLoginCancelled", err)
		}
		waitGone(t, u.Host)
	})
	t.Run("a second login replaces the first", func(t *testing.T) {
		a := newAuthServer(t)
		a.auth.redirectPort = 0
		first, err := a.auth.startLogin(testContext(t))
		if err != nil {
			t.Fatal(err)
		}
		second, err := a.auth.startLogin(testContext(t))
		if err != nil {
			t.Fatal(err)
		}
		defer second.Cancel()
		if err := first.Wait(testContext(t)); !errors.Is(err, ErrLoginCancelled) {
			t.Fatalf("first login = %v, want ErrLoginCancelled", err)
		}
	})
}

func TestLoginNeedsAClientID(t *testing.T) {
	a := newAuthServer(t)
	a.auth.clientID = ""
	if _, err := a.auth.startLogin(testContext(t)); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
}

func TestRegisteredRedirectURI(t *testing.T) {
	u, err := url.Parse(RedirectURI)
	if err != nil {
		t.Fatal(err)
	}
	// Spotify's rules for loopback redirect URIs: http, the explicit IP (not
	// "localhost"), and a port.
	if u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() != strconv.Itoa(RedirectPort) || u.Path != RedirectPath {
		t.Errorf("RedirectURI = %q", RedirectURI)
	}
}

func TestPKCEValues(t *testing.T) {
	// The example of RFC 7636, appendix B.
	if got := challengeS256("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Errorf("challenge = %q", got)
	}
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		v, err := newVerifier()
		if err != nil {
			t.Fatal(err)
		}
		if len(v) < 43 || len(v) > 128 || strings.Trim(v, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~") != "" {
			t.Fatalf("verifier %q is outside what RFC 7636 allows", v)
		}
		if seen[v] {
			t.Fatal("verifier repeated")
		}
		seen[v] = true
	}
}
