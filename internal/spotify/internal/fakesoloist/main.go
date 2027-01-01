// Command fakesoloist is a stand-in for Spotify Soloist, used only by the
// tests of internal/spotify. It accepts Soloist's documented command line,
// serves the documented WebSocket protocol on --ws with made-up tracks, and
// can be told to exit with code 10, to crash, or to stop answering.
//
// It plays no audio, talks to nobody but its WebSocket clients, and is
// never built into Flow.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

// settings is read from fake.json next to the executable, so each test can
// have its own copy of the program with its own behaviour.
type settings struct {
	VersionOutput string `json:"version_output"` // what --version prints; "" = a build ten days old
	VersionExit   int    `json:"version_exit"`
	RequireAPIKey bool   `json:"require_api_key"` // exit 1 unless setup-api-key saved a key
	ExitOnStart   []int  `json:"exit_on_start"`   // exit code for start 1, 2, ...; 0 = run
	LoggedOut     bool   `json:"logged_out"`      // start without a Spotify Connect session
	NoWebSocket   bool   `json:"no_websocket"`    // start without the WebSocket, as Soloist does when the port is taken
	SpawnChild    string `json:"spawn_child"`     // host:port a child process connects to and holds open
	KeyError      string `json:"key_error"`       // setup-api-key fails with this text
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

func loadSettings() settings {
	var s settings
	if b, err := os.ReadFile(filepath.Join(exeDir(), "fake.json")); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "soloist: "+format+"\n", args...)
	os.Exit(1)
}

func main() {
	args := os.Args[1:]
	if len(args) == 2 && args[0] == "--fake-child" {
		holdOpen(args[1])
		return
	}
	cfg := loadSettings()
	if len(args) > 0 && args[0] == "setup-api-key" {
		if cfg.KeyError != "" {
			fail("%s", cfg.KeyError)
		}
		setupAPIKey(args[1:])
		return
	}

	opt := map[string]string{}
	var flags []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		value := func() string {
			if i+1 >= len(args) {
				fail("option %s needs a value", a)
			}
			i++
			return args[i]
		}
		switch a {
		case "-V", "--version":
			out := cfg.VersionOutput
			if out == "" {
				built := time.Now().Add(-10 * 24 * time.Hour).UTC()
				out = fmt.Sprintf("Soloist 2.1.0.0 build %d (%s) (gfake0000) %s/%s",
					built.Unix(), built.Format("20060102"), runtime.GOOS, runtime.GOARCH)
			}
			fmt.Println(out)
			os.Exit(cfg.VersionExit)
		case "-n", "--device-name":
			opt["device-name"] = value()
		case "-w", "--ws":
			opt["ws"] = value()
		case "-d", "--audio-device":
			opt["audio-device"] = value()
		case "--volume-normalization":
			opt["volume-normalization"] = value()
		case "-i", "--initial-volume":
			opt["initial-volume"] = value()
		case "-D", "--data-dir":
			opt["data-dir"] = value()
		case "-C", "--cache-dir":
			opt["cache-dir"] = value()
		case "--integrator-name":
			opt["integrator-name"] = value()
		case "-e", "--exclusive":
			flags = append(flags, "exclusive")
		case "--volume-passthrough":
			flags = append(flags, "volume-passthrough")
		case "-v", "--verbose":
			flags = append(flags, "verbose")
		default:
			fail("unknown option %s", a)
		}
	}
	if opt["device-name"] == "" {
		fail("--device-name is required")
	}

	// Count starts, so a test can give each start its own fate and read the
	// command line of any of them.
	dir := exeDir()
	f, err := os.OpenFile(filepath.Join(dir, "starts"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fail("cannot count starts: %v", err)
	}
	_, _ = f.Write([]byte{'x'})
	_ = f.Close()
	st, _ := os.Stat(filepath.Join(dir, "starts"))
	n := int(st.Size())
	record, _ := json.Marshal(map[string]any{"args": args, "options": opt, "flags": flags, "pid": os.Getpid()})
	_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("start-%d.json", n)), record, 0o600)

	if cfg.RequireAPIKey {
		data := opt["data-dir"]
		if data == "" {
			data = dir
		}
		if _, err := os.Stat(filepath.Join(data, "fake-api-key")); err != nil {
			fail("no API key saved. Run: soloist setup-api-key")
		}
	}
	if n <= len(cfg.ExitOnStart) && cfg.ExitOnStart[n-1] != 0 {
		code := cfg.ExitOnStart[n-1]
		if code == 10 {
			fmt.Fprintln(os.Stderr, "soloist: this build has expired")
		} else {
			fmt.Fprintln(os.Stderr, "soloist: simulated failure")
		}
		os.Exit(code)
	}
	if cfg.SpawnChild != "" {
		child := exec.Command(os.Args[0], "--fake-child", cfg.SpawnChild)
		if err := child.Start(); err != nil {
			fail("cannot start child: %v", err)
		}
	}

	volume := 40 // Soloist's documented default
	if v, err := strconv.Atoi(opt["initial-volume"]); err == nil {
		volume = v
	}
	srv := &server{
		deviceName: opt["device-name"],
		loggedIn:   !cfg.LoggedOut,
		status:     "idle",
		volume:     volume,
		repeat:     "off",
		clients:    map[*client]struct{}{},
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		os.Exit(0) // normal daemon shutdown
	}()

	if opt["ws"] == "" || cfg.NoWebSocket {
		if cfg.NoWebSocket {
			fmt.Fprintln(os.Stderr, "soloist: warning: WebSocket server could not listen")
		}
		select {}
	}
	ln, err := net.Listen("tcp", opt["ws"])
	if err != nil {
		fmt.Fprintln(os.Stderr, "soloist: warning: WebSocket server could not listen:", err)
		select {}
	}
	fmt.Fprintln(os.Stderr, "soloist: build expires in 80 days")
	_ = http.Serve(ln, http.HandlerFunc(srv.serve))
}

