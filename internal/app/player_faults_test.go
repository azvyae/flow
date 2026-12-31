package app

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/spotify"
)

func breakTrack(t *testing.T, p *PlayerService, id string) {
	t.Helper()
	p.lib.(playerTestLibrary).paths[id] = filepath.Join(t.TempDir(), "gone.flac")
}

func currentID(p *PlayerService) string { return p.Queue().Current.Track.ID }

func TestPlayerSkipsFilesThatCannotBePlayed(t *testing.T) {
	p, local, _ := newPlayerTest(t, nil, nil)
	breakTrack(t, p, playerB)
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{playerA, playerB, playerC}}))
	if s := p.State(); s.Status != core.StatusPlaying || !strings.Contains(s.Error, "the file is missing") {
		t.Fatalf("a missing next track must be reported while playback goes on: %+v", s)
	}
	requirePlayerOK(t, p.Next())
	if got := currentID(p); got != playerC {
		t.Fatalf("Next stopped at %q", got)
	}
	requirePlayerOK(t, p.Previous())
	if got := currentID(p); got != playerA {
		t.Fatalf("Previous stopped at %q", got)
	}

	// The user picked this one: say what is wrong, keep what is playing.
	err := p.Play(core.PlayRequest{TrackIDs: []string{playerB, playerC}})
	if !errors.Is(err, fs.ErrNotExist) || err.Error() != "“"+playerB+"” cannot be played: the file is missing." {
		t.Fatalf("error for a picked missing file = %v", err)
	}
	if currentID(p) != playerA || local.State() != core.StatusPlaying {
		t.Fatal("a failed choice interrupted playback")
	}

	breakTrack(t, p, playerA)
	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "local:album:1"}))
	if got := currentID(p); got != playerC {
		t.Fatalf("Play on an album with missing files started %q", got)
	}
	breakTrack(t, p, playerC)
	requirePlayerOK(t, p.SetRepeat(core.RepeatAll))
	if err := p.Next(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Next with every file missing = %v", err)
	}
}

func TestPlayerPlaysSongsInTheOrderShown(t *testing.T) {
	p, _, _ := newPlayerTest(t, nil, nil)
	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "local:songs:artist:desc", TrackID: playerB}))
	if got := queueTrackIDs(p.Queue().Upcoming); !slices.Equal(got, []string{playerA}) {
		t.Fatalf("upcoming = %v", got)
	}
}

func newSwitchTest(t *testing.T) (*PlayerService, *playerTestSpotify) {
	t.Helper()
	remote := &playerTestSpotify{state: core.PlaybackState{Source: core.SourceSpotify, Status: core.StatusStopped}}
	p, local, _ := newPlayerTest(t, remote, nil)
	remote.local = local
	return p, remote
}

func remoteChanged(p *PlayerService) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.remoteEvent(spotify.PlayerEvent{State: true})
}

func TestPlayerLocalWorksAfterSoloistEnded(t *testing.T) {
	for _, notified := range []bool{true, false} {
		p, remote := newSwitchTest(t)
		requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}))
		remote.gone, remote.playing, remote.pauseErr = true, false, spotify.ErrSoloistNotRunning
		if notified {
			remoteChanged(p)
			if s := p.State(); s.Source != core.SourceNone || s.Error == "" || s.Volume != 1 {
				t.Fatalf("state after Soloist ended = %+v", s)
			}
		}
		requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{playerA}}))
		if s := p.State(); s.Source != core.SourceLocal || s.Status != core.StatusPlaying || s.Error != "" {
			t.Fatalf("local playback after Soloist ended = %+v", s)
		}
	}
}

func TestPlayerLocalWorksWhenSpotifyHasNothingToPause(t *testing.T) {
	p, remote := newSwitchTest(t)
	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}))
	remote.state.Status = core.StatusStopped
	remote.pauseErr = &spotify.CommandError{Command: "pause", Message: "nothing is playing"}
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{playerA}}))
}

func TestPlayerKeepsLocalPlaybackWhenSpotifyIsNotReady(t *testing.T) {
	p, remote := newSwitchTest(t)
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{playerA, playerB}}))
	remote.loggedOut = true
	if err := p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}); !errors.Is(err, spotify.ErrDeviceNotLoggedIn) {
		t.Fatalf("play without a paired device = %v", err)
	}
	remote.gone = true
	if err := p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}); !errors.Is(err, spotify.ErrSoloistNotRunning) {
		t.Fatalf("play without Soloist = %v", err)
	}
	if s := p.State(); s.Source != core.SourceLocal || s.Status != core.StatusPlaying || len(p.Queue().Upcoming) != 1 {
		t.Fatalf("local playback was given up for nothing: %+v", s)
	}
}

func TestPlayerFollowsMusicStartedInAnotherSpotifyApp(t *testing.T) {
	p, remote := newSwitchTest(t)
	start := func() {
		remote.playing, remote.state.Status = true, core.StatusPlaying
		remoteChanged(p)
	}
	start()
	if s := p.State(); s.Source != core.SourceSpotify {
		t.Fatalf("idle player ignored Spotify: %+v", s)
	}
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{playerA}}))
	start()
	if remote.playing || p.State().Source != core.SourceLocal {
		t.Fatal("Spotify played over local music")
	}

	// Soloist may report the old status for a moment after it was paused.
	requirePlayerOK(t, p.Pause())
	p.mu.Lock()
	p.remoteQuieted = true
	p.mu.Unlock()
	start()
	if p.State().Source != core.SourceLocal {
		t.Fatal("a late report took over from local playback")
	}
	remote.playing, remote.state.Status = false, core.StatusPaused
	remoteChanged(p)
	start()
	if p.State().Source != core.SourceSpotify || remote.local.State() != core.StatusStopped {
		t.Fatal("Spotify started elsewhere is not shown while local music is paused")
	}
}

func TestPlainErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errors.Join(spotify.ErrSoloistNotRunning, &spotify.ExitError{Code: spotify.ExitCodeExpired}), "expired"},
		{errors.Join(spotify.ErrPremiumRequired, &spotify.APIError{Status: 403}), "needs Spotify Premium"},
		{&spotify.APIError{Status: 404, Path: "/v1/albums/x"}, "could not find this item"},
		{errors.New("spotify: something else"), "something else"},
	} {
		got := plain(tc.err)
		if !strings.Contains(got.Error(), tc.want) || strings.Contains(got.Error(), "spotify:") || !errors.Is(got, tc.err) {
			t.Errorf("plain(%v) = %q", tc.err, got)
		}
	}
}
