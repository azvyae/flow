package spotify

import (
	"bufio"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSoloistArgs(t *testing.T) {
	vol := 25
	loud := 250
	tests := []struct {
		name   string
		opts   Options
		volume *int
		want   []string
	}{
		{
			name: "defaults bind the socket to loopback",
			want: []string{"--device-name", "Flow", "--ws", "127.0.0.1:4242"},
		},
		{
			name: "everything",
			opts: Options{
				DeviceName: "  Living room  ", AudioDevice: "alsa_output.usb-dac", Exclusive: true,
				Normalization: NormalizationOff, VolumePassthrough: true,
				DataDir: "/data", CacheDir: "/cache", IntegratorName: "Flow",
			},
			volume: &vol,
			want: []string{"--device-name", "Living room", "--ws", "127.0.0.1:4242",
				"--audio-device", "alsa_output.usb-dac", "--exclusive",
				"--volume-normalization", "off", "--volume-passthrough", "--initial-volume", "25",
				"--data-dir", "/data", "--cache-dir", "/cache", "--integrator-name", "Flow"},
		},
		{
			name:   "volume is clamped and a bad integrator name is left out",
			opts:   Options{IntegratorName: "not allowed!", Normalization: NormalizationFor(true)},
			volume: &loud,
			want: []string{"--device-name", "Flow", "--ws", "127.0.0.1:4242",
				"--volume-normalization", "normal", "--initial-volume", "100"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := soloistArgs(tt.opts, 4242, tt.volume)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("args\n got %q\nwant %q", got, tt.want)
			}
			for _, a := range got {
				if strings.Contains(a, "api-key") {
					t.Errorf("the API key must never be on the command line: %q", got)
				}
			}
		})
	}
}

func TestParseSoloistVersion(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		out     string
		version string
		built   time.Time
	}{
		{
			name:    "version, unix build time and date",
			out:     "Soloist 2.1.1.4 build 1797897691 (20261222) (gf827bc67b2) linux/x86_64",
			version: "2.1.1.4",
			built:   time.Unix(1797897691, 0).UTC(),
		},
		{
			name:    "iso timestamp",
			out:     "soloist 2.1.0\nbuilt 2026-11-02T08:30:00Z\nlinux aarch64",
			version: "2.1.0",
			built:   time.Date(2026, 11, 2, 8, 30, 0, 0, time.UTC),
		},
		{
			name:    "iso timestamp with offset",
			out:     "soloist 2.0.0 (2026-10-05 10:00:00+0200)",
			version: "2.0.0",
			built:   time.Date(2026, 10, 5, 8, 0, 0, 0, time.UTC),
		},
		{
			name:    "plain date only",
			out:     "Spotify Soloist v1.4.0 (20260901)",
			version: "1.4.0",
			built:   time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:    "no build time",
			out:     "soloist 2.1.0",
			version: "2.1.0",
		},
		{
			name:    "a date from before Soloist existed is not a build date",
			out:     "soloist 2.1.0 copyright 2019-01-01",
			version: "2.1.0",
		},
		{
			name:    "a build date in the future is not believed",
			out:     "soloist 2.1.0 build 2027-06-01T00:00:00Z",
			version: "2.1.0",
		},
		{
			name:    "no version number: the first line stands in",
			out:     "soloist nightly\nsomething else",
			version: "soloist nightly",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			version, built := parseSoloistVersion(tt.out, now)
			if version != tt.version {
				t.Errorf("version = %q, want %q", version, tt.version)
			}
			if !built.Equal(tt.built) {
				t.Errorf("built = %v, want %v", built, tt.built)
			}
		})
	}
}