// holdOpen is the child process of the SpawnChild setting: it connects to
// the test and stays, ignoring polite stop signals, so the test can see
// whether stopping Soloist also stops what Soloist started.
func holdOpen(addr string) {
	signal.Ignore(os.Interrupt, syscall.SIGTERM)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		os.Exit(1)
	}
	_, _ = fmt.Fprintf(conn, "%d\n", os.Getpid())
	select {}
}

func setupAPIKey(args []string) {
	data := exeDir()
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-D", "--data-dir":
			if i+1 >= len(args) {
				fail("option %s needs a value", args[i])
			}
			i++
			data = args[i]
		default:
			fail("setup-api-key accepts only --data-dir")
		}
	}
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	key := strings.TrimRight(line, "\r\n")
	if key == "" || strings.ContainsAny(key, " \t") {
		fail("the key must be 1 to 4096 printable ASCII characters without spaces")
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		fail("%v", err)
	}
	if err := os.WriteFile(filepath.Join(data, "fake-api-key"), []byte(key), 0o600); err != nil {
		fail("%v", err)
	}
	fmt.Println("API key saved.")
}

type entity struct {
	URI         string         `json:"uri"`
	EntityType  string         `json:"entity_type"`
	Decorations map[string]any `json:"decorations"`
}

type queueEntry struct {
	UID    string `json:"uid"`
	Source string `json:"source"`
	Item   entity `json:"item"`
}

type client struct {
	ws *websocket.Conn
	mu sync.Mutex
}

func (c *client) send(v any) {
	b, _ := json.Marshal(v)
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.ws.Write(ctx, websocket.MessageText, b)
}

