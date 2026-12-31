package spotify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/azvyae/flow/internal/core"
)

// Config is what the application gives the Spotify service. The zero value
// works: it stores the token in the OS keychain and talks to Spotify's real
// addresses.
type Config struct {
	// Store keeps the user's token. nil means the OS keychain, falling back
	// to a 0600 file in ConfigDir when the system has no keychain.
	Store TokenStore
	// ConfigDir is where that fallback file may be written. "" means the
	// user's configuration folder plus "flow".
	ConfigDir string
	Logger    *slog.Logger
	// HTTPClient is used for the Web API and the token endpoint.
	HTTPClient *http.Client
	Endpoints  Endpoints
	// UserAgent identifies Flow to the Web API. Default "Flow".
	UserAgent string
	// Manager tunes the Soloist supervisor.
	Manager ManagerConfig
	// LoginTimeout is how long a sign-in may stay open. Default 5 minutes.
	LoginTimeout time.Duration

	// SessionBus is the address of the bus the Spotify app is looked for on
	// (Linux). "" means the user's session bus.
	SessionBus string

	// Test hooks.
	appHost      appHost
	appTiming    *appTiming
	now          func() time.Time
	sleep        func(ctx context.Context, d time.Duration) error
	redirectPort int
}

// Service is the whole Spotify side of Flow: the Web API client, the
// sign-in, the Soloist supervisor and the player, behind one status.
// It is safe for concurrent use. Close must be called before Flow exits,
// so that Soloist does not outlive it.
type Service struct {
	log     *slog.Logger
	auth    *authenticator
	api     *Client
	soloist *Soloist
	player  *Player
	app     *AppPlayer

	reconcileMu sync.Mutex // see reconcile
	playerMu    sync.Mutex // see choosePlayer
	playerMoved chan struct{}

	mu           sync.Mutex
	cfg          core.SpotifyConfig
	opts         Options
	choice       string // "app", "soloist" or "" (undecided)
	mode         string // the one in effect
	user         *core.SpotifyUser
	userErr      error
	fetchingUser bool
	account      int // bumped when the profile is forgotten, so a late answer is dropped
	last         core.SpotifyStatus
	published    bool
	subs         map[*statusSub]struct{}
	closed       bool
}