func TestFindSoloist(t *testing.T) {
	f := installFake(t, fakeSettings{})

	t.Run("configured file", func(t *testing.T) {
		got, err := FindSoloist(f.path)
		if err != nil || got != f.path {
			t.Fatalf("FindSoloist = %q, %v", got, err)
		}
	})
	t.Run("configured folder", func(t *testing.T) {
		got, err := FindSoloist(f.dir)
		if err != nil || got != f.path {
			t.Fatalf("FindSoloist = %q, %v", got, err)
		}
	})
	t.Run("nothing configured and nothing on PATH", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if _, err := FindSoloist(""); !errors.Is(err, ErrSoloistNotFound) {
			t.Fatalf("err = %v, want ErrSoloistNotFound", err)
		}
	})
	t.Run("on PATH", func(t *testing.T) {
		t.Setenv("PATH", f.dir)
		got, err := FindSoloist("")
		if err != nil || got != f.path {
			t.Fatalf("FindSoloist = %q, %v", got, err)
		}
	})
	t.Run("configured file is gone but PATH has one", func(t *testing.T) {
		t.Setenv("PATH", f.dir)
		got, err := FindSoloist(filepath.Join(t.TempDir(), "soloist-that-moved"))
		if err != nil || got != f.path {
			t.Fatalf("FindSoloist = %q, %v", got, err)
		}
	})
	t.Run("configured file cannot be run", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "notes.txt")
		if err := os.WriteFile(p, []byte("not a program"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := FindSoloist(p); !errors.Is(err, ErrSoloistInvalid) {
			t.Fatalf("err = %v, want ErrSoloistInvalid", err)
		}
	})
}

func TestInspectSoloist(t *testing.T) {
	t.Run("version and expiry", func(t *testing.T) {
		f := installFake(t, fakeSettings{VersionOutput: "Soloist 2.1.0.7 build 1797897691 (20261222) (gabc) linux/x86_64"})
		info, err := InspectSoloist(testContext(t), f.path)
		if err != nil {
			t.Fatal(err)
		}
		built := time.Unix(1797897691, 0).UTC()
		if info.Version != "2.1.0.7" || !info.BuiltAt.Equal(built) || !info.ExpiresAt.Equal(built.Add(90*24*time.Hour)) {
			t.Errorf("info = %+v", info)
		}
		if info.Expired(built.Add(89*24*time.Hour)) || !info.Expired(built.Add(90*24*time.Hour)) {
			t.Errorf("expiry boundary is wrong: %+v", info)
		}
	})
	t.Run("exit code 10 on --version means expired", func(t *testing.T) {
		f := installFake(t, fakeSettings{VersionExit: 10})
		if _, err := InspectSoloist(testContext(t), f.path); !errors.Is(err, ErrSoloistExpired) {
			t.Fatalf("err = %v, want ErrSoloistExpired", err)
		}
	})
	t.Run("another failure means not Soloist", func(t *testing.T) {
		f := installFake(t, fakeSettings{VersionExit: 2})
		if _, err := InspectSoloist(testContext(t), f.path); !errors.Is(err, ErrSoloistInvalid) {
			t.Fatalf("err = %v, want ErrSoloistInvalid", err)
		}
	})
}