// server is the pretend player. Its catalogue is invented: a context
// "spotify:album:X" or "spotify:playlist:X" holds five tracks named
// "Track 1 of X" to "Track 5 of X".
type server struct {
	mu         sync.Mutex
	deviceName string
	loggedIn   bool
	active     bool
	hang       bool // stop answering commands
	status     string
	volume     int
	shuffle    bool
	repeat     string
	context    entity
	tracks     []entity
	index      int
	queued     []queueEntry
	positionMs int64
	lossless   bool
	clients    map[*client]struct{}
}

const trackMs = 200000

func track(ctx string, n int) entity {
	id := ctx[strings.LastIndex(ctx, ":")+1:]
	return entity{
		URI:        fmt.Sprintf("spotify:track:%s%d", id, n),
		EntityType: "track",
		Decorations: map[string]any{
			"identity": map[string]any{"name": fmt.Sprintf("Track %d of %s", n, id)},
			"visual_identity": map[string]any{"cover": []map[string]any{
				{"url": "https://images.invalid/" + id + "-small", "size": "small"},
				{"url": "https://images.invalid/" + id + "-xlarge", "size": "xlarge"},
			}},
			"parent": map[string]any{"entity": map[string]any{
				"uri": "spotify:album:" + id, "entity_type": "album",
				"decorations": map[string]any{"identity": map[string]any{"name": "Album " + id}},
			}},
			"creators": []map[string]any{{"entity": map[string]any{
				"uri": "spotify:artist:" + id, "entity_type": "artist",
				"decorations": map[string]any{"identity": map[string]any{"name": "Artist " + id}},
			}}},
			"playback": map[string]any{"duration_ms": trackMs, "content_ratings": []string{}},
		},
	}
}

func single(uri string) entity {
	id := uri[strings.LastIndex(uri, ":")+1:]
	e := track("spotify:album:"+id, 1)
	e.URI = uri
	return e
}

func (s *server) broadcast(v any) {
	for c := range s.clients {
		c.send(v)
	}
}

func (s *server) authState() map[string]any {
	return map[string]any{"type": "auth_state", "logged_in": s.loggedIn, "is_active": s.active, "device_name": s.deviceName}
}

func (s *server) position() map[string]any {
	speed := 0.0
	if s.status == "playing" {
		speed = 1.0
	}
	return map[string]any{"position_ms": s.positionMs, "timestamp_ms": time.Now().UnixMilli(), "speed": speed}
}

func (s *server) options() map[string]any {
	return map[string]any{"shuffle": s.shuffle, "repeat": s.repeat, "playback_speed": 1.0, "modes": map[string]any{}}
}

func (s *server) current() entity {
	if s.index >= 0 && s.index < len(s.tracks) {
		return s.tracks[s.index]
	}
	return entity{Decorations: map[string]any{}}
}

func (s *server) playbackState() map[string]any {
	quality := map[string]any{"tier": "unknown", "source_bit_depth": nil}
	if s.status != "idle" {
		quality = map[string]any{"tier": "very_high", "source_bit_depth": nil}
		if s.lossless {
			quality = map[string]any{"tier": "lossless", "source_bit_depth": 24}
		}
	}
	actions := map[string]any{"add_to_queue": map[string]any{}, "shuffle": map[string]any{}, "set_repeat": map[string]any{}}
	if len(s.tracks) > 0 {
		actions["seek"] = map[string]any{}
		if s.status == "playing" {
			actions["pause"] = map[string]any{}
		} else {
			actions["play"] = map[string]any{}
		}
		if s.index < len(s.tracks)-1 || len(s.queued) > 0 {
			actions["skip_next"] = map[string]any{}
		}
		actions["skip_prev"] = map[string]any{}
	}
	return map[string]any{
		"type": "playback_state", "status": s.status, "audio_quality": quality,
		"item": s.current(), "context": s.context, "position": s.position(),
		"volume": s.volume, "is_active": s.active, "options": s.options(), "available_actions": actions,
	}
}

