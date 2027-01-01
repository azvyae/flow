package spotify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// NormalizationMode is Soloist's --volume-normalization setting.
type NormalizationMode string

// Loudness normalization modes. Soloist saves an explicit choice in its
// data directory; NormalizationAuto keeps whatever was saved.
const (
	NormalizationAuto   NormalizationMode = ""
	NormalizationOff    NormalizationMode = "off"
	NormalizationQuiet  NormalizationMode = "quiet"
	NormalizationNormal NormalizationMode = "normal"
	NormalizationLoud   NormalizationMode = "loud"
)

// NormalizationFor maps Flow's on/off setting to a Soloist mode. Off means
// Soloist does not change the samples for loudness.
func NormalizationFor(on bool) NormalizationMode {
	if on {
		return NormalizationNormal
	}
	return NormalizationOff
}

// DefaultDeviceName is the name the Soloist device gets in Spotify's device
// picker when none is configured.
const DefaultDeviceName = "Flow"

// Options are Soloist's start-up settings. Changing any of them restarts
// Soloist, because it reads them only from its command line.
type Options struct {
	// DeviceName is the name shown in Spotify's device picker.
	DeviceName string
	// AudioDevice selects the output: a PipeWire node name on Linux, a Core
	// Audio device UID on macOS, a WASAPI endpoint ID on Windows. "" means
	// the system default. PulseAudio cannot select a device.
	AudioDevice string
	// Exclusive asks for sole access to the output while Soloist plays
	// (PipeWire, macOS, Windows).
	Exclusive bool
	// Normalization is the loudness normalization mode.
	Normalization NormalizationMode
	// VolumePassthrough makes Soloist report volume changes without scaling
	// its output; the application then has to apply volume and mute itself.
	VolumePassthrough bool
	// InitialVolume is the volume Soloist starts at, 0 to 100. nil means the
	// last volume Flow saw, or Soloist's default (40) on the first start.
	InitialVolume *int
	// DataDir and CacheDir override Soloist's own directories. "" keeps
	// Soloist's defaults, which is where "soloist setup-api-key" run in a
	// terminal saves the API key and where the device's session lives.
	DataDir  string
	CacheDir string
	// IntegratorName, when set, is passed as --integrator-name so Spotify
	// can see which integration drives Soloist. ASCII letters, digits,
	// underscores, hyphens and periods only.
	IntegratorName string
}

func (o Options) deviceName() string {
	if n := cleanDeviceName(o.DeviceName); n != "" {
		return n
	}
	return DefaultDeviceName
}

// equal compares everything that needs a restart. InitialVolume only
// matters at start-up and is left out.
func (o Options) equal(p Options) bool {
	return o.deviceName() == p.deviceName() && o.AudioDevice == p.AudioDevice && o.Exclusive == p.Exclusive &&
		o.Normalization == p.Normalization && o.VolumePassthrough == p.VolumePassthrough &&
		o.DataDir == p.DataDir && o.CacheDir == p.CacheDir && o.IntegratorName == p.IntegratorName
}

// cleanDeviceName keeps a device name printable and of sane length.
func cleanDeviceName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 64 {
		s = strings.TrimSpace(string(r[:64]))
	}
	return s
}

func validIntegratorName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
		default:
			return false
		}
	}
	return true
}

// soloistArgs builds Soloist's command line. The WebSocket is always bound
// to the loopback address, on the port Flow chose for this start. The API
// key is never passed here: command lines are visible to other programs.
func soloistArgs(o Options, port int, volume *int) []string {
	args := []string{
		"--device-name", o.deviceName(),
		"--ws", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
	}
	if o.AudioDevice != "" {
		args = append(args, "--audio-device", o.AudioDevice)
	}
	if o.Exclusive {
		args = append(args, "--exclusive")
	}
	if o.Normalization != NormalizationAuto {
		args = append(args, "--volume-normalization", string(o.Normalization))
	}
	if o.VolumePassthrough {
		args = append(args, "--volume-passthrough")
	}
	if volume != nil {
		args = append(args, "--initial-volume", strconv.Itoa(max(0, min(100, *volume))))
	}
	if o.DataDir != "" {
		args = append(args, "--data-dir", o.DataDir)
	}
	if o.CacheDir != "" {
		args = append(args, "--cache-dir", o.CacheDir)
	}
	if validIntegratorName(o.IntegratorName) {
		args = append(args, "--integrator-name", o.IntegratorName)
	}
	return args
}

// SoloistState is where the supervised Soloist process stands.
type SoloistState string