// New builds the service. Nothing runs until Configure is called.
func New(cfg Config) (*Service, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Manager.Logger == nil {
		cfg.Manager.Logger = cfg.Logger
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	if cfg.sleep == nil {
		cfg.sleep = sleepContext
	}
	if cfg.redirectPort == 0 {
		cfg.redirectPort = RedirectPort
	}
	if cfg.LoginTimeout <= 0 {
		cfg.LoginTimeout = 5 * time.Minute
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "Flow"
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.Store == nil {
		dir := cfg.ConfigDir
		if dir == "" {
			base, err := os.UserConfigDir()
			if err != nil {
				return nil, fmt.Errorf("spotify: no configuration folder: %w", err)
			}
			dir = filepath.Join(base, "flow")
		}
		cfg.Store = NewDefaultTokenStore(dir)
	}
	endpoints := cfg.Endpoints.withDefaults()

	s := &Service{log: cfg.Logger, subs: make(map[*statusSub]struct{}), mode: PlayerApp, playerMoved: make(chan struct{}, 1)}
	s.auth = &authenticator{
		endpoints:    endpoints,
		http:         cfg.HTTPClient,
		store:        cfg.Store,
		now:          cfg.now,
		log:          cfg.Logger,
		loginTimeout: cfg.LoginTimeout,
		redirectPort: cfg.redirectPort,
		onChange:     s.authChanged,
	}
	s.api = &Client{
		auth:      s.auth,
		http:      cfg.HTTPClient,
		base:      endpoints.APIBaseURL,
		cache:     newMemCache(256),
		now:       cfg.now,
		sleep:     cfg.sleep,
		log:       cfg.Logger,
		userAgent: cfg.UserAgent,
		sem:       make(chan struct{}, 2),
		inflight:  make(map[string]*inflightCall),
	}
	s.soloist = NewSoloist(cfg.Manager)
	s.player = newPlayer(s.soloist, s.api, s.auth, cfg.Logger)
	s.player.mu.Lock()
	s.player.onPremium = s.publish
	s.player.mu.Unlock()
	s.soloist.onStatus(s.publish)
	s.auth.appPlayer = true
	s.app = newAppPlayer(s.api, s.auth, cfg.Logger)
	s.app.bus, s.app.premium, s.app.setPremium, s.app.onStatus = cfg.SessionBus, s.player.Premium, s.player.setPremium, s.publish
	if cfg.appHost != nil {
		s.app.host = cfg.appHost
	}
	if cfg.appTiming != nil {
		s.app.timing = *cfg.appTiming
	}
	return s, nil
}

// API returns the Web API client.
func (s *Service) API() *Client { return s.api }

// Player returns the player on the Soloist device. See PlayerMode for which
// of the two players is in effect.
func (s *Service) Player() *Player { return s.player }

// AppPlayer returns the player that controls the user's Spotify app.
func (s *Service) AppPlayer() *AppPlayer { return s.app }

// PlayerMode says which player is in effect: PlayerApp or PlayerSoloist.
func (s *Service) PlayerMode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mode
}

// PlayerMoved receives a value after the player in effect has changed.
func (s *Service) PlayerMoved() <-chan struct{} { return s.playerMoved }

// SetPlayer applies the user's choice of player. "" leaves it to Flow:
// Soloist when one is set up, else the Spotify app.
func (s *Service) SetPlayer(choice string) {
	s.mu.Lock()
	s.choice = choice
	s.mu.Unlock()
	s.choosePlayer()
	s.reconcile()
	s.publish()
}

// choosePlayer works out which player is in effect. The old one is paused
// before the new one takes over, so the two are never heard together.
func (s *Service) choosePlayer() {
	s.playerMu.Lock()
	defer s.playerMu.Unlock()
	s.mu.Lock()
	next, old := s.choice, s.mode
	if next == "" {
		next = PlayerApp
		if s.cfg.SoloistPath != "" {
			next = PlayerSoloist
		}
	}
	s.mu.Unlock()
	if next == old {
		return
	}
	var playing core.PlaybackStatus
	pause := s.player.Pause
	if old == PlayerApp {
		playing, pause = s.app.State().Status, s.app.Pause
	} else {
		playing = s.player.State().Status
	}
	if playing == core.StatusPlaying || playing == core.StatusBuffering {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := pause(ctx); err != nil {
			s.log.Warn("spotify: could not pause the old player", "player", old, "error", logReason(err))
		}
		cancel()
	}
	s.mu.Lock()
	s.mode = next
	s.mu.Unlock()
	s.auth.setAppPlayer(next == PlayerApp)
	select {
	case s.playerMoved <- struct{}{}:
	default:
	}
}

// Soloist returns the Soloist supervisor, for its events and its raw
// commands.
func (s *Service) Soloist() *Soloist { return s.soloist }

// Configure applies the user's settings and returns the new status. It is
// also what starts the service: the first call reads the stored token and,
// when the user is signed in, starts Soloist.
//
// A different client ID signs the user out, because a token belongs to the
// client ID it was issued to. A different Soloist path or device name
// restarts Soloist.
func (s *Service) Configure(ctx context.Context, cfg core.SpotifyConfig) core.SpotifyStatus {
	cfg.ClientID = strings.TrimSpace(cfg.ClientID)
	cfg.SoloistPath = strings.TrimSpace(cfg.SoloistPath)
	cfg.DeviceName = cleanDeviceName(cfg.DeviceName)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return s.Status()
	}
	clientChanged := cfg.ClientID != s.cfg.ClientID
	s.cfg = cfg
	s.opts.DeviceName = cfg.DeviceName
	opts := s.opts
	if clientChanged {
		s.forgetUserLocked()
	}
	s.mu.Unlock()

	if clientChanged {
		s.api.reset()
		s.player.forgetAccount()
	}
	if err := s.auth.setClientID(ctx, cfg.ClientID); err != nil {
		s.log.Warn("spotify: could not remove the old token", "error", err)
	}
	if err := s.auth.load(ctx); err != nil {
		s.log.Warn("spotify: could not read the token store", "error", err)
	}
	s.choosePlayer()
	s.soloist.Configure(cfg.SoloistPath, opts)
	// Show the version and the expiry during setup, before Soloist runs.
	ictx, cancel := context.WithTimeout(ctx, 15*time.Second)
	_, _ = s.soloist.Inspect(ictx)
	cancel()
	s.reconcile()
	s.publish()
	return s.Status()
}