func (s *server) queue(limit int) map[string]any {
	prev := []queueEntry{}
	for i := s.index - 1; i >= 0; i-- { // most recently played first
		prev = append(prev, queueEntry{UID: s.tracks[i].URI, Source: "context", Item: s.tracks[i]})
	}
	up := append([]queueEntry{}, s.queued...)
	for i := s.index + 1; i < len(s.tracks); i++ {
		up = append(up, queueEntry{UID: s.tracks[i].URI, Source: "context", Item: s.tracks[i]})
	}
	if limit > 0 {
		prev, up = prev[:min(limit, len(prev))], up[:min(limit, len(up))]
	}
	return map[string]any{"type": "queue_changed", "previous": prev, "upcoming": up}
}

func (s *server) serve(w http.ResponseWriter, r *http.Request) {
	// Like Soloist, the fake checks neither Origin nor any credential.
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	c := &client{ws: ws}
	s.mu.Lock()
	s.clients[c] = struct{}{}
	c.send(s.authState())
	if s.loggedIn {
		c.send(s.playbackState())
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		s.mu.Unlock()
	}()
	for {
		_, data, err := ws.Read(context.Background())
		if err != nil {
			return
		}
		s.handle(c, data)
	}
}

type message struct {
	Type       string          `json:"type"`
	Command    string          `json:"command"`
	URI        string          `json:"uri"`
	PositionMs *float64        `json:"position_ms"`
	Volume     *float64        `json:"volume"`
	Enabled    *bool           `json:"enabled"`
	Limit      *int            `json:"limit"`
	Action     string          `json:"action"` // type "fake" only
	Code       int             `json:"code"`
	Event      json.RawMessage `json:"event"`
}