// States of the Soloist supervisor.
const (
	SoloistStopped    SoloistState = "stopped"    // not wanted
	SoloistNotFound   SoloistState = "not_found"  // no usable executable
	SoloistStarting   SoloistState = "starting"   // process is up, socket not connected yet
	SoloistRunning    SoloistState = "running"    // socket connected
	SoloistRestarting SoloistState = "restarting" // waiting to start again after it stopped
	SoloistExpired    SoloistState = "expired"    // the build is past its 90 days; not restarted
	SoloistFailed     SoloistState = "failed"     // gave up after repeated failures; Restart tries again
)

// SoloistStatus is a snapshot of the supervisor.
type SoloistStatus struct {
	State SoloistState
	// Path is the executable in use ("" when none was found), Found whether
	// one was found, Info what "--version" said about it.
	Path  string
	Found bool
	Info  BinaryInfo
	// Running is true while the process is alive, Connected while the
	// WebSocket is open.
	Running   bool
	Connected bool
	// Endpoint is the loopback address of the WebSocket of this run.
	Endpoint string
	// LoggedIn, Active and DeviceName are what Soloist last reported.
	LoggedIn   bool
	Active     bool
	DeviceName string
	// Err is why Soloist is not running, when it should be.
	Err error
	// Wanted is true while the supervisor means to keep Soloist running: it
	// has not been told to stop and has not given up.
	Wanted bool
	// InspectErr is what was wrong with the executable when it was last
	// looked at, also while Soloist is not wanted.
	InspectErr error
	// Starts counts how many times the process has been started.
	Starts int
}

// run numbers the live process, 0 when there is none.
func (s SoloistStatus) run() int {
	if s.Running {
		return s.Starts
	}
	return 0
}

// ManagerConfig tunes the supervisor. The zero value is what Flow uses.
type ManagerConfig struct {
	Logger *slog.Logger
	// Backoff is the wait before restart number n (1, 2, ...) after Soloist
	// stopped by itself. Default: 1 s doubling up to 30 s.
	Backoff func(failures int) time.Duration
	// MaxFailures is how many restarts in a row are tried before giving up.
	// Default 6. A run that lasted StableAfter counts as healthy and resets
	// the count.
	MaxFailures int
	StableAfter time.Duration // default 1 minute
	// ConnectTimeout is how long the WebSocket may stay unreachable while
	// the process is alive before the process is replaced. Default 20 s.
	ConnectTimeout time.Duration
	// CommandTimeout is how long one command may wait for its answer.
	// Default 5 s (seek: twice that, because Soloist waits for the player).
	CommandTimeout time.Duration
	// StopGrace is how long Soloist gets to exit after a polite stop before
	// its process group is killed. Default 3 s.
	StopGrace time.Duration
	// ReleaseSettle is how long Soloist keeps running after it gave up its
	// place as the active device, so that the news reaches Spotify.
	ReleaseSettle time.Duration
}

func (c ManagerConfig) withDefaults() ManagerConfig {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Backoff == nil {
		c.Backoff = func(failures int) time.Duration {
			d := time.Second << min(max(failures-1, 0), 5)
			return min(d, 30*time.Second)
		}
	}
	if c.MaxFailures <= 0 {
		c.MaxFailures = 6
	}
	if c.StableAfter <= 0 {
		c.StableAfter = time.Minute
	}
	if c.ConnectTimeout <= 0 {
		c.ConnectTimeout = 20 * time.Second
	}
	if c.CommandTimeout <= 0 {
		c.CommandTimeout = 5 * time.Second
	}
	if c.StopGrace <= 0 {
		c.StopGrace = 3 * time.Second
	}
	if c.ReleaseSettle <= 0 {
		c.ReleaseSettle = 400 * time.Millisecond
	}
	return c
}

// Soloist finds, runs and supervises the user's Soloist executable and
// talks to its WebSocket. It is safe for concurrent use. Close must be
// called before Flow exits.
type Soloist struct {
	cfg  ManagerConfig
	log  *slog.Logger
	wake chan struct{} // tells the supervisor that something it watches changed
	done chan struct{} // closed when the supervisor has ended

	mu         sync.Mutex
	path       string // configured path, "" = look on $PATH
	opts       Options
	gen        uint64 // bumped when path or options change
	want       bool
	parked     bool // waiting for the user: not found, expired or given up
	closed     bool
	state      SoloistState
	resolved   string
	found      bool
	info       BinaryInfo
	infoKey    string // path, size and time of the inspected file
	inspectErr error
	running    bool
	pid        int
	endpoint   string
	conn       *soloistConn
	loggedIn   bool
	active     bool
	deviceName string
	lastVolume *int
	lastErr    error
	starts     int
	childDone  chan struct{} // closed when the current child is gone
	hooks      []func(Event)
	statusFns  []func()
	subs       map[*eventSub]struct{}
}

