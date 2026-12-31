package spotify

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Endpoints are the Spotify addresses Flow talks to. The zero value means
// Spotify's real ones; tests point them at local fake servers.
type Endpoints struct {
	AuthorizeURL string // default https://accounts.spotify.com/authorize
	TokenURL     string // default https://accounts.spotify.com/api/token
	APIBaseURL   string // default https://api.spotify.com/v1
}

func (e Endpoints) withDefaults() Endpoints {
	if e.AuthorizeURL == "" {
		e.AuthorizeURL = "https://accounts.spotify.com/authorize"
	}
	if e.TokenURL == "" {
		e.TokenURL = "https://accounts.spotify.com/api/token"
	}
	if e.APIBaseURL == "" {
		e.APIBaseURL = "https://api.spotify.com/v1"
	}
	e.APIBaseURL = strings.TrimRight(e.APIBaseURL, "/")
	return e
}

const (
	// RedirectPort is the port in the redirect URI the user registers.
	RedirectPort = 19836
	// RedirectPath is the path of the redirect URI. Spotify matches it
	// exactly; the port may differ on a loopback address in a PKCE request.
	RedirectPath = "/callback"
	// RedirectURI is the redirect URI every user must register for their
	// client ID in the Spotify Developer Dashboard, character for character.
	// Spotify does not accept "localhost", only the explicit loopback IP.
	RedirectURI = "http://127.0.0.1:19836/callback"
)

// Scopes are the permissions Flow always asks for (the Spotify app as the
// player needs one more, see scopeReadPlayback):
//
//   - user-library-read: saved albums and Liked Songs
//   - playlist-read-private: the user's playlists and their items
//   - playlist-read-collaborative: so collaborative playlists are in that list too
//   - user-modify-playback-state: start an album or playlist at a chosen
//     track on the Soloist device (the Soloist socket cannot), which is also
//     the only documented check that the account is Premium
//
// user-read-private and user-read-email are deliberately absent: on the
// Personal tier they return nothing.
var Scopes = []string{
	"user-library-read",
	"playlist-read-private",
	"playlist-read-collaborative",
	"user-modify-playback-state",
}

const (
	scopeModifyPlayback = "user-modify-playback-state"
	// scopeReadPlayback is asked for only when the Spotify app is the player:
	// finding this computer among the account's devices, and seeing what
	// plays, need it. Soloist does not.
	scopeReadPlayback = "user-read-playback-state"
)

// scopesFor is what a sign-in asks for.
func scopesFor(appPlayer bool) []string {
	out := append([]string(nil), Scopes...)
	if appPlayer {
		out = append(out, scopeReadPlayback)
	}
	return out
}

// refreshSkew is how long before its expiry an access token is renewed, so
// a request does not fail on a token that dies in flight.
const refreshSkew = 60 * time.Second

// authenticator owns the user's token: sign-in with PKCE, storage, refresh.
type authenticator struct {
	endpoints    Endpoints
	http         *http.Client
	store        TokenStore
	now          func() time.Time
	log          *slog.Logger
	loginTimeout time.Duration
	redirectPort int
	onChange     func() // called, without locks held, whenever the sign-in state changes

	mu         sync.Mutex
	clientID   string
	appPlayer  bool // the Spotify app is the player, so sign-ins ask for its scope too
	token      *Token
	loaded     bool
	needReauth bool
	storeErr   error  // the keychain could not be read or written
	session    uint64 // bumped by sign-in and sign-out so a late refresh cannot bring a token back
	refreshing *refreshCall
	login      *Login
	closed     bool
}

type refreshCall struct {
	done  chan struct{}
	token string
	err   error
}

func (a *authenticator) changed() {
	if a.onChange != nil {
		a.onChange()
	}
}

// setClientID sets the client ID. A token issued to another client ID is
// useless and is removed.
func (a *authenticator) setClientID(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	a.mu.Lock()
	if a.clientID == id {
		a.mu.Unlock()
		return nil
	}
	a.clientID = id
	a.needReauth = false
	stale := a.token != nil && a.token.ClientID != id
	if stale {
		a.token = nil
		a.session++
	}
	login := a.login
	a.login = nil
	a.mu.Unlock()
	if login != nil {
		login.Cancel()
	}
	var err error
	if stale {
		err = a.store.Delete(ctx)
	}
	a.changed()
	return err
}

