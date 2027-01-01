package app

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"strings"

	"github.com/azvyae/flow/internal/audio"
	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/library"
	"github.com/azvyae/flow/internal/spotify"
)

// errUnplayable marks a problem with one track rather than with the output.
var errUnplayable = errors.New("the track cannot be played")

// userError is an error worded for the person using Flow. The interface shows
// Error as it is; the cause stays available to errors.Is and errors.As.
type userError struct {
	text  string
	cause error
}

func (e *userError) Error() string { return e.text }
func (e *userError) Unwrap() error { return e.cause }

// unplayable words a failure to open a local track. It returns nil when the
// file itself is fine, which leaves the output device as the culprit.
func unplayable(track core.Track, path string, err error) error {
	var reason string
	switch {
	case errors.Is(err, library.ErrNotFound):
		reason = "it is no longer in the library"
	case errors.Is(err, fs.ErrNotExist):
		reason = "the file is missing"
	case errors.Is(err, fs.ErrPermission):
		reason = "Flow may not read the file"
	case errors.Is(err, audio.ErrUnsupported):
		reason = "Flow does not support this format"
	case errors.Is(err, audio.ErrCorrupt):
		reason = "the file is damaged"
	default:
		if _, _, probeErr := audio.Probe(path); probeErr == nil {
			return nil
		}
		reason = "the file could not be read"
	}
	return &userError{fmt.Sprintf("“%s” cannot be played: %s.", track.Title, reason), errors.Join(errUnplayable, err)}
}

// plain words an error for the interface.
func plain(err error) error {
	if err == nil {
		return nil
	}
	var known *userError
	if errors.As(err, &known) {
		return known
	}
	text := plainText(err)
	if text == "" {
		text = err.Error()
		for _, prefix := range []string{"spotify: ", "library: ", "audio: "} {
			text = strings.TrimPrefix(text, prefix)
		}
	}
	return &userError{text, err}
}

func plainText(err error) string {
	for _, known := range []struct {
		err  error
		text string
	}{
		{output.ErrDeviceNotFound, "The output device is not connected. Choose another one."},
		{output.ErrNoAudioSystem, "Flow could not reach the system's audio service."},
		{library.ErrNotFound, "This item is no longer in the library."},
		{spotify.ErrPremiumRequired, "Spotify playback needs Spotify Premium."},
		{spotify.ErrPlaybackRefused, "Spotify refused to start playback. This usually means the account is not Premium."},
		{spotify.ErrNotAllowlisted, "This Spotify account is not on the user list of the client ID. Add it under User Management in the Spotify Developer Dashboard."},
		{spotify.ErrInvalidClient, "Spotify does not accept this client ID. Check it in the Spotify Developer Dashboard."},
		{spotify.ErrNotConfigured, "Enter your Spotify client ID in Spotify Setup first."},
		{spotify.ErrLoginCancelled, "The sign-in was cancelled or took too long. Try again."},
		{spotify.ErrLoginDenied, "Access was declined on Spotify's page, so Flow is not signed in."},
		{spotify.ErrStateMismatch, "The answer from the browser did not belong to this sign-in. Try again."},
		{spotify.ErrReauthRequired, "Your Spotify sign-in has expired. Sign in again in Spotify Setup."},
		{spotify.ErrNotLoggedIn, "Sign in to Spotify in Spotify Setup first."},
		{spotify.ErrSoloistExpired, "This Soloist build has expired. Download the current build from Spotify and replace the file."},
		{spotify.ErrSoloistNotFound, "Soloist was not found. Choose the file in Spotify Setup."},
		{spotify.ErrSoloistInvalid, "The chosen file is not a working copy of Soloist."},
		{spotify.ErrSoloistBusy, "Soloist is already running outside Flow. Quit it, then try again."},
		{spotify.ErrInvalidKey, "That does not look like a Soloist key. Copy it again and retry."},
		{spotify.ErrAppCredential, "That is the ID or secret of your app. The Soloist key is on the page that Get the Key opens."},
		{spotify.ErrKeyNotSaved, "Soloist could not save the key. Copy it again and retry."},
		{spotify.ErrDeviceNotLoggedIn, "Flow's player is not paired with Spotify. Pair it once in Spotify Setup."},
		{spotify.ErrCommandTimeout, "Soloist did not answer in time. Try again."},
		{spotify.ErrSoloistNotRunning, "Soloist is not running. Check it in Spotify Setup."},
		{spotify.ErrNoActiveDevice, "Spotify does not see Flow's player yet. Try again in a moment. If it stays that way, play a song at open.spotify.com, then try again."},
	} {
		if errors.Is(err, known.err) {
			return known.text
		}
	}
	var limit *spotify.RateLimitError
	if errors.As(err, &limit) {
		if limit.Quota {
			return "Spotify is temporarily unavailable: the request quota of your client ID is used up. Try again later."
		}
		return "Spotify is receiving too many requests. Wait a moment and try again."
	}
	var command *spotify.CommandError
	if errors.As(err, &command) {
		return "Soloist could not do that: " + command.Message
	}
	var api *spotify.APIError
	if errors.As(err, &api) {
		switch {
		case api.Status == 404:
			return "Spotify could not find this item."
		case api.Status == 403:
			return "Spotify does not allow this for your account."
		case api.Status >= 500:
			return "Spotify has a problem at the moment. Try again later."
		}
		return fmt.Sprintf("Spotify could not answer this request (error %d).", api.Status)
	}
	var request *url.Error
	var network net.Error
	if errors.As(err, &request) || errors.As(err, &network) {
		return "Flow could not reach Spotify. Check your internet connection and try again."
	}
	return ""
}