// NewSoloist returns a supervisor that is not running yet: call Configure,
// then Start.
func NewSoloist(cfg ManagerConfig) *Soloist {
	cfg = cfg.withDefaults()
	m := &Soloist{
		cfg:   cfg,
		log:   cfg.Logger,
		wake:  make(chan struct{}, 1),
		done:  make(chan struct{}),
		state: SoloistStopped,
		subs:  make(map[*eventSub]struct{}),
	}
	go m.supervise()
	return m
}

func (m *Soloist) poke() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Configure sets the executable path ("" = look on $PATH) and the start-up
// options. A running Soloist is restarted when either changed.
func (m *Soloist) Configure(path string, opts Options) {
	path = strings.TrimSpace(path)
	m.mu.Lock()
	changed := path != m.path || !opts.equal(m.opts)
	m.path = path
	m.opts = opts
	if changed {
		m.gen++
		m.parked = false
	}
	m.mu.Unlock()
	if changed {
		m.poke()
	}
}

// Start makes the supervisor run Soloist and keep it running.
func (m *Soloist) Start() {
	m.mu.Lock()
	changed := !m.want
	m.want = true
	m.mu.Unlock()
	if changed {
		m.poke()
	}
}

// Restart tries again after the supervisor gave up, or after the user
// replaced an expired build. It also restarts a running Soloist.
func (m *Soloist) Restart() {
	m.mu.Lock()
	m.gen++
	m.parked = false
	m.infoKey = ""
	m.mu.Unlock()
	m.poke()
}

// halt asks for Soloist to be stopped and returns at once. It returns the
// channel that closes when the running process is gone, or nil when there
// is none.
func (m *Soloist) halt() <-chan struct{} {
	m.mu.Lock()
	m.want = false
	ch := m.childDone
	m.mu.Unlock()
	m.poke()
	return ch
}

// Stop stops Soloist and its whole process group, and waits until it is
// gone or ctx ends.
func (m *Soloist) Stop(ctx context.Context) error {
	ch := m.halt()
	if ch == nil {
		return nil
	}
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops Soloist for good and releases everything. It returns once the
// process group is gone.
func (m *Soloist) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		<-m.done
		return nil
	}
	m.closed = true
	m.want = false
	m.mu.Unlock()
	m.poke()
	<-m.done
	m.mu.Lock()
	subs := m.subs
	m.subs = map[*eventSub]struct{}{}
	m.mu.Unlock()
	for s := range subs {
		s.close()
	}
	return nil
}

// PID is the live process, 0 when there is none.
func (m *Soloist) PID() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running {
		return 0
	}
	return m.pid
}

// Status returns a snapshot.
func (m *Soloist) Status() SoloistStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return SoloistStatus{
		State:      m.state,
		Path:       m.resolved,
		Found:      m.found,
		Info:       m.info,
		Running:    m.running,
		Connected:  m.conn != nil,
		Endpoint:   m.endpoint,
		LoggedIn:   m.loggedIn,
		Active:     m.active,
		DeviceName: m.deviceName,
		Err:        m.lastErr,
		Wanted:     m.want && !m.parked && !m.closed,
		InspectErr: m.inspectErr,
		Starts:     m.starts,
	}
}

// onStatus registers a function called after every status change. It is
// called without locks held and must not block.
func (m *Soloist) onStatus(fn func()) {
	m.mu.Lock()
	m.statusFns = append(m.statusFns, fn)
	m.mu.Unlock()
}

// onEvent registers a function called for every event, in order, on the
// connection's reader goroutine. It must not block and must not send
// commands (the answer would be read by the goroutine it is blocking).
func (m *Soloist) onEvent(fn func(Event)) {
	m.mu.Lock()
	m.hooks = append(m.hooks, fn)
	m.mu.Unlock()
}