// load reads the stored token once.
func (a *authenticator) load(ctx context.Context) error {
	a.mu.Lock()
	if a.loaded {
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()

	t, err := a.store.Load(ctx)

	a.mu.Lock()
	if a.loaded {
		a.mu.Unlock()
		return nil
	}
	a.storeErr = err
	if err != nil {
		a.mu.Unlock()
		return err
	}
	a.loaded = true
	mismatch := false
	if t != nil {
		if a.clientID == "" || t.ClientID == a.clientID {
			a.token = t
		} else {
			mismatch = true
		}
	}
	a.mu.Unlock()
	if mismatch {
		_ = a.store.Delete(ctx)
	}
	a.changed()
	return nil
}

// authState is a snapshot for the status.
type authState struct {
	clientID      string
	hasToken      bool
	needReauth    bool
	storeErr      error
	scope         string
	refreshExpiry time.Time
	// canReadPlayback: the token carries what the app player needs.
	canReadPlayback bool
}

func (a *authenticator) state() authState {
	readable := a.hasScope(scopeReadPlayback) && a.hasScope(scopeModifyPlayback)
	a.mu.Lock()
	defer a.mu.Unlock()
	s := authState{canReadPlayback: readable, clientID: a.clientID, needReauth: a.needReauth, storeErr: a.storeErr}
	if a.token != nil {
		s.hasToken = true
		s.scope = a.token.Scope
		s.refreshExpiry = a.token.RefreshExpiry()
	}
	return s
}

// hasScope reports whether Spotify granted the scope to the current token.
func (a *authenticator) hasScope(scope string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token == nil {
		return false
	}
	for _, s := range strings.Fields(a.token.Scope) {
		if s == scope {
			return true
		}
	}
	return false
}

// setAppPlayer says whether the next sign-in asks for the app player's scope.
func (a *authenticator) setAppPlayer(on bool) {
	a.mu.Lock()
	a.appPlayer = on
	a.mu.Unlock()
}

// accessToken returns a token that is valid now, refreshing it first when
// it is about to expire.
func (a *authenticator) accessToken(ctx context.Context) (string, error) {
	if err := a.load(ctx); err != nil {
		return "", err
	}
	a.mu.Lock()
	switch {
	case a.clientID == "":
		a.mu.Unlock()
		return "", ErrNotConfigured
	case a.token == nil:
		a.mu.Unlock()
		return "", ErrNotLoggedIn
	case a.needReauth:
		a.mu.Unlock()
		return "", ErrReauthRequired
	}
	tok := a.token.AccessToken
	fresh := a.now().Add(refreshSkew).Before(a.token.Expiry)
	a.mu.Unlock()
	if fresh {
		return tok, nil
	}
	return a.refresh(ctx, tok)
}

// refresh renews the access token. used is the token the caller holds:
// when another caller has already replaced it, that newer token is returned
// and no request is made. Concurrent callers share one request.
func (a *authenticator) refresh(ctx context.Context, used string) (string, error) {
	a.mu.Lock()
	switch {
	case a.token == nil:
		a.mu.Unlock()
		return "", ErrNotLoggedIn
	case a.needReauth:
		a.mu.Unlock()
		return "", ErrReauthRequired
	case a.token.AccessToken != used:
		tok := a.token.AccessToken
		a.mu.Unlock()
		return tok, nil
	}
	call := a.refreshing
	if call == nil {
		call = &refreshCall{done: make(chan struct{})}
		a.refreshing = call
		go a.runRefresh(call, *a.token, a.session)
	}
	a.mu.Unlock()

	select {
	case <-call.done:
		return call.token, call.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// runRefresh does the one refresh request. It has its own deadline because
// several callers with different contexts wait on it.
func (a *authenticator) runRefresh(call *refreshCall, old Token, session uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {old.RefreshToken},
		"client_id":     {old.ClientID},
	}
	resp, err := a.postToken(ctx, form)

	a.mu.Lock()
	a.refreshing = nil
	var save *Token
	var drop bool
	switch {
	case a.session != session:
		// A sign-out or a new sign-in happened meanwhile and wins.
		if a.token != nil {
			call.token = a.token.AccessToken
		} else {
			call.err = ErrNotLoggedIn
		}
	case err == nil:
		t := old
		t.AccessToken = resp.AccessToken
		if resp.RefreshToken != "" {
			// A new refresh token replaces the old one, which stops working.
			t.RefreshToken = resp.RefreshToken
		}
		if resp.Scope != "" {
			t.Scope = resp.Scope
		}
		t.Expiry = a.now().Add(time.Duration(resp.ExpiresIn) * time.Second)
		a.token = &t
		save = &t
		call.token = t.AccessToken
	case errors.Is(err, ErrReauthRequired):
		// invalid_grant: expired, revoked or already replaced. Only a new
		// sign-in helps, so the dead token is removed and the status says why.
		a.token = nil
		a.needReauth = true
		a.session++
		drop = true
		call.err = err
	default:
		// Network trouble, 429, 5xx or a wrong client ID: the refresh token
		// may still be good, so it stays.
		call.err = err
	}
	a.mu.Unlock()

	if save != nil {
		if serr := a.save(ctx, save); serr != nil {
			a.log.Warn("spotify: could not store the renewed token", "error", serr)
		}
	}
	if drop {
		if derr := a.store.Delete(ctx); derr != nil {
			a.log.Warn("spotify: could not remove the expired token", "error", derr)
		}
	}
	close(call.done)
	if save != nil || drop {
		a.changed()
	}
}

// save stores the token and remembers whether that worked, for the status.
func (a *authenticator) save(ctx context.Context, t *Token) error {
	err := a.store.Save(ctx, t)
	a.mu.Lock()
	a.storeErr = err
	a.mu.Unlock()
	return err
}

// markRejected records that Spotify answered 401 twice, also with a fresh
// token. The documentation says to stop and ask the user to sign in again.
func (a *authenticator) markRejected() {
	a.mu.Lock()
	was := a.needReauth
	a.needReauth = a.token != nil
	a.mu.Unlock()
	if !was {
		a.changed()
	}
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
}

type tokenError struct {
	Error       string `json:"error"`
	Description string `json:"error_description"`
}

// postToken sends one request to the token endpoint. No client secret and
// no Authorization header: PKCE identifies the app by client_id alone.
func (a *authenticator) postToken(ctx context.Context, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoints.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("spotify: token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := a.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("spotify: token request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("spotify: token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var te tokenError
		_ = json.Unmarshal(body, &te)
		switch te.Error {
		case "invalid_grant":
			return nil, fmt.Errorf("%w (%s)", ErrReauthRequired, te.Error)
		case "invalid_client":
			return nil, fmt.Errorf("%w (%s)", ErrInvalidClient, te.Error)
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			return nil, &RateLimitError{RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
		}
		return nil, fmt.Errorf("spotify: token endpoint answered %d %s", resp.StatusCode, te.Error)
	}
	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("spotify: token response: %w", err)
	}
	if tr.AccessToken == "" {
		return nil, errors.New("spotify: token response has no access token")
	}
	return &tr, nil
}

// parseRetryAfter reads a Retry-After header given in seconds.
func parseRetryAfter(v string) time.Duration {
	n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || n < 0 {
		return 0
	}
	return time.Duration(n * float64(time.Second))
}

// Login is one sign-in attempt. The interface opens URL in the system
// browser and waits; the local callback server lives only as long as the
// attempt.
type Login struct {
	// URL is Spotify's authorization page for this attempt.
	URL string
	// RedirectURI is the address Spotify sends the browser back to. Its path
	// is the registered one; its port may differ, which Spotify allows for
	// loopback addresses in PKCE requests.
	RedirectURI string

	done   chan struct{}
	once   sync.Once
	err    error
	cancel context.CancelFunc
}

// Wait blocks until the user finishes or declines on Spotify's page, the
// attempt times out, or ctx ends (which cancels the attempt).
func (l *Login) Wait(ctx context.Context) error {
	select {
	case <-l.done:
		return l.err
	case <-ctx.Done():
		l.finish(ErrLoginCancelled)
		<-l.done
		return l.err
	}
}

// Done is closed when the attempt is over.
func (l *Login) Done() <-chan struct{} { return l.done }

// Err is the outcome once Done is closed: nil means signed in.
func (l *Login) Err() error {
	select {
	case <-l.done:
		return l.err
	default:
		return nil
	}
}

// Cancel ends the attempt and closes the callback server.
func (l *Login) Cancel() { l.finish(ErrLoginCancelled) }

func (l *Login) finish(err error) {
	l.once.Do(func() {
		l.err = err
		close(l.done)
		l.cancel()
	})
}

// startLogin begins a sign-in: it opens the callback server on the loopback
// address and returns the page to open. Any earlier attempt is cancelled.
func (a *authenticator) startLogin(ctx context.Context) (*Login, error) {
	if err := a.load(ctx); err != nil {
		a.log.Warn("spotify: could not read the token store before sign-in", "error", err)
	}
	a.mu.Lock()
	clientID := a.clientID
	scopes := strings.Join(scopesFor(a.appPlayer), " ")
	prev := a.login
	a.login = nil
	closed := a.closed
	a.mu.Unlock()
	if prev != nil {
		prev.Cancel()
	}
	if closed {
		return nil, ErrClosed
	}
	if clientID == "" {
		return nil, ErrNotConfigured
	}

	verifier, err := newVerifier()
	if err != nil {
		return nil, err
	}
	state, err := newState()
	if err != nil {
		return nil, err
	}

	// The registered port first: it matches the registered URI exactly. If
	// another program holds it, any free port works, because Spotify accepts
	// any port on a loopback address in a PKCE request when the path matches.
	ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(a.redirectPort)))
	if err != nil {
		ln, err = net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("spotify: cannot open the sign-in callback on 127.0.0.1: %w", err)
		}
	}
	host := ln.Addr().String()
	redirect := "http://" + host + RedirectPath

	q := url.Values{
		"client_id":             {clientID},
		"response_type":         {"code"},
		"redirect_uri":          {redirect},
		"state":                 {state},
		"scope":                 {scopes},
		"code_challenge_method": {"S256"},
		"code_challenge":        {challengeS256(verifier)},
	}
	sep := "?"
	if strings.Contains(a.endpoints.AuthorizeURL, "?") {
		sep = "&"
	}

	lctx, cancel := context.WithTimeout(context.Background(), a.loginTimeout)
	login := &Login{
		URL:         a.endpoints.AuthorizeURL + sep + q.Encode(),
		RedirectURI: redirect,
		done:        make(chan struct{}),
		cancel:      cancel,
	}

	mux := http.NewServeMux()
	mux.HandleFunc(RedirectPath, func(w http.ResponseWriter, r *http.Request) {
		a.handleCallback(lctx, w, r, login, host, clientID, redirect, state, verifier, scopes)
	})
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			login.finish(fmt.Errorf("spotify: sign-in callback server: %w", err))
		}
	}()
	go func() {
		select {
		case <-login.done:
		case <-lctx.Done():
			// Timed out: nobody came back from Spotify's page.
			login.finish(ErrLoginCancelled)
		}
		// Shutdown lets the page that is being written reach the browser.
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		if err := srv.Shutdown(sctx); err != nil {
			_ = srv.Close()
		}
		a.mu.Lock()
		if a.login == login {
			a.login = nil
		}
		a.mu.Unlock()
	}()

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		login.Cancel()
		return nil, ErrClosed
	}
	a.login = login
	a.mu.Unlock()
	return login, nil
}

