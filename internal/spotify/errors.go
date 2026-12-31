package spotify

import (
	"errors"
	"fmt"
	"time"
)

// Errors callers can test for with errors.Is.
var (
	// ErrNotConfigured means no client ID has been saved yet.
	ErrNotConfigured = errors.New("spotify: no client ID is configured")
	// ErrNotLoggedIn means there is no Web API token: the user has to sign in.
	ErrNotLoggedIn = errors.New("spotify: not signed in")
	// ErrReauthRequired means the stored token no longer works (expired after
	// six months, revoked, or rejected twice): the user has to sign in again.
	ErrReauthRequired = errors.New("spotify: the sign-in has expired, sign in again")
	// ErrInvalidClient means Spotify rejected the client ID itself. Signing in
	// again does not help: the client ID in the settings is wrong.
	ErrInvalidClient = errors.New("spotify: Spotify rejected the client ID")
	// ErrNotAllowlisted means the signed-in account is neither the owner of
	// the client ID nor on its User Management list (Personal tier: 5 users).
	ErrNotAllowlisted = errors.New("spotify: this account is not on the user list of the client ID")
	// ErrPremiumRequired means the account is known not to be Premium.
	// Flow plays Spotify for Premium accounts only.
	ErrPremiumRequired = errors.New("spotify: Spotify Premium is required for playback")
	// ErrPlaybackRefused means Spotify answered 403 to a playback command
	// without saying why. The documented causes are, in order of likelihood
	// here: the account is not Premium, or the device does not accept
	// commands.
	ErrPlaybackRefused = errors.New("spotify: Spotify refused playback control for this account")
	// ErrNoActiveDevice means Spotify does not see the Soloist device as the
	// account's active device.
	ErrNoActiveDevice = errors.New("spotify: the Flow device is not the active Spotify device")

	// ErrLoginCancelled means the login was cancelled or timed out.
	ErrLoginCancelled = errors.New("spotify: sign-in was cancelled")
	// ErrLoginDenied means the user declined on Spotify's page.
	ErrLoginDenied = errors.New("spotify: access was declined on Spotify's page")
	// ErrStateMismatch means the callback did not carry the state Flow sent.
	ErrStateMismatch = errors.New("spotify: the sign-in answer did not match the request")

	// ErrSoloistNotFound means no Soloist executable was found.
	ErrSoloistNotFound = errors.New("spotify: Soloist was not found")
	// ErrSoloistInvalid means the file is not a working Soloist executable.
	ErrSoloistInvalid = errors.New("spotify: the file is not a working Soloist executable")
	// ErrSoloistExpired means the build is older than 90 days (exit code 10).
	ErrSoloistExpired = errors.New("spotify: this Soloist build has expired, download a newer one")
	// ErrSoloistNotRunning means there is no live connection to Soloist.
	ErrSoloistNotRunning = errors.New("spotify: Soloist is not running")
	// ErrDeviceNotLoggedIn means Soloist has no Spotify Connect session yet:
	// the user has to pick the device once in the Spotify app.
	ErrDeviceNotLoggedIn = errors.New("spotify: the Flow device is not connected to a Spotify account yet")
	// ErrCommandTimeout means Soloist did not answer a command in time.
	ErrCommandTimeout = errors.New("spotify: Soloist did not answer in time")

	// ErrConsentRequired means the sign-in is from before Flow asked for the
	// permission the Spotify app as a player needs: sign in once more.
	ErrConsentRequired = errors.New("spotify: the sign-in may not read the playback state, sign in again")
	// ErrAppNotFound means the Spotify app is not installed.
	ErrAppNotFound = errors.New("spotify: the Spotify app was not found")
	// ErrAppNotRunning means the Spotify app is closed, or did not come up.
	ErrAppNotRunning = errors.New("spotify: the Spotify app is not running")
	// ErrAppDevice means Spotify does not list this computer's Spotify app
	// among the account's devices.
	ErrAppDevice = errors.New("spotify: the Spotify app on this computer is not among the account's devices")

	// ErrInvalidURI means a value is not a Spotify URI of the expected kind.
	ErrInvalidURI = errors.New("spotify: not a valid Spotify URI")
	// ErrUnsupported means the documented interfaces cannot do what was asked.
	ErrUnsupported = errors.New("spotify: not supported by Spotify's public interfaces")
	// ErrClosed means the service was closed.
	ErrClosed = errors.New("spotify: closed")
)

// APIError is a Web API error response.
type APIError struct {
	Status  int    // HTTP status
	Message string // Spotify's text, for logs only: it may change
	Reason  string // machine-readable code when Spotify sends one, for example QUOTA_EXCEEDED
	Path    string // request path, without query
}

func (e *APIError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("spotify: web api %s: %d %s (%s)", e.Path, e.Status, e.Message, e.Reason)
	}
	return fmt.Sprintf("spotify: web api %s: %d %s", e.Path, e.Status, e.Message)
}

// RateLimitError is a 429 that Flow did not retry away: either the quota of
// the developer account is used up (Quota is true, never retried), or the
// rate limit lasted longer than Flow is willing to block a call.
type RateLimitError struct {
	RetryAfter time.Duration // how long Spotify asked to wait, 0 = not said
	Quota      bool          // reason was QUOTA_EXCEEDED
}

func (e *RateLimitError) Error() string {
	if e.Quota {
		return fmt.Sprintf("spotify: the request quota of this client ID is used up, try again in %s", e.RetryAfter.Round(time.Second))
	}
	return fmt.Sprintf("spotify: too many requests, try again in %s", e.RetryAfter.Round(time.Second))
}

// CommandError is an "error" event Soloist sent in answer to a command.
type CommandError struct {
	Command string
	Message string
}

func (e *CommandError) Error() string {
	return fmt.Sprintf("spotify: soloist %s: %s", e.Command, e.Message)
}

// Is lets errors.Is(err, ErrDeviceNotLoggedIn) match the documented
// "command requires authentication" answer.
func (e *CommandError) Is(target error) bool {
	return target == ErrDeviceNotLoggedIn && e.Message == msgRequiresAuth
}

// msgRequiresAuth is the error text the WebSocket reference documents for a
// command sent while no user is logged in.
const msgRequiresAuth = "command requires authentication"

// ExitError describes how the Soloist process ended.
type ExitError struct {
	Code   int    // exit code, -1 when killed by a signal
	Output string // last lines Soloist wrote, for the user to read
}

func (e *ExitError) Error() string {
	if e.Output != "" {
		return fmt.Sprintf("spotify: Soloist stopped with code %d: %s", e.Code, e.Output)
	}
	return fmt.Sprintf("spotify: Soloist stopped with code %d", e.Code)
}

// Is maps the documented exit code 10 to ErrSoloistExpired.
func (e *ExitError) Is(target error) bool {
	return target == ErrSoloistExpired && e.Code == ExitCodeExpired
}

// ExitCodeExpired is the documented exit code of an expired Soloist build.
const ExitCodeExpired = 10