func TestSupervisorStartsOnLoopback(t *testing.T) {
	f := installFake(t, fakeSettings{})
	m, w := testManager(t, ManagerConfig{})
	m.Configure(f.path, Options{DeviceName: "Test device", DataDir: f.dir})
	m.Start()
	w.until(t, "Soloist to be connected and logged in", func() bool {
		st := m.Status()
		return st.State == SoloistRunning && st.Connected && st.LoggedIn
	})

	st := m.Status()
	host, port, err := net.SplitHostPort(st.Endpoint)
	if err != nil || host != "127.0.0.1" || port == "0" {
		t.Fatalf("endpoint = %q, want a port on 127.0.0.1", st.Endpoint)
	}
	if !st.Found || !st.Running || st.DeviceName != "Test device" || st.Info.Version != "2.1.0.0" || st.Info.ExpiresAt.IsZero() {
		t.Errorf("status = %+v", st)
	}
	rec := f.start(1)
	if rec.Options["ws"] != st.Endpoint {
		t.Errorf("--ws = %q, want %q", rec.Options["ws"], st.Endpoint)
	}
	if rec.Options["device-name"] != "Test device" || rec.Options["data-dir"] != f.dir {
		t.Errorf("recorded options = %v", rec.Options)
	}

	if err := m.Stop(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if st := m.Status(); st.Running || st.Connected {
		t.Errorf("after Stop: %+v", st)
	}
	w.until(t, "the stopped state", func() bool { return m.Status().State == SoloistStopped })
}

func TestSupervisorRestartsAfterCrash(t *testing.T) {
	f := installFake(t, fakeSettings{})
	m, w := testManager(t, ManagerConfig{})
	m.Configure(f.path, Options{})
	m.Start()
	w.until(t, "the first run", func() bool { return m.Status().Connected })
	first := m.Status()

	events, cancel := m.Subscribe()
	defer cancel()
	dialControl(t, first.Endpoint).fire("exit", map[string]any{"code": 3})

	nextEvent(t, events, func(e ConnectionEvent) bool { return !e.Connected })
	w.until(t, "the second run", func() bool {
		st := m.Status()
		return st.Starts == 2 && st.Connected && st.LoggedIn
	})
	second := f.start(2)
	if host, _, _ := net.SplitHostPort(second.Options["ws"]); host != "127.0.0.1" {
		t.Errorf("second start --ws = %q", second.Options["ws"])
	}
	if second.PID == f.start(1).PID {
		t.Error("the second start is the same process")
	}
	// The volume Soloist last reported is handed to the next start, so a
	// restart does not jump back to the default.
	if got := second.Options["initial-volume"]; got != "40" {
		t.Errorf("second start --initial-volume = %q, want the last volume 40", got)
	}
}

func TestSupervisorMapsExitCode10ToExpired(t *testing.T) {
	f := installFake(t, fakeSettings{ExitOnStart: []int{10}})
	m, w := testManager(t, ManagerConfig{})
	m.Configure(f.path, Options{})
	m.Start()
	w.until(t, "the expired state", func() bool { return m.Status().State == SoloistExpired })

	st := m.Status()
	if !errors.Is(st.Err, ErrSoloistExpired) {
		t.Errorf("err = %v, want ErrSoloistExpired", st.Err)
	}
	var xe *ExitError
	if !errors.As(st.Err, &xe) || xe.Code != 10 || !strings.Contains(xe.Output, "expired") {
		t.Errorf("exit error = %+v", xe)
	}
	if st.Starts != 1 || st.Running {
		t.Errorf("an expired build must not be restarted: %+v", st)
	}

	// The user installs a newer build and tries again.
	m.Restart()
	w.until(t, "the replaced build to run", func() bool { return m.Status().Connected })
	if st := m.Status(); st.Starts != 2 || st.Err != nil {
		t.Errorf("after replacing the build: %+v", st)
	}
}

func TestSupervisorDoesNotStartABuildPastItsDate(t *testing.T) {
	old := time.Now().Add(-100 * 24 * time.Hour).UTC().Format(time.RFC3339)
	f := installFake(t, fakeSettings{VersionOutput: "Soloist 2.0.0 built " + old})
	m, w := testManager(t, ManagerConfig{})
	m.Configure(f.path, Options{})
	m.Start()
	w.until(t, "the expired state", func() bool { return m.Status().State == SoloistExpired })
	st := m.Status()
	if st.Starts != 0 || !errors.Is(st.Err, ErrSoloistExpired) || !st.Found {
		t.Errorf("status = %+v", st)
	}
	if st.Info.ExpiresAt.IsZero() || st.Info.ExpiresAt.After(time.Now()) {
		t.Errorf("expiry = %v, want a time in the past", st.Info.ExpiresAt)
	}
}

func TestSupervisorGivesUpAfterRepeatedFailures(t *testing.T) {
	f := installFake(t, fakeSettings{ExitOnStart: []int{1, 1, 1, 1, 1, 1}})
	m, w := testManager(t, ManagerConfig{MaxFailures: 2})
	m.Configure(f.path, Options{})
	m.Start()
	w.until(t, "the failed state", func() bool { return m.Status().State == SoloistFailed })
	st := m.Status()
	if st.Starts != 3 {
		t.Errorf("starts = %d, want the first try and two restarts", st.Starts)
	}
	var xe *ExitError
	if !errors.As(st.Err, &xe) || xe.Code != 1 || !strings.Contains(xe.Output, "simulated failure") {
		t.Errorf("err = %v", st.Err)
	}
	if errors.Is(st.Err, ErrSoloistExpired) {
		t.Error("exit code 1 must not be reported as expired")
	}
}

func TestSupervisorNotFound(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m, w := testManager(t, ManagerConfig{})
	m.Configure(filepath.Join(t.TempDir(), "nowhere"), Options{})
	m.Start()
	w.until(t, "the not-found state", func() bool { return m.Status().State == SoloistNotFound })
	if st := m.Status(); st.Found || !errors.Is(st.Err, ErrSoloistNotFound) {
		t.Errorf("status = %+v", st)
	}

	// Choosing a working file is enough to start it.
	f := installFake(t, fakeSettings{})
	m.Configure(f.path, Options{})
	w.until(t, "Soloist to run", func() bool { return m.Status().Connected })
}

func TestSupervisorRestartsWhenAnOptionChanges(t *testing.T) {
	f := installFake(t, fakeSettings{})
	m, w := testManager(t, ManagerConfig{})
	m.Configure(f.path, Options{DeviceName: "One"})
	m.Start()
	w.until(t, "the first run", func() bool { return m.Status().Connected })

	m.Configure(f.path, Options{DeviceName: "One"}) // nothing changed
	m.Configure(f.path, Options{DeviceName: "One", Exclusive: true, AudioDevice: "dac", Normalization: NormalizationOff})
	w.until(t, "the restart", func() bool {
		st := m.Status()
		return st.Starts == 2 && st.Connected
	})
	if st := m.Status(); st.Starts != 2 {
		t.Fatalf("starts = %d, want exactly one restart", st.Starts)
	}
	rec := f.start(2)
	if !rec.hasFlag("exclusive") || rec.Options["audio-device"] != "dac" || rec.Options["volume-normalization"] != "off" {
		t.Errorf("second start = %+v", rec)
	}
	if f.start(1).hasFlag("exclusive") {
		t.Error("first start already had --exclusive")
	}
}

// TestStopTakesTheWholeProcessGroup starts a fake Soloist that starts a
// child of its own which ignores polite stop signals. Stopping Soloist must
// end that child too.
func TestStopTakesTheWholeProcessGroup(t *testing.T) {
	for _, how := range []string{"Stop", "Close"} {
		t.Run(how, func(t *testing.T) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			f := installFake(t, fakeSettings{SpawnChild: ln.Addr().String()})
			m, w := testManager(t, ManagerConfig{})
			m.Configure(f.path, Options{})
			m.Start()

			_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(waitTimeout))
			conn, err := ln.Accept()
			if err != nil {
				t.Fatalf("the child never connected: %v", err)
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(waitTimeout))
			rd := bufio.NewReader(conn)
			if pid, err := rd.ReadString('\n'); err != nil || strings.TrimSpace(pid) == "" {
				t.Fatalf("child greeting: %q, %v", pid, err)
			}
			w.until(t, "Soloist to run", func() bool { return m.Status().Connected })

			if how == "Stop" {
				if err := m.Stop(testContext(t)); err != nil {
					t.Fatal(err)
				}
			} else if err := m.Close(); err != nil {
				t.Fatal(err)
			}
			// The child holds this connection open for as long as it lives.
			if _, err := rd.ReadByte(); err == nil {
				t.Fatal("the child sent data instead of ending")
			} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
				t.Fatal("the child of Soloist is still running after " + how)
			}
		})
	}
}

