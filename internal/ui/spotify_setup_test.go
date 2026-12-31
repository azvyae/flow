package ui

import (
	"testing"
	"time"

	"github.com/azvyae/flow/internal/core"
)

func TestSpotifySetupSteps(t *testing.T) {
	s := newStage(t, 0)
	s.u.settings.Appearance = "dark"
	s.u.applyTheme()
	s.u.b.OpenURL = func(string) error { return nil }
	s.u.goTo("spotify/setup", "")
	s.settle()
	user := &core.SpotifyUser{DisplayName: "Stage User"}
	soon := time.Now().AddDate(0, 1, 0).UnixMilli()
	for _, c := range []struct {
		name string
		st   core.SpotifyStatus
		want setupStep
	}{
		{"player", core.SpotifyStatus{Configured: true, LoggedIn: true, User: user}, stepPlayer},
		{"app", core.SpotifyStatus{Configured: true, LoggedIn: true, User: user, Player: "app"}, stepApp},
		{"app-done", core.SpotifyStatus{Configured: true, LoggedIn: true, User: user, Player: "app", AppFound: true}, stepDone},
		{"client", core.SpotifyStatus{}, stepClient},
		{"signin", core.SpotifyStatus{Configured: true, ClientID: "a"}, stepSignIn},
		{"key", core.SpotifyStatus{Configured: true, LoggedIn: true, User: user, SoloistFound: true, SoloistExpiresAt: soon}, stepKey},
		{"pair", core.SpotifyStatus{Configured: true, LoggedIn: true, User: user, SoloistFound: true, SoloistRunning: true}, stepPair},
		{"done", core.SpotifyStatus{Configured: true, LoggedIn: true, User: user, SoloistFound: true, SoloistRunning: true, DeviceLoggedIn: true, SoloistExpiresAt: soon}, stepDone},
		{"soloist", core.SpotifyStatus{Configured: true, LoggedIn: true, User: user}, stepSoloist},
	} {
		s.u.spotify = c.st
		s.u.settings.SpotifyPlayer = "soloist"
		if c.st.Player != "" || c.want == stepPlayer {
			s.u.settings.SpotifyPlayer = c.st.Player
		}
		if got := s.u.spotifySetup.step(c.st, s.u.settings.SpotifyPlayer); got != c.want {
			t.Errorf("%s: step %v, want %v", c.name, got, c.want)
		}
		s.frame()
		s.frame()
		s.picture("setup-" + c.name)
	}
}

func TestClientIDPattern(t *testing.T) {
	for id, ok := range map[string]bool{
		"7fe5c4df0ed14609a8848fcbeae405bb":  true,
		"7fe5c4df0ed14609a8848fcbeae405b":   false,
		"http://127.0.0.1:19836/callback":   false,
		"7fe5c4df0ed14609a8848fcbeae405bbc": false,
	} {
		if clientIDPattern.MatchString(id) != ok {
			t.Errorf("%q: want %v", id, ok)
		}
	}
}