func (a *authenticator) handleCallback(ctx context.Context, w http.ResponseWriter, r *http.Request, login *Login,
	host, clientID, redirect, state, verifier, scopes string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeLoginPage(w, http.StatusMethodNotAllowed, false)
		return
	}
	// A page on another site could make the browser call this address under
	// its own host name (DNS rebinding); only the loopback IP is accepted.
	if r.Host != host {
		writeLoginPage(w, http.StatusBadRequest, false)
		return
	}
	q := r.URL.Query()
	code, oauthErr := q.Get("code"), q.Get("error")
	if code == "" && oauthErr == "" {
		// Not an answer from Spotify at all: ignore it and keep waiting.
		writeLoginPage(w, http.StatusBadRequest, false)
		return
	}
	select {
	case <-login.done:
		writeLoginPage(w, http.StatusGone, false)
		return
	default:
	}
	// The state is checked before anything else is believed, and a mismatch
	// ends the attempt: the stored value is used once, whatever the outcome.
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
		writeLoginPage(w, http.StatusBadRequest, false)
		login.finish(ErrStateMismatch)
		return
	}
	if oauthErr != "" {
		writeLoginPage(w, http.StatusOK, false)
		if oauthErr == "access_denied" {
			login.finish(ErrLoginDenied)
		} else {
			login.finish(fmt.Errorf("spotify: sign-in failed: %s", sanitizeOAuthError(oauthErr)))
		}
		return
	}

	ectx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := a.postToken(ectx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"client_id":     {clientID},
		"code_verifier": {verifier},
	})
	if err != nil {
		if errors.Is(err, ErrReauthRequired) {
			// invalid_grant on a code exchange: the code expired or was used.
			err = fmt.Errorf("spotify: the sign-in code was not accepted, try again: %w", err)
		}
		writeLoginPage(w, http.StatusOK, false)
		login.finish(err)
		return
	}
	if resp.Scope == "" {
		// OAuth leaves the scope out when it is exactly what was asked for.
		resp.Scope = scopes
	}
	now := a.now()
	tok := &Token{
		ClientID:     clientID,
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
		Scope:        resp.Scope,
		Expiry:       now.Add(time.Duration(resp.ExpiresIn) * time.Second),
		AuthorizedAt: now,
	}
	a.mu.Lock()
	if a.clientID != clientID || a.closed {
		a.mu.Unlock()
		writeLoginPage(w, http.StatusOK, false)
		login.finish(ErrLoginCancelled)
		return
	}
	a.token = tok
	a.loaded = true
	a.needReauth = false
	a.session++
	a.mu.Unlock()
	if err := a.save(ectx, tok); err != nil {
		// Signed in for this session; the user will have to sign in again
		// next time, and the status says why.
		a.log.Warn("spotify: could not store the token", "error", err)
	}
	writeLoginPage(w, http.StatusOK, true)
	login.finish(nil)
	a.changed()
}