// SetOptions changes Soloist's start-up options (output device, exclusive
// mode, normalization). An empty DeviceName keeps the configured one.
// Soloist is restarted when something changed.
func (s *Service) SetOptions(opts Options) {
	s.mu.Lock()
	if cleanDeviceName(opts.DeviceName) == "" {
		opts.DeviceName = s.cfg.DeviceName
	}
	s.opts = opts
	path := s.cfg.SoloistPath
	s.mu.Unlock()
	s.soloist.Configure(path, opts)
}

// reconcile runs the player in effect exactly while the user is signed in:
// it is part of the connection to Spotify and goes away with it. Soloist
// does not run while the Spotify app is the player.
//
// It is called from several goroutines (Configure, the sign-in callback, a
// token refresh). The lock makes "read the sign-in state, then start or
// stop" one step, so the last call to finish reflects the latest state.
func (s *Service) reconcile() {
	s.reconcileMu.Lock()
	defer s.reconcileMu.Unlock()
	s.mu.Lock()
	closed, mode := s.closed, s.mode
	s.mu.Unlock()
	if closed {
		return
	}
	st := s.auth.state()
	signedIn := st.clientID != "" && st.hasToken
	s.app.setActive(signedIn && mode == PlayerApp)
	if signedIn && mode == PlayerSoloist {
		s.soloist.Start()
	} else {
		// Not waited for: this runs inside callbacks.
		s.soloist.halt()
	}
	if signedIn {
		s.fetchUser()
	}
}

// authChanged is called by the authenticator when the sign-in state moved.
func (s *Service) authChanged() {
	if !s.auth.state().hasToken {
		s.mu.Lock()
		s.forgetUserLocked()
		s.mu.Unlock()
	}
	s.reconcile()
	s.publish()
}

func (s *Service) forgetUserLocked() {
	s.user, s.userErr, s.fetchingUser = nil, nil, false
	s.account++
}

// fetchUser reads the profile once per sign-in, in the background.
func (s *Service) fetchUser() {
	s.mu.Lock()
	if s.user != nil || s.fetchingUser || s.closed {
		s.mu.Unlock()
		return
	}
	s.fetchingUser = true
	account := s.account
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		u, err := s.api.Me(ctx)
		s.mu.Lock()
		if s.account != account {
			s.mu.Unlock()
			return
		}
		s.fetchingUser = false
		if err == nil {
			s.user, s.userErr = &u, nil
		} else {
			s.userErr = err
		}
		s.mu.Unlock()
		if err == nil {
			s.player.SetProduct(u.Product)
		}
		s.publish()
	}()
}

// StartLogin begins a sign-in and returns it. The caller opens Login.URL in
// the system browser and waits on it; see Login.
func (s *Service) StartLogin(ctx context.Context) (*Login, error) {
	return s.auth.startLogin(ctx)
}

// Login signs the user in: it starts a sign-in, hands Spotify's page to
// open (for example the application's "open URL" function), and waits
// until the user is done, declines, ctx ends or the sign-in times out.
func (s *Service) Login(ctx context.Context, open func(url string) error) error {
	l, err := s.auth.startLogin(ctx)
	if err != nil {
		return err
	}
	if open != nil {
		if err := open(l.URL); err != nil {
			l.Cancel()
			return fmt.Errorf("spotify: could not open the browser: %w", err)
		}
	}
	return l.Wait(ctx)
}

// Logout disconnects Flow from the user's Spotify account: the token is
// deleted from the keychain, everything remembered from Spotify is dropped,
// and Soloist is stopped. This is the "disconnect" the Developer Terms
// require to be one step away.
//
// Two things stay outside Flow's reach and the interface should say so:
// the approval itself is removed at https://www.spotify.com/account/apps/ ,
// and the Soloist device keeps its own Spotify Connect session in Soloist's
// data directory until it is paired again or that directory is deleted.
func (s *Service) Logout(ctx context.Context) error {
	err := s.auth.logout(ctx)
	s.api.reset()
	s.player.forgetAccount()
	s.mu.Lock()
	s.forgetUserLocked()
	s.mu.Unlock()
	if serr := s.soloist.Stop(ctx); err == nil {
		err = serr
	}
	s.publish()
	return err
}

// SetupSoloistAPIKey saves the user's Soloist API key through Soloist's own
// "setup-api-key" command. See Soloist.SetupAPIKey.
func (s *Service) SetupSoloistAPIKey(ctx context.Context, key string) error {
	return s.soloist.SetupAPIKey(ctx, key)
}