func (s *server) handle(c *client, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func(msg string) { c.send(map[string]any{"type": "error", "message": msg}) }

	var m message
	if err := json.Unmarshal(data, &m); err != nil {
		fail("malformed JSON")
		return
	}
	if m.Type == "fake" {
		s.testAction(c, m)
		return
	}
	if m.Type != "command" {
		fail("unknown message type")
		return
	}
	if s.hang {
		return
	}
	if m.Command == "get_auth_state" {
		c.send(s.authState())
		return
	}
	if !s.loggedIn {
		fail("command requires authentication")
		return
	}
	ok := func() { c.send(map[string]any{"type": "command_result", "command": m.Command}) }

	switch m.Command {
	case "get_state":
		c.send(s.playbackState())
	case "get_queue":
		limit := 0
		if m.Limit != nil {
			if *m.Limit < 0 {
				fail("invalid limit")
				return
			}
			limit = *m.Limit
		}
		c.send(s.queue(limit))
	case "play":
		if m.URI != "" {
			parts := strings.Split(m.URI, ":")
			if len(parts) != 3 || parts[0] != "spotify" {
				fail("invalid uri")
				return
			}
			switch parts[1] {
			case "track", "episode":
				s.context = entity{URI: m.URI, EntityType: parts[1], Decorations: map[string]any{}}
				s.tracks = []entity{single(m.URI)}
			case "album", "playlist":
				s.context = entity{URI: m.URI, EntityType: parts[1], Decorations: map[string]any{
					"identity": map[string]any{"name": "Context " + parts[2]}}}
				s.tracks = nil
				for n := 1; n <= 5; n++ {
					s.tracks = append(s.tracks, track(m.URI, n))
				}
			default:
				fail("uri is not playable")
				return
			}
			s.index, s.positionMs, s.queued = 0, 0, nil
			s.lossless = strings.Contains(m.URI, "lossless")
		} else if len(s.tracks) == 0 {
			fail("nothing to resume")
			return
		}
		s.status = "playing"
		s.active = true
		ok()
		if m.URI != "" {
			s.broadcast(map[string]any{"type": "context_changed", "context": s.context})
			s.broadcast(map[string]any{"type": "track_changed", "item": s.current()})
			s.broadcast(s.queue(10))
		}
		s.broadcast(map[string]any{"type": "playback_changed", "status": s.status})
		s.broadcast(s.playbackState())
	case "pause":
		s.status = "paused"
		ok()
		s.broadcast(map[string]any{"type": "playback_changed", "status": s.status})
		s.broadcast(map[string]any{"type": "position_sync", "position": s.position()})
		s.broadcast(s.playbackState())
	case "skip_next", "skip_prev":
		if len(s.tracks) == 0 {
			fail("nothing is playing")
			return
		}
		switch {
		case m.Command == "skip_next" && len(s.queued) > 0:
			s.tracks = append(s.tracks[:s.index+1], append([]entity{s.queued[0].Item}, s.tracks[s.index+1:]...)...)
			s.queued = s.queued[1:]
			s.index++
		case m.Command == "skip_next" && s.index < len(s.tracks)-1:
			s.index++
		case m.Command == "skip_prev" && s.index > 0:
			s.index--
		}
		s.positionMs = 0
		ok()
		s.broadcast(map[string]any{"type": "track_changed", "item": s.current()})
		s.broadcast(s.queue(10))
		s.broadcast(s.playbackState())
	case "seek":
		if m.PositionMs == nil || *m.PositionMs < 0 {
			fail("missing or invalid position_ms")
			return
		}
		if len(s.tracks) == 0 || *m.PositionMs > trackMs {
			fail("seek failed")
			return
		}
		s.positionMs = int64(*m.PositionMs)
		ok()
		s.broadcast(map[string]any{"type": "position_sync", "position": s.position()})
	case "set_volume":
		if m.Volume == nil || *m.Volume < 0 || *m.Volume > 100 || *m.Volume != float64(int(*m.Volume)) {
			fail("volume must be an integer from 0 to 100")
			return
		}
		s.volume = int(*m.Volume)
		ok()
		s.broadcast(map[string]any{"type": "volume_changed", "volume": s.volume})
	case "set_shuffle", "set_repeat_context", "set_repeat_track":
		if m.Enabled == nil {
			fail("missing enabled")
			return
		}
		switch m.Command {
		case "set_shuffle":
			s.shuffle = *m.Enabled
		case "set_repeat_context":
			if *m.Enabled {
				s.repeat = "context"
			} else if s.repeat == "context" {
				s.repeat = "off"
			}
		case "set_repeat_track":
			if *m.Enabled {
				s.repeat = "track"
			} else if s.repeat == "track" {
				s.repeat = "off"
			}
		}
		ok()
		s.broadcast(map[string]any{"type": "options_changed", "options": s.options()})
	case "add_to_queue":
		if !strings.HasPrefix(m.URI, "spotify:track:") {
			fail("add_to_queue needs a track uri")
			return
		}
		s.queued = append(s.queued, queueEntry{UID: m.URI, Source: "queue", Item: single(m.URI)})
		ok()
		s.broadcast(s.queue(10))
	case "activate", "deactivate":
		s.active = m.Command == "activate"
		ok()
		s.broadcast(map[string]any{"type": "device_changed", "is_active": s.active, "device_name": s.deviceName})
	default:
		fail("unknown command")
	}
}

// testAction handles {"type":"fake",...}: controls for the tests that the
// real Soloist does not have.
func (s *server) testAction(c *client, m message) {
	switch m.Action {
	case "exit":
		os.Exit(m.Code)
	case "login":
		s.loggedIn = true
		s.broadcast(s.authState())
	case "logout":
		s.loggedIn, s.active = false, false
		s.broadcast(s.authState())
	case "hang":
		s.hang = true
	case "drop":
		for other := range s.clients {
			if other != c {
				_ = other.ws.CloseNow()
			}
		}
	case "emit":
		var v any
		if json.Unmarshal(m.Event, &v) == nil {
			s.broadcast(v)
		}
	}
	c.send(map[string]any{"type": "fake_done", "action": m.Action})
}