// sanitizeOAuthError keeps an error code from a URL printable and short.
func sanitizeOAuthError(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 40 {
			break
		}
		if r == '_' || r == '-' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown_error"
	}
	return b.String()
}

// writeLoginPage answers the browser with a small page that loads nothing
// from anywhere and says only whether to go back to Flow.
func writeLoginPage(w http.ResponseWriter, status int, ok bool) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(status)
	msg := "Sign-in did not finish. Close this tab and try again from Flow."
	if ok {
		msg = "You are signed in. Close this tab and go back to Flow."
	}
	_, _ = io.WriteString(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Flow</title>`+
		`<meta name="viewport" content="width=device-width,initial-scale=1">`+
		`<style>body{font:16px system-ui,sans-serif;margin:20vh auto;max-width:28rem;padding:0 1rem;text-align:center}`+
		`@media(prefers-color-scheme:dark){body{background:#111;color:#eee}}</style></head>`+
		`<body><p>`+msg+`</p></body></html>`)
}

// logout forgets the token everywhere. It does not revoke it at Spotify:
// only the user can, on their Spotify account page.
func (a *authenticator) logout(ctx context.Context) error {
	a.mu.Lock()
	a.token = nil
	a.needReauth = false
	a.storeErr = nil
	a.loaded = true
	a.session++
	login := a.login
	a.login = nil
	a.mu.Unlock()
	if login != nil {
		login.Cancel()
	}
	err := a.store.Delete(ctx)
	a.changed()
	return err
}

func (a *authenticator) close() {
	a.mu.Lock()
	a.closed = true
	login := a.login
	a.login = nil
	a.mu.Unlock()
	if login != nil {
		login.Cancel()
	}
}