func (m *Soloist) notifyStatus() {
	m.mu.Lock()
	fns := append([]func(){}, m.statusFns...)
	m.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// set applies a change to the status under the lock and then tells the
// listeners.
func (m *Soloist) set(change func()) {
	m.mu.Lock()
	change()
	m.mu.Unlock()
	m.notifyStatus()
}

// dispatch takes one event from the connection: it keeps the fields the
// status needs, then hands the event to hooks and subscribers.
func (m *Soloist) dispatch(ev Event) {
	m.mu.Lock()
	statusChanged := false
	switch e := ev.(type) {
	case AuthStateEvent:
		statusChanged = m.loggedIn != e.LoggedIn || m.active != e.IsActive || m.deviceName != e.DeviceName
		m.loggedIn, m.active, m.deviceName = e.LoggedIn, e.IsActive, e.DeviceName
	case DeviceChangedEvent:
		statusChanged = m.active != e.IsActive || (e.DeviceName != "" && m.deviceName != e.DeviceName)
		m.active = e.IsActive
		if e.DeviceName != "" {
			m.deviceName = e.DeviceName
		}
	case PlaybackStateEvent:
		statusChanged = m.active != e.IsActive
		m.active = e.IsActive
		v := e.Volume
		m.lastVolume = &v
	case VolumeChangedEvent:
		v := e.Volume
		m.lastVolume = &v
	case ConnectionEvent:
		if !e.Connected {
			statusChanged = m.loggedIn || m.active
			m.loggedIn, m.active = false, false
		}
	}
	hooks := append([]func(Event){}, m.hooks...)
	subs := make([]*eventSub, 0, len(m.subs))
	for s := range m.subs {
		subs = append(subs, s)
	}
	m.mu.Unlock()

	for _, h := range hooks {
		h(ev)
	}
	for _, s := range subs {
		s.push(ev)
	}
	if statusChanged {
		m.notifyStatus()
	}
}

// Subscribe returns a channel of Soloist's events, in order, and a function
// that ends the subscription. A subscriber that stops reading does not hold
// anything up: beyond 1024 waiting events the oldest are dropped, and the
// next playback_state snapshot brings it back in step.
func (m *Soloist) Subscribe() (<-chan Event, func()) {
	s := newEventSub()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		s.close()
		return s.out, func() {}
	}
	m.subs[s] = struct{}{}
	m.mu.Unlock()
	return s.out, func() {
		m.mu.Lock()
		delete(m.subs, s)
		m.mu.Unlock()
		s.close()
	}
}

// supervise is the one goroutine that starts, watches and stops Soloist.
func (m *Soloist) supervise() {
	defer close(m.done)
	failures := 0
	for {
		// Sleep until Soloist is wanted. Nothing ticks while idle.
		m.mu.Lock()
		for !m.closed && (!m.want || m.parked) {
			if !m.want && m.state != SoloistStopped {
				m.state = SoloistStopped
				m.lastErr = nil
				m.mu.Unlock()
				m.notifyStatus()
				m.mu.Lock()
				continue
			}
			m.mu.Unlock()
			<-m.wake
			failures = 0
			m.mu.Lock()
		}
		if m.closed {
			m.state = SoloistStopped
			m.mu.Unlock()
			m.notifyStatus()
			return
		}
		gen, path, opts := m.gen, m.path, m.opts
		volume := opts.InitialVolume
		if m.lastVolume != nil {
			// A restart must not jump back to the start-up volume.
			volume = m.lastVolume
		}
		childDone := make(chan struct{})
		m.childDone = childDone
		m.mu.Unlock()

		started := time.Now()
		out := m.runOnce(gen, path, opts, volume)

		m.mu.Lock()
		m.childDone = nil
		m.running = false
		m.endpoint = ""
		m.mu.Unlock()
		close(childDone)

		switch out.kind {
		case runStopped:
			failures = 0
			continue
		case runParked:
			m.set(func() {
				// A change made while Soloist was being inspected wins.
				if m.gen == gen {
					m.parked = true
				}
				m.state, m.lastErr = out.state, out.err
			})
			continue
		}

		// Soloist stopped by itself.
		if time.Since(started) >= m.cfg.StableAfter {
			failures = 0
		}
		failures++
		if failures > m.cfg.MaxFailures {
			m.log.Warn("spotify: Soloist keeps stopping, giving up until asked again", "reason", logReason(out.err))
			m.set(func() {
				if m.gen == gen {
					m.parked = true
				}
				m.state, m.lastErr = SoloistFailed, out.err
			})
			continue
		}
		m.log.Info("spotify: Soloist stopped, starting it again", "attempt", failures, "reason", logReason(out.err))
		m.set(func() { m.state, m.lastErr = SoloistRestarting, out.err })
		if !m.waitBackoff(m.cfg.Backoff(failures), gen) {
			failures = 0
		}
	}
}

// waitBackoff waits before a restart. It returns false when the wait was
// cut short because the user changed something.
func (m *Soloist) waitBackoff(d time.Duration, gen uint64) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			return true
		case <-m.wake:
			m.mu.Lock()
			interrupted := m.closed || !m.want || m.gen != gen
			m.mu.Unlock()
			if interrupted {
				return false
			}
		}
	}
}

type runKind int