func TestCommandsAreCorrelatedWithResultsAndErrors(t *testing.T) {
	f := installFake(t, fakeSettings{})
	m, w := testManager(t, ManagerConfig{})
	m.Configure(f.path, Options{DeviceName: "Desk"})
	m.Start()
	w.until(t, "Soloist to run", func() bool { st := m.Status(); return st.Connected && st.LoggedIn })
	events, cancel := m.Subscribe()
	defer cancel()
	ctx := testContext(t)

	auth, err := m.AuthState(ctx)
	if err != nil || !auth.LoggedIn || auth.DeviceName != "Desk" {
		t.Fatalf("AuthState = %+v, %v", auth, err)
	}
	if err := m.Play(ctx, "spotify:album:abc"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	nextEvent(t, events, func(e TrackChangedEvent) bool { return e.Item.URI == "spotify:track:abc1" })
	snap := nextEvent(t, events, func(e PlaybackStateEvent) bool { return e.Status == "playing" })
	if snap.Context.URI != "spotify:album:abc" || snap.Item.Decorations.Identity.Name != "Track 1 of abc" || snap.Volume != 40 {
		t.Errorf("snapshot = %+v", snap)
	}

	state, err := m.PlaybackState(ctx)
	if err != nil || state.Item.URI != "spotify:track:abc1" || state.AudioQuality.Tier != "very_high" {
		t.Fatalf("PlaybackState = %+v, %v", state, err)
	}
	if _, ok := state.AvailableActions[ActionSkipNext]; !ok {
		t.Errorf("available actions = %v", state.AvailableActions)
	}

	if err := m.Seek(ctx, 30000); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	nextEvent(t, events, func(e PositionSyncEvent) bool { return e.Position.PositionMs == 30000 })
	// A failed seek comes back as an error event, not as a result.
	var ce *CommandError
	if err := m.Seek(ctx, 999999999); !errors.As(err, &ce) || ce.Command != "seek" {
		t.Fatalf("Seek past the end: %v", err)
	}
	if err := m.SetVolume(ctx, 55); err != nil {
		t.Fatal(err)
	}
	nextEvent(t, events, func(e VolumeChangedEvent) bool { return e.Volume == 55 })

	// Soloist takes tracks only; its refusal reaches the caller.
	if err := m.AddToQueue(ctx, "spotify:album:abc"); !errors.As(err, &ce) || ce.Command != "add_to_queue" {
		t.Fatalf("AddToQueue with an album: %v", err)
	}
	if err := m.AddToQueue(ctx, "spotify:track:queued"); err != nil {
		t.Fatal(err)
	}
	q, err := m.Queue(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Upcoming) != 2 || q.Upcoming[0].Source != "queue" || q.Upcoming[0].Item.URI != "spotify:track:queued" {
		t.Errorf("queue with limit 2 = %+v", q.Upcoming)
	}
	all, err := m.Queue(ctx, 0)
	if err != nil || len(all.Upcoming) != 5 {
		t.Fatalf("whole queue = %d entries, %v", len(all.Upcoming), err)
	}

	if err := m.Activate(ctx); err != nil {
		t.Fatal(err)
	}
	w.until(t, "the device to be active", func() bool { return m.Status().Active })
	if err := m.Deactivate(ctx); err != nil {
		t.Fatal(err)
	}
	w.until(t, "the device to be inactive", func() bool { return !m.Status().Active })
}

func TestCommandWithoutSessionIsATypedError(t *testing.T) {
	f := installFake(t, fakeSettings{LoggedOut: true})
	m, w := testManager(t, ManagerConfig{})
	m.Configure(f.path, Options{})
	m.Start()
	w.until(t, "Soloist to run", func() bool { return m.Status().Connected })
	ctx := testContext(t)

	if st := m.Status(); st.LoggedIn {
		t.Fatalf("status says logged in: %+v", st)
	}
	err := m.Pause(ctx)
	if !errors.Is(err, ErrDeviceNotLoggedIn) {
		t.Fatalf("Pause without a session: %v, want ErrDeviceNotLoggedIn", err)
	}
	if _, err := m.PlaybackState(ctx); !errors.Is(err, ErrDeviceNotLoggedIn) {
		t.Fatalf("get_state without a session: %v", err)
	}
	// get_auth_state needs no session.
	if a, err := m.AuthState(ctx); err != nil || a.LoggedIn {
		t.Fatalf("AuthState = %+v, %v", a, err)
	}

	// The user picks the device in the Spotify app: Soloist announces it.
	dialControl(t, m.Status().Endpoint).fake("login", nil)
	w.until(t, "the session", func() bool { return m.Status().LoggedIn })
	if err := m.Activate(ctx); err != nil {
		t.Fatalf("Activate after login: %v", err)
	}
}

func TestCommandTimeoutDropsTheConnection(t *testing.T) {
	f := installFake(t, fakeSettings{})
	m, w := testManager(t, ManagerConfig{CommandTimeout: 150 * time.Millisecond})
	m.Configure(f.path, Options{})
	m.Start()
	w.until(t, "Soloist to run", func() bool { return m.Status().Connected })
	events, cancel := m.Subscribe()
	defer cancel()

	dialControl(t, m.Status().Endpoint).fake("hang", nil)
	if err := m.Pause(testContext(t)); !errors.Is(err, ErrCommandTimeout) {
		t.Fatalf("Pause on a silent Soloist: %v, want ErrCommandTimeout", err)
	}
	// An answer that comes late could be taken for the next command's, so
	// the connection is replaced.
	nextEvent(t, events, func(e ConnectionEvent) bool { return !e.Connected })
	nextEvent(t, events, func(e ConnectionEvent) bool { return e.Connected })
	if st := m.Status(); st.Starts != 1 {
		t.Errorf("the process was restarted (%d starts); only the socket should be", st.Starts)
	}
}

func TestSocketReconnectsWhileTheProcessLives(t *testing.T) {
	f := installFake(t, fakeSettings{})
	m, w := testManager(t, ManagerConfig{})
	m.Configure(f.path, Options{})
	m.Start()
	w.until(t, "Soloist to run", func() bool { return m.Status().Connected })
	events, cancel := m.Subscribe()
	defer cancel()

	dialControl(t, m.Status().Endpoint).fake("drop", nil)
	nextEvent(t, events, func(e ConnectionEvent) bool { return !e.Connected })
	nextEvent(t, events, func(e ConnectionEvent) bool { return e.Connected })
	nextEvent(t, events, func(e AuthStateEvent) bool { return e.LoggedIn })
	if err := m.Activate(testContext(t)); err != nil {
		t.Fatalf("command after the reconnect: %v", err)
	}
	if st := m.Status(); st.Starts != 1 {
		t.Errorf("starts = %d, want 1", st.Starts)
	}
}

// When Soloist cannot open its WebSocket it runs without one. Flow cannot
// use it like that and replaces it.
func TestUnreachableSocketReplacesTheProcess(t *testing.T) {
	f := installFake(t, fakeSettings{NoWebSocket: true})
	// Long enough for the fake to note its start on a slow machine.
	m, w := testManager(t, ManagerConfig{ConnectTimeout: time.Second, MaxFailures: 1})
	m.Configure(f.path, Options{})
	m.Start()
	w.until(t, "the failed state", func() bool { return m.Status().State == SoloistFailed })
	st := m.Status()
	if st.Starts != 2 || !errors.Is(st.Err, ErrSoloistNotRunning) || st.Running {
		t.Errorf("status = %+v", st)
	}
	if f.start(1).PID == f.start(2).PID {
		t.Error("the process was not replaced")
	}
}

func TestSetupAPIKey(t *testing.T) {
	f := installFake(t, fakeSettings{RequireAPIKey: true})
	m, w := testManager(t, ManagerConfig{MaxFailures: 1})
	m.Configure(f.path, Options{DataDir: f.dir})
	m.Start()
	w.until(t, "the failed state", func() bool { return m.Status().State == SoloistFailed })
	var xe *ExitError
	if st := m.Status(); !errors.As(st.Err, &xe) || !strings.Contains(xe.Output, "setup-api-key") {
		t.Fatalf("status = %+v", st)
	}

	ctx := testContext(t)
	for _, bad := range []string{"", "has space", "tab\there", "caf\u00e9"} {
		if err := m.SetupAPIKey(ctx, bad); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("key %q: %v, want ErrInvalidKey", bad, err)
		}
	}
	if err := m.SetupAPIKey(ctx, "7fe5c4df0ed14609a8848fcbeae405bb"); !errors.Is(err, ErrAppCredential) {
		t.Errorf("a client ID as the key: %v, want ErrAppCredential", err)
	}
	const key = "fake-key-0123456789"
	if err := m.SetupAPIKey(ctx, key); err != nil {
		t.Fatalf("SetupAPIKey: %v", err)
	}
	saved, err := os.ReadFile(filepath.Join(f.dir, "fake-api-key"))
	if err != nil || string(saved) != key {
		t.Fatalf("Soloist saved %q, %v", saved, err)
	}
	w.until(t, "Soloist to run with its key", func() bool { return m.Status().Connected })
	// The key went through standard input only.
	for n := 1; n <= m.Status().Starts; n++ {
		for _, a := range f.start(n).Args {
			if strings.Contains(a, key) {
				t.Fatalf("the key is on the command line of start %d", n)
			}
		}
	}
}