// RetrySoloist starts Soloist again after it gave up or after the user
// replaced an expired build.
func (s *Service) RetrySoloist() {
	s.soloist.Restart()
	s.reconcile() // also asks for the profile again when that had failed
}

// Close stops Soloist and its process group, ends any sign-in and closes
// the notification channels.
func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	subs := s.subs
	s.subs = map[*statusSub]struct{}{}
	s.mu.Unlock()
	s.auth.close()
	s.player.Close()
	s.app.Close()
	err := s.soloist.Close()
	for sub := range subs {
		sub.close()
	}
	return err
}

// StatusDetail is what core.SpotifyStatus has no field for.
type StatusDetail struct {
	// TokenStorage is StoreKeychain, or StoreFile when the system has no
	// keychain and the token is in a file only the user can read.
	TokenStorage string
	// RefreshExpiresAt is when the sign-in runs out (180 days after the user
	// approved) and has to be repeated; zero when not signed in.
	RefreshExpiresAt time.Time
	// ErrorCode names the problem in Status().Error for the interface:
	// "", keychain, reauth_required, invalid_client, not_allowlisted, quota_exceeded,
	// premium_required, app_not_found, soloist_not_found, soloist_expired, soloist_failed.
	ErrorCode string
	// Soloist is the supervisor's own snapshot.
	Soloist SoloistStatus
	// Premium is what is known about the account's subscription.
	Premium PremiumState
	// RedirectURI is the address the user must register for their client ID.
	RedirectURI string
	// Scopes are the permissions Flow asks for.
	Scopes []string
}

// Detail returns the extra status.
func (s *Service) Detail() StatusDetail {
	_, code := s.compute()
	return StatusDetail{
		TokenStorage:     s.auth.store.Kind(),
		RefreshExpiresAt: s.auth.state().refreshExpiry,
		ErrorCode:        code,
		Soloist:          s.soloist.Status(),
		Premium:          s.player.Premium(),
		RedirectURI:      RedirectURI,
		Scopes:           scopesFor(s.PlayerMode() == PlayerApp),
	}
}

// Status returns the current status.
func (s *Service) Status() core.SpotifyStatus {
	st, _ := s.compute()
	return st
}