const (
	runStopped runKind = iota // stopped because Flow asked
	runParked                 // cannot run until the user does something
	runExited                 // stopped by itself
)

type runOutcome struct {
	kind  runKind
	state SoloistState
	err   error
}

// inspect finds and validates the executable, reusing the last result while
// the file is unchanged.
func (m *Soloist) inspect(ctx context.Context, path string) (BinaryInfo, error) {
	resolved, err := FindSoloist(path)
	if err != nil {
		m.set(func() {
			m.resolved, m.found, m.info, m.infoKey = "", false, BinaryInfo{}, ""
			m.inspectErr = err
		})
		return BinaryInfo{}, err
	}
	key := resolved
	if fi, serr := os.Stat(resolved); serr == nil {
		key = fmt.Sprintf("%s|%d|%d", resolved, fi.Size(), fi.ModTime().UnixNano())
	}
	m.mu.Lock()
	if m.infoKey == key {
		info := m.info
		m.mu.Unlock()
		return info, nil
	}
	m.mu.Unlock()

	info, err := InspectSoloist(ctx, resolved)
	m.set(func() {
		// An expired build is still Soloist; a file that does not answer
		// --version is not.
		m.resolved, m.info, m.inspectErr = resolved, info, err
		m.found = err == nil || errors.Is(err, ErrSoloistExpired)
		if err == nil {
			m.infoKey = key
		} else {
			m.infoKey = ""
		}
	})
	return info, err
}

// Inspect finds the configured executable and reads its version and expiry
// without starting it, so the interface can show them during setup.
func (m *Soloist) Inspect(ctx context.Context) (BinaryInfo, error) {
	m.mu.Lock()
	path := m.path
	m.mu.Unlock()
	return m.inspect(ctx, path)
}

