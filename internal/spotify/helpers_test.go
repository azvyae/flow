package spotify

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeSoloistBinary is the fake Soloist program, built once by TestMain.
var fakeSoloistBinary string

func TestMain(m *testing.M) {
	// No test may meet the session bus, and with it the Spotify app, of the
	// person who runs it.
	os.Setenv("DBUS_SESSION_BUS_ADDRESS", noBus)
	code := func() int {
		dir, err := os.MkdirTemp("", "flow-fakesoloist-")
		if err != nil {
			fmt.Fprintln(os.Stderr, "temp dir:", err)
			return 1
		}
		defer os.RemoveAll(dir)
		fakeSoloistBinary = filepath.Join(dir, soloistFileName())
		goTool := filepath.Join(runtime.GOROOT(), "bin", "go")
		if _, err := os.Stat(goTool); err != nil {
			goTool = "go"
		}
		build := exec.Command(goTool, "build", "-o", fakeSoloistBinary, "./internal/fakesoloist")
		if out, err := build.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "building the fake Soloist: %v\n%s", err, out)
			return 1
		}
		return m.Run()
	}()
	os.Exit(code)
}

// noBus is an address nothing listens on.
const noBus = "unix:path=/nonexistent/flow-test-bus"

// waitTimeout bounds every wait in the tests. Nothing sleeps: tests wait on
// channels and give up after this long.
const waitTimeout = 20 * time.Second

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// fakeSettings mirrors the settings of internal/fakesoloist.
type fakeSettings struct {
	VersionOutput string `json:"version_output,omitempty"`
	VersionExit   int    `json:"version_exit,omitempty"`
	RequireAPIKey bool   `json:"require_api_key,omitempty"`
	ExitOnStart   []int  `json:"exit_on_start,omitempty"`
	LoggedOut     bool   `json:"logged_out,omitempty"`
	NoWebSocket   bool   `json:"no_websocket,omitempty"`
	SpawnChild    string `json:"spawn_child,omitempty"`
}

// fakeInstall is one private copy of the fake Soloist with its settings.
type fakeInstall struct {
	t    *testing.T
	dir  string
	path string
}

func installFake(t *testing.T, s fakeSettings) *fakeInstall {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, soloistFileName())
	if err := os.Link(fakeSoloistBinary, path); err != nil {
		src, rerr := os.ReadFile(fakeSoloistBinary)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if werr := os.WriteFile(path, src, 0o755); werr != nil {
			t.Fatal(werr)
		}
	}
	f := &fakeInstall{t: t, dir: dir, path: path}
	f.configure(s)
	return f
}

func (f *fakeInstall) configure(s fakeSettings) {
	f.t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "fake.json"), b, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

type startRecord struct {
	Args    []string          `json:"args"`
	Options map[string]string `json:"options"`
	Flags   []string          `json:"flags"`
	PID     int               `json:"pid"`
}

// start returns what the fake recorded about its n-th start (1-based).
func (f *fakeInstall) start(n int) startRecord {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dir, fmt.Sprintf("start-%d.json", n)))
	if err != nil {
		f.t.Fatalf("start %d was not recorded: %v", n, err)
	}
	var r startRecord
	if err := json.Unmarshal(b, &r); err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (r startRecord) hasFlag(name string) bool {
	for _, f := range r.Flags {
		if f == name {
			return true
		}
	}
	return false
}

// watcher turns a "something changed" callback into a wait-for-condition.
type watcher struct {
	ch chan struct{}
}

func newWatcher() *watcher { return &watcher{ch: make(chan struct{}, 1)} }

func (w *watcher) poke() {
	select {
	case w.ch <- struct{}{}:
	default:
	}
}

// until waits until cond is true, re-checking after every poke.
func (w *watcher) until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.NewTimer(waitTimeout)
	defer deadline.Stop()
	for {
		if cond() {
			return
		}
		select {
		case <-w.ch:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// testManager is a Soloist supervisor with short timings, watched.
func testManager(t *testing.T, cfg ManagerConfig) (*Soloist, *watcher) {
	t.Helper()
	if cfg.Logger == nil {
		cfg.Logger = quietLogger()
	}
	if cfg.Backoff == nil {
		cfg.Backoff = func(int) time.Duration { return time.Millisecond }
	}
	if cfg.StopGrace == 0 {
		cfg.StopGrace = 2 * time.Second
	}
	m := NewSoloist(cfg)
	w := newWatcher()
	m.onStatus(w.poke)
	t.Cleanup(func() { _ = m.Close() })
	return m, w
}

// fakeControl is a second WebSocket client, used to drive the fake with its
// test-only {"type":"fake"} messages and to act as "the Spotify app".
type fakeControl struct {
	t  *testing.T
	ws *websocket.Conn
	mu sync.Mutex
}

func dialControl(t *testing.T, endpoint string) *fakeControl {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws://"+endpoint, &websocket.DialOptions{HTTPClient: loopbackHTTP})
	if err != nil {
		t.Fatalf("control connection: %v", err)
	}
	ws.SetReadLimit(maxSoloistFrame)
	t.Cleanup(func() { _ = ws.CloseNow() })
	return &fakeControl{t: t, ws: ws}
}

// try writes one message and waits for the reply of the given type. It is
// safe to call from any goroutine.
func (c *fakeControl) try(msg map[string]any, replyType string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
	defer cancel()
	b, _ := json.Marshal(msg)
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
		return fmt.Errorf("control write: %w", err)
	}
	for {
		_, data, err := c.ws.Read(ctx)
		if err != nil {
			return fmt.Errorf("control read (waiting for %s): %w", replyType, err)
		}
		var m struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &m)
		if m.Type == "error" {
			return fmt.Errorf("control command %v failed: %s", msg, m.Message)
		}
		if m.Type == replyType {
			return nil
		}
	}
}

// send is try for the test goroutine: a failure ends the test.
func (c *fakeControl) send(msg map[string]any, replyType string) {
	c.t.Helper()
	if err := c.try(msg, replyType); err != nil {
		c.t.Fatal(err)
	}
}

// fake runs a test-only action in the fake.
func (c *fakeControl) fake(action string, extra map[string]any) {
	c.t.Helper()
	msg := map[string]any{"type": "fake", "action": action}
	for k, v := range extra {
		msg[k] = v
	}
	c.send(msg, "fake_done")
}

// fire sends a test-only action that ends the process, so no reply comes.
func (c *fakeControl) fire(action string, extra map[string]any) {
	c.t.Helper()
	msg := map[string]any{"type": "fake", "action": action}
	for k, v := range extra {
		msg[k] = v
	}
	b, _ := json.Marshal(msg)
	ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
		c.t.Fatalf("control write: %v", err)
	}
}

// command sends a documented Soloist command, as another client would.
func (c *fakeControl) command(name string, extra map[string]any) {
	c.t.Helper()
	msg := map[string]any{"type": "command", "command": name}
	for k, v := range extra {
		msg[k] = v
	}
	c.send(msg, "command_result")
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
	t.Cleanup(cancel)
	return ctx
}

// nextEvent reads events until one satisfies want.
func nextEvent[T Event](t *testing.T, ch <-chan Event, want func(T) bool) T {
	t.Helper()
	deadline := time.NewTimer(waitTimeout)
	defer deadline.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("event channel closed while waiting for %T", *new(T))
			}
			if e, ok := ev.(T); ok && (want == nil || want(e)) {
				return e
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for %T", *new(T))
		}
	}
}