func (s *Service) compute() (core.SpotifyStatus, string) {
	a := s.auth.state()
	so := s.soloist.Status()
	premium := s.player.Premium()

	s.mu.Lock()
	cfg, mode := s.cfg, s.mode
	userErr := s.userErr
	var user *core.SpotifyUser
	if s.user != nil {
		u := *s.user
		user = &u
	}
	s.mu.Unlock()

	st := core.SpotifyStatus{
		Configured:       a.clientID != "",
		ClientID:         a.clientID,
		Player:           mode,
		NeedsConsent:     mode == PlayerApp && a.hasToken && !a.needReauth && !a.canReadPlayback,
		SoloistPath:      cfg.SoloistPath,
		SoloistFound:     so.Found,
		SoloistVersion:   so.Info.Version,
		SoloistRunning:   so.Running,
		LoggedIn:         a.hasToken && !a.needReauth,
		User:             user,
		DeviceName:       so.DeviceName,
		DeviceLoggedIn:   so.LoggedIn,
		DeviceActive:     so.Active,
		SoloistExpiresAt: 0,
	}
	if mode == PlayerApp {
		st.AppFound, st.AppRunning = s.app.presence()
	}
	if so.Path != "" {
		st.SoloistPath = so.Path
	}
	if !so.Info.ExpiresAt.IsZero() {
		st.SoloistExpiresAt = so.Info.ExpiresAt.UnixMilli()
	}
	if st.DeviceName == "" {
		st.DeviceName = Options{DeviceName: cfg.DeviceName}.deviceName()
	}

	// The Personal tier leaves the subscription out of the profile. What the
	// first playback showed fills the gap.
	if user != nil && user.Product == "" {
		switch premium {
		case PremiumVerified:
			user.Product = "premium"
		case PremiumMissing:
			user.Product = "free"
		}
	}

	// One sentence for the interface: the first problem that stops the user,
	// in the order they would have to fix them.
	var rl *RateLimitError
	code := ""
	switch {
	case !st.Configured:
	case a.needReauth:
		code, st.Error = "reauth_required", "Your Spotify sign-in has expired. Sign in again."
	case errors.Is(userErr, ErrInvalidClient):
		code, st.Error = "invalid_client", "Spotify does not accept this client ID. Check it in the Spotify Developer Dashboard."
	case errors.Is(userErr, ErrNotAllowlisted):
		code, st.Error = "not_allowlisted", "This Spotify account is not on the user list of the client ID. Add it under User Management in the Spotify Developer Dashboard."
	case errors.As(userErr, &rl) && rl.Quota:
		code, st.Error = "quota_exceeded", "Spotify is temporarily unavailable: the request quota of this client ID is used up. Try again later."
	case premium == PremiumMissing:
		code, st.Error = "premium_required", "Spotify playback needs Spotify Premium."
	case mode == PlayerApp && a.hasToken && !st.AppFound:
		code, st.Error = "app_not_found", "The Spotify app was not found. Install it from Spotify and sign in there."
	case mode == PlayerSoloist && so.State == SoloistExpired:
		code, st.Error = "soloist_expired", "This Soloist build has expired (builds work for 90 days). Download the current build from Spotify and replace the file."
	case mode == PlayerSoloist && so.State == SoloistNotFound:
		code, st.Error = "soloist_not_found", "Soloist was not found. Download it from Spotify and choose the file."
	case mode == PlayerSoloist && so.State == SoloistFailed && so.Err != nil:
		code, st.Error = "soloist_failed", soloistFailure(so.Err)
	case mode == PlayerSoloist && !so.Found && so.Err != nil && errors.Is(so.Err, ErrSoloistInvalid):
		code, st.Error = "soloist_failed", soloistFailure(so.Err)
	case mode == PlayerSoloist && errors.Is(so.InspectErr, ErrSoloistExpired):
		code, st.Error = "soloist_expired", "This Soloist build has expired (builds work for 90 days). Download the current build from Spotify and replace the file."
	case mode == PlayerSoloist && errors.Is(so.InspectErr, ErrSoloistInvalid):
		code, st.Error = "soloist_failed", soloistFailure(so.InspectErr)
	case a.storeErr != nil && a.hasToken:
		code, st.Error = "keychain", "Flow could not save your Spotify sign-in in the system keychain, so you will have to sign in again next time."
	case a.storeErr != nil:
		code, st.Error = "keychain", "Flow could not read your Spotify sign-in from the system keychain. Unlock the keychain and restart Flow, or sign in again."
	}
	return st, code
}

// soloistFailure words a Soloist failure for the user, with the last lines
// Soloist printed, which usually say what is wrong (for example a missing
// API key).
func soloistFailure(err error) string {
	var xe *ExitError
	if errors.As(err, &xe) {
		msg := fmt.Sprintf("Soloist stopped (exit code %d).", xe.Code)
		if xe.Output != "" {
			msg += " It said: " + xe.Output
		}
		return msg
	}
	return "Soloist could not be started: " + strings.TrimPrefix(err.Error(), "spotify: ")
}

// publish recomputes the status and, when it changed, hands it to the
// subscribers.
func (s *Service) publish() {
	st, _ := s.compute()
	s.mu.Lock()
	if s.closed || (s.published && reflect.DeepEqual(st, s.last)) {
		s.mu.Unlock()
		return
	}
	s.last, s.published = st, true
	subs := make([]*statusSub, 0, len(s.subs))
	for sub := range s.subs {
		subs = append(subs, sub)
	}
	s.mu.Unlock()
	for _, sub := range subs {
		sub.put(st)
	}
}

// StatusChanges returns a channel that receives the status whenever it
// changes, and a function that ends the subscription. A reader that falls
// behind gets the latest status, not every one in between.
func (s *Service) StatusChanges() (<-chan core.SpotifyStatus, func()) {
	sub := &statusSub{ch: make(chan core.SpotifyStatus, 1)}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		sub.close()
		return sub.ch, func() {}
	}
	s.subs[sub] = struct{}{}
	s.mu.Unlock()
	return sub.ch, func() {
		s.mu.Lock()
		delete(s.subs, sub)
		s.mu.Unlock()
		sub.close()
	}
}

// statusSub is a one-slot mailbox: a new status replaces an unread one.
type statusSub struct {
	mu     sync.Mutex
	ch     chan core.SpotifyStatus
	closed bool
}

func (s *statusSub) put(st core.SpotifyStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	for {
		select {
		case s.ch <- st:
			return
		default:
		}
		select {
		case <-s.ch:
		default:
		}
	}
}

func (s *statusSub) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.ch)
	}
}