// freeLoopbackPort asks the system for a port nobody uses right now.
func freeLoopbackPort() (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("spotify: no free port on 127.0.0.1: %w", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// runOnce runs Soloist once, from finding the executable to the moment its
// process group is gone.
func (m *Soloist) runOnce(gen uint64, path string, opts Options, volume *int) runOutcome {
	ictx, icancel := context.WithTimeout(context.Background(), 15*time.Second)
	info, err := m.inspect(ictx, path)
	icancel()
	switch {
	case errors.Is(err, ErrSoloistExpired):
		return runOutcome{kind: runParked, state: SoloistExpired, err: err}
	case errors.Is(err, ErrSoloistNotFound):
		return runOutcome{kind: runParked, state: SoloistNotFound, err: err}
	case err != nil:
		return runOutcome{kind: runParked, state: SoloistFailed, err: err}
	case info.Expired(time.Now()):
		return runOutcome{kind: runParked, state: SoloistExpired, err: ErrSoloistExpired}
	}

	port, err := freeLoopbackPort()
	if err != nil {
		return runOutcome{kind: runExited, err: err}
	}
	group, err := newChildGroup()
	if err != nil {
		return runOutcome{kind: runParked, state: SoloistFailed, err: err}
	}
	defer group.close()

	// Soloist's own output stays in memory, a few lines of it, so a failed
	// start can be explained. It is not written to Flow's log: it can name
	// what is playing, and nothing from Spotify goes to disk.
	tail := &tailBuffer{max: 4096}
	cmd := exec.Command(info.Path, soloistArgs(opts, port, volume)...)
	cmd.Stdin = nil
	cmd.Stdout = tail
	cmd.Stderr = tail
	cmd.WaitDelay = 2 * time.Second
	group.configure(cmd)

	startErr := make(chan error, 1)
	exited := make(chan error, 1)
	go func() {
		// On Linux this goroutine keeps its thread for the life of the
		// child; see lockChildThread.
		unlock := lockChildThread()
		defer unlock()
		if err := cmd.Start(); err != nil {
			startErr <- err
			return
		}
		startErr <- group.attach(cmd)
		exited <- cmd.Wait()
	}()
	if err := <-startErr; err != nil {
		if cmd.Process == nil {
			return runOutcome{kind: runExited, err: fmt.Errorf("%w: cannot start %s: %w", ErrSoloistInvalid, info.Path, err)}
		}
		// Started, but not inside its group or job: do not let it run
		// unsupervised.
		_ = cmd.Process.Kill()
		<-exited
		return runOutcome{kind: runExited, err: err}
	}

	endpoint := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	m.set(func() {
		m.state, m.lastErr = SoloistStarting, nil
		m.running, m.endpoint, m.pid = true, endpoint, cmd.Process.Pid
		m.starts++
	})

	cctx, ccancel := context.WithCancel(context.Background())
	unreachable := make(chan struct{})
	connDone := make(chan struct{})
	go func() {
		defer close(connDone)
		m.connectLoop(cctx, endpoint, unreachable)
	}()
	stopConn := func() {
		ccancel()
		<-connDone
	}

	stop := func() {
		_ = group.interrupt()
		t := time.NewTimer(m.cfg.StopGrace)
		defer t.Stop()
		select {
		case <-exited:
			// The leader is gone; make sure nothing it started stays.
			_ = group.kill()
			return
		case <-t.C:
		}
		if err := group.kill(); err != nil {
			// The group could not be signalled; at least end Soloist itself.
			_ = cmd.Process.Kill()
		}
		<-exited
	}

	for {
		select {
		case werr := <-exited:
			stopConn()
			_ = group.kill() // anything Soloist started goes with it
			code := -1
			var ee *exec.ExitError
			switch {
			case werr == nil:
				code = 0
			case errors.As(werr, &ee):
				code = ee.ExitCode()
			}
			xerr := &ExitError{Code: code, Output: tail.lastLines(3)}
			if code == ExitCodeExpired {
				return runOutcome{kind: runParked, state: SoloistExpired, err: xerr}
			}
			return runOutcome{kind: runExited, err: xerr}

		case <-unreachable:
			// Alive but its socket never answered. The reference says that
			// when Soloist cannot listen on the requested port it starts
			// without the WebSocket API; a new start gets a new port.
			stopConn()
			stop()
			return runOutcome{kind: runExited, err: fmt.Errorf("%w: its WebSocket on %s did not answer", ErrSoloistNotRunning, endpoint)}

		case <-m.wake:
			m.mu.Lock()
			restart := !m.closed && m.want
			keep := restart && m.gen == gen
			m.mu.Unlock()
			if keep {
				continue
			}
			if !restart {
				m.letGo()
			}
			stopConn()
			stop()
			return runOutcome{kind: runStopped}
		}
	}
}

// releaseTimeout bounds how long giving up the device may hold up a stop.
const releaseTimeout = 1500 * time.Millisecond

// letGo makes Soloist give up its place as the active device before it is
// stopped for good. Spotify is not told when an active device just
// disappears, and can then list every device of the account as unavailable
// (see docs/spotify.md, section 3).
func (m *Soloist) letGo() {
	m.mu.Lock()
	active := m.conn != nil && m.loggedIn && m.active
	m.mu.Unlock()
	if !active {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), releaseTimeout)
	defer cancel()
	if err := m.Release(ctx); err != nil {
		m.log.Debug("spotify: Soloist did not give up the device", "reason", logReason(err))
		return
	}
	_ = sleepContext(ctx, m.cfg.ReleaseSettle)
}

// connectLoop keeps a WebSocket to Soloist open for as long as ctx lives.
// It closes unreachable when the socket has been out of reach for longer
// than ConnectTimeout.
func (m *Soloist) connectLoop(ctx context.Context, endpoint string, unreachable chan<- struct{}) {
	for {
		deadline := time.Now().Add(m.cfg.ConnectTimeout)
		delay := 50 * time.Millisecond
		var conn *soloistConn
		for conn == nil {
			dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			c, err := dialSoloist(dctx, endpoint, m.dispatch)
			cancel()
			if err == nil {
				conn = c
				break
			}
			if ctx.Err() != nil {
				return
			}
			if time.Now().After(deadline) {
				close(unreachable)
				return
			}
			if sleepContext(ctx, delay) != nil {
				return
			}
			delay = min(delay*2, time.Second)
		}

		m.set(func() { m.conn, m.state = conn, SoloistRunning })
		m.dispatch(ConnectionEvent{Connected: true})
		conn.start()

		select {
		case <-conn.closed:
		case <-ctx.Done():
			conn.close()
			<-conn.closed
		}
		m.set(func() {
			m.conn = nil
			if m.state == SoloistRunning {
				m.state = SoloistStarting
			}
		})
		m.dispatch(ConnectionEvent{Connected: false})
		if ctx.Err() != nil {
			return
		}
	}
}

// logReason describes why Soloist stopped without quoting what it printed:
// Soloist's output can name what is playing, and Flow's log may be a file.
func logReason(err error) string {
	var xe *ExitError
	if errors.As(err, &xe) {
		return "exit code " + strconv.Itoa(xe.Code)
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

// tailBuffer keeps the last bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

// lastLines returns the last n non-empty lines, joined with " | ".
func (t *tailBuffer) lastLines(n int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(bytes.ToValidUTF8(t.buf, nil))), "\n")
	var keep []string
	for i := len(lines) - 1; i >= 0 && len(keep) < n; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			keep = append([]string{l}, keep...)
		}
	}
	return strings.Join(keep, " | ")
}