func TestSetupAPIKeySaysWhatIsWrong(t *testing.T) {
	for text, want := range map[string]error{
		"Error: cannot lock data directory for API key setup: Resource temporarily unavailable": ErrSoloistBusy,
		"Error: disk full": ErrKeyNotSaved,
	} {
		f := installFake(t, fakeSettings{KeyError: text})
		m, _ := testManager(t, ManagerConfig{})
		m.Configure(f.path, Options{DataDir: f.dir})
		if err := m.SetupAPIKey(testContext(t), "fake-key-0123456789"); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", text, err, want)
		}
	}
	busy := &ExitError{Code: 1, Output: `Error: another session is running for data directory "/d". | Stop the running session before starting soloist again.`}
	if got := soloistFailure(busy); !strings.Contains(got, "outside Flow") {
		t.Errorf("a start beside another Soloist reads %q", got)
	}
}

// TestActiveDeviceIsGivenUp follows what Soloist is told when it is stopped
// for good, and that a restart keeps the device.
func TestActiveDeviceIsGivenUp(t *testing.T) {
	for _, tt := range []struct {
		name   string
		play   bool
		stop   func(*testing.T, *Soloist)
		letsGo bool
	}{
		{"Stop", true, func(t *testing.T, m *Soloist) {
			if err := m.Stop(testContext(t)); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"Close", true, func(t *testing.T, m *Soloist) {
			if err := m.Close(); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"Close while not active", false, func(t *testing.T, m *Soloist) {
			if err := m.Close(); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"Restart", true, func(_ *testing.T, m *Soloist) { m.Restart() }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := installFake(t, fakeSettings{})
			m, w := testManager(t, ManagerConfig{})
			var mu sync.Mutex
			var paused, inactive, gone bool
			m.onEvent(func(ev Event) {
				mu.Lock()
				defer mu.Unlock()
				switch e := ev.(type) {
				case PlaybackStateEvent:
					paused = paused || e.Status == "paused" && !gone
				case DeviceChangedEvent:
					inactive = inactive || !e.IsActive && !gone
				case ConnectionEvent:
					gone = gone || !e.Connected
				}
				w.poke()
			})
			m.Configure(f.path, Options{})
			m.Start()
			w.until(t, "Soloist to run", func() bool { st := m.Status(); return st.Connected && st.LoggedIn })
			if tt.play {
				if err := m.Play(testContext(t), "spotify:album:abc"); err != nil {
					t.Fatal(err)
				}
				w.until(t, "the device to be active", func() bool { return m.Status().Active })
			}
			tt.stop(t, m)
			w.until(t, "the connection to end", func() bool { mu.Lock(); defer mu.Unlock(); return gone })
			mu.Lock()
			defer mu.Unlock()
			if inactive != tt.letsGo {
				t.Errorf("gave up the device: %v, want %v", inactive, tt.letsGo)
			}
			if tt.letsGo && !paused {
				t.Error("the music was not paused first")
			}
		})
	}
}

func TestReleaseCanBeTakenBack(t *testing.T) {
	f := installFake(t, fakeSettings{})
	m, w := testManager(t, ManagerConfig{})
	m.Configure(f.path, Options{})
	m.Start()
	w.until(t, "Soloist to run", func() bool { st := m.Status(); return st.Connected && st.LoggedIn })
	ctx := testContext(t)
	if err := m.Release(ctx); err != nil {
		t.Fatalf("Release while not active: %v", err)
	}
	if err := m.Play(ctx, "spotify:album:abc"); err != nil {
		t.Fatal(err)
	}
	w.until(t, "the device to be active", func() bool { return m.Status().Active })
	if err := m.Release(ctx); err != nil {
		t.Fatal(err)
	}
	w.until(t, "the device to be given up", func() bool { return !m.Status().Active })
	if err := m.Activate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.Play(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if st, err := m.PlaybackState(ctx); err != nil || st.Status != "playing" || st.Context.URI != "spotify:album:abc" {
		t.Fatalf("after taking it back: %+v, %v", st, err)
	}
}

func TestSubscribeAfterClose(t *testing.T) {
	m := NewSoloist(ManagerConfig{Logger: quietLogger()})
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	ch, cancel := m.Subscribe()
	defer cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("got an event from a closed supervisor")
		}
	case <-time.After(waitTimeout):
		t.Fatal("the channel of a closed supervisor was not closed")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := m.Pause(testContext(t)); !errors.Is(err, ErrSoloistNotRunning) {
		t.Fatalf("command on a closed supervisor: %v", err)
	}
}