// eventSub is one subscriber's queue. Events are pushed without blocking
// and delivered in order by its own goroutine.
type eventSub struct {
	out  chan Event
	wake chan struct{}
	stop chan struct{}
	once sync.Once

	mu    sync.Mutex
	queue []Event
}

const maxQueuedEvents = 1024

func newEventSub() *eventSub {
	s := &eventSub{out: make(chan Event), wake: make(chan struct{}, 1), stop: make(chan struct{})}
	go s.pump()
	return s
}

func (s *eventSub) push(ev Event) {
	s.mu.Lock()
	if len(s.queue) >= maxQueuedEvents {
		s.queue = s.queue[1:]
	}
	s.queue = append(s.queue, ev)
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *eventSub) close() { s.once.Do(func() { close(s.stop) }) }

func (s *eventSub) pump() {
	defer close(s.out)
	for {
		s.mu.Lock()
		var ev Event
		if len(s.queue) > 0 {
			ev = s.queue[0]
			s.queue = s.queue[1:]
		}
		s.mu.Unlock()
		if ev == nil {
			select {
			case <-s.wake:
				continue
			case <-s.stop:
				return
			}
		}
		select {
		case s.out <- ev:
		case <-s.stop:
			return
		}
	}
}

// command sends one command over the current connection.
func (m *Soloist) command(ctx context.Context, cmd wireCommand, reply string, accept func(Event) bool) (Event, error) {
	m.mu.Lock()
	conn := m.conn
	m.mu.Unlock()
	if conn == nil {
		return nil, ErrSoloistNotRunning
	}
	timeout := m.cfg.CommandTimeout
	if cmd.Command == "seek" {
		// For seek Soloist waits for the player to report the outcome.
		timeout *= 2
	}
	return conn.do(ctx, cmd, reply, accept, timeout)
}

func (m *Soloist) control(ctx context.Context, cmd wireCommand) error {
	_, err := m.command(ctx, cmd, "", nil)
	return err
}

// Play resumes playback when uri is "", or starts a playable Spotify URI
// (a track, album, playlist or episode).
func (m *Soloist) Play(ctx context.Context, uri string) error {
	return m.control(ctx, wireCommand{Command: "play", URI: uri})
}

// Pause pauses playback.
func (m *Soloist) Pause(ctx context.Context) error {
	return m.control(ctx, wireCommand{Command: "pause"})
}

// SkipNext skips to the next track.
func (m *Soloist) SkipNext(ctx context.Context) error {
	return m.control(ctx, wireCommand{Command: "skip_next"})
}

// SkipPrev skips to the previous track or restarts the current one.
func (m *Soloist) SkipPrev(ctx context.Context) error {
	return m.control(ctx, wireCommand{Command: "skip_prev"})
}

// Seek moves to a position. Unlike the other commands, Soloist answers
// only after the player reported success or failure.
func (m *Soloist) Seek(ctx context.Context, positionMs int64) error {
	positionMs = max(positionMs, 0)
	return m.control(ctx, wireCommand{Command: "seek", PositionMs: &positionMs})
}

// SetVolume sets the volume, 0 to 100.
func (m *Soloist) SetVolume(ctx context.Context, percent int) error {
	percent = max(0, min(100, percent))
	return m.control(ctx, wireCommand{Command: "set_volume", Volume: &percent})
}

// SetShuffle turns shuffle on or off.
func (m *Soloist) SetShuffle(ctx context.Context, enabled bool) error {
	return m.control(ctx, wireCommand{Command: "set_shuffle", Enabled: &enabled})
}

// SetRepeatContext turns repeating the context (album, playlist) on or off.
func (m *Soloist) SetRepeatContext(ctx context.Context, enabled bool) error {
	return m.control(ctx, wireCommand{Command: "set_repeat_context", Enabled: &enabled})
}

// SetRepeatTrack turns repeating the current track on or off.
func (m *Soloist) SetRepeatTrack(ctx context.Context, enabled bool) error {
	return m.control(ctx, wireCommand{Command: "set_repeat_track", Enabled: &enabled})
}

// AddToQueue adds a track URI to the queue. Other URI types are rejected by
// Soloist.
func (m *Soloist) AddToQueue(ctx context.Context, trackURI string) error {
	return m.control(ctx, wireCommand{Command: "add_to_queue", URI: trackURI})
}

// Activate makes Soloist the active Spotify Connect device.
func (m *Soloist) Activate(ctx context.Context) error {
	return m.control(ctx, wireCommand{Command: "activate"})
}

// Deactivate gives up active-device status.
func (m *Soloist) Deactivate(ctx context.Context) error {
	return m.control(ctx, wireCommand{Command: "deactivate"})
}

// Release pauses Soloist and gives up its place as the active device. What
// was playing stays loaded: Activate and Play take it up again. It does
// nothing when Soloist is not the active device.
func (m *Soloist) Release(ctx context.Context) error {
	st := m.Status()
	if !st.Connected || !st.LoggedIn || !st.Active {
		return nil
	}
	// Soloist refuses to pause what is not playing.
	var refused *CommandError
	if err := m.Pause(ctx); err != nil && !errors.As(err, &refused) {
		return err
	}
	return m.Deactivate(ctx)
}

// AuthState asks Soloist whether it has a Spotify Connect session.
func (m *Soloist) AuthState(ctx context.Context) (AuthStateEvent, error) {
	ev, err := m.command(ctx, wireCommand{Command: "get_auth_state"}, "auth_state", nil)
	if err != nil {
		return AuthStateEvent{}, err
	}
	a, _ := ev.(AuthStateEvent)
	return a, nil
}

// PlaybackState asks for a full snapshot.
func (m *Soloist) PlaybackState(ctx context.Context) (PlaybackStateEvent, error) {
	ev, err := m.command(ctx, wireCommand{Command: "get_state"}, "playback_state", nil)
	if err != nil {
		return PlaybackStateEvent{}, err
	}
	p, _ := ev.(PlaybackStateEvent)
	return p, nil
}

// Queue asks for the play queue. limit applies to the previous and the
// upcoming list separately; 0 asks for everything Soloist has.
func (m *Soloist) Queue(ctx context.Context, limit int) (QueueChangedEvent, error) {
	cmd := wireCommand{Command: "get_queue"}
	var accept func(Event) bool
	if limit > 0 {
		cmd.Limit = &limit
		// A broadcast that happens to arrive first can be longer than what
		// was asked for; the answer cannot.
		accept = func(ev Event) bool {
			q, ok := ev.(QueueChangedEvent)
			return ok && len(q.Previous) <= limit && len(q.Upcoming) <= limit
		}
	}
	ev, err := m.command(ctx, cmd, "queue_changed", accept)
	if err != nil {
		return QueueChangedEvent{}, err
	}
	q, _ := ev.(QueueChangedEvent)
	return q, nil
}

// validAPIKey is the format the command-line reference gives for a Soloist
// API key: 1 to 4096 printable ASCII characters without spaces.
func validAPIKey(key string) bool {
	if len(key) < 1 || len(key) > 4096 {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] <= ' ' || key[i] > '~' {
			return false
		}
	}
	return true
}

// appCredential matches the client ID and the client secret of an app in
// Spotify's dashboard. Soloist would save either as its key without a word.
var appCredential = regexp.MustCompile(`^[0-9a-f]{32}$`)

// SetupAPIKey saves the user's own Soloist API key by running
// "soloist setup-api-key" and writing the key to its standard input, the
// way the command-line reference describes for scripts. Soloist stores the
// key in its data directory; Flow keeps no copy, never logs it and never
// puts it on a command line. Soloist is stopped for the duration, as the
// reference asks, and started again afterwards if it was running.
//
// Soloist does not check the key with Spotify at this point: a wrong key
// shows only when the device tries to connect.
func (m *Soloist) SetupAPIKey(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if !validAPIKey(key) {
		return ErrInvalidKey
	}
	if appCredential.MatchString(key) {
		return ErrAppCredential
	}
	m.mu.Lock()
	path, opts, wanted := m.path, m.opts, m.want
	m.mu.Unlock()
	info, err := m.inspect(ctx, path)
	if err != nil {
		return err
	}
	if err := m.Stop(ctx); err != nil {
		return err
	}
	if wanted {
		defer func() {
			m.Restart()
			m.Start()
		}()
	}

	args := []string{"setup-api-key"}
	if opts.DataDir != "" {
		args = append(args, "--data-dir", opts.DataDir)
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, info.Path, args...)
	hideWindow(cmd)
	cmd.Stdin = strings.NewReader(key + "\n")
	cmd.WaitDelay = 2 * time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		// Soloist hides the key it reads, so its output is safe to show; it
		// is cut short anyway.
		msg := strings.TrimSpace(string(bytes.ToValidUTF8(out[:min(len(out), 300)], nil)))
		reason := ErrKeyNotSaved
		if soloistBusy(msg) {
			reason = ErrSoloistBusy
		}
		return fmt.Errorf("%w: soloist setup-api-key: %w: %s", reason, err, msg)
	}
	return nil
}
