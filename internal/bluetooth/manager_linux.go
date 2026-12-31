//go:build linux

package bluetooth

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/azvyae/swara/internal/core"
)

// Manager reads and changes the Bluetooth codec state through PipeWire.
// All methods are safe for concurrent use.
type Manager struct {
	opts   Options
	log    *slog.Logger
	run    runner
	pwDump string // absolute path, "" = not installed
	pwCli  string

	// How the monitor behaves when pw-dump exits (PipeWire restarting).
	// Fields, not constants, so tests do not have to wait.
	restartDelay func(attempt int) time.Duration
	maxRestarts  int

	mu     sync.Mutex
	mon    *monitor
	closed bool
	wg     sync.WaitGroup

	setMu sync.Mutex // one change at a time: a codec switch rebuilds the node
}

var errClosed = errors.New("bluetooth: manager is closed")

// New returns a Manager. It looks PipeWire's tools up once; if they are
// missing the Manager still works and every call says which tool is needed.
func New(opts Options) (*Manager, error) {
	opts = opts.withDefaults()
	m := &Manager{
		opts:         opts,
		log:          opts.Logger,
		run:          execRunner{},
		pwDump:       resolveTool(opts.PwDump, "pw-dump"),
		pwCli:        resolveTool(opts.PwCli, "pw-cli"),
		restartDelay: defaultRestartDelay,
		maxRestarts:  6,
	}
	return m, nil
}

// resolveTool returns the absolute path of a tool, "" when it is not installed.
func resolveTool(configured, name string) string {
	path := configured
	if path == "" {
		found, err := exec.LookPath(name)
		if err != nil {
			return ""
		}
		path = found
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return abs
}

func toolMissing(name string) error {
	return fmt.Errorf("%w: %s (it comes with PipeWire, package pipewire-bin or pipewire-utils)", ErrToolMissing, name)
}

// defaultRestartDelay waits 0.5, 1, 2, 4, 8, 16 s: long enough for PipeWire to
// be restarted, short enough that Swara does not keep a timer alive forever
// on a system where PipeWire is gone.
func defaultRestartDelay(attempt int) time.Duration {
	return 500 * time.Millisecond << min(attempt-1, 5)
}

// Close stops the monitor and every Watch. The Manager cannot be used afterwards.
func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	mon := m.mon
	m.mon = nil
	m.mu.Unlock()
	if mon != nil {
		mon.cancel()
	}
	m.wg.Wait()
	return nil
}

// Info describes the Bluetooth link behind a PipeWire node, identified by its
// node.name (for example "bluez_output.AA_BB_CC_DD_EE_FF.1"). It returns
// nil, nil when the node is not a Bluetooth device.
func (m *Manager) Info(ctx context.Context, nodeName string) (*core.BluetoothInfo, error) {
	var out *core.BluetoothInfo
	err := m.withGraph(ctx, func(g *graph) {
		if dev, n := g.find(nodeName); dev != nil {
			out = g.info(dev, n, m.pwCli != "")
		}
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetCodec asks PipeWire to switch the headset behind nodeName to another
// codec (an ID from Info's Available list) and waits until the new codec is
// really in use. The headset renegotiates the link, so sound stops for a
// second or two and the node is rebuilt under the same name. The choice is
// saved by the session manager and used again on the next connection.
func (m *Manager) SetCodec(ctx context.Context, nodeName, codecID string) error {
	if m.pwCli == "" {
		return toolMissing("pw-cli")
	}
	m.setMu.Lock()
	defer m.setMu.Unlock()

	mon, sub, err := m.attach()
	if err != nil {
		return err
	}
	defer m.detach(mon, sub)

	var (
		deviceID  uint32
		target    profile
		oldSerial int64
		already   bool
	)
	err = m.await(ctx, m.opts.QueryTimeout, mon, sub, func(g *graph) (bool, error) {
		dev, n := g.find(nodeName)
		if dev == nil {
			return true, ErrNotBluetooth
		}
		if n != nil && n.Codec == codecID {
			already = true
			return true, nil
		}
		for _, c := range g.choices(dev, n) {
			if c.codec.ID != codecID {
				continue
			}
			if !dev.Writable {
				return true, fmt.Errorf("bluetooth: PipeWire does not let this client change %s", dev.Name)
			}
			deviceID, target = dev.ID, c.profile
			if n != nil {
				oldSerial = n.Serial
			}
			return true, nil
		}
		return true, fmt.Errorf("%w: %q", ErrCodecUnavailable, codecID)
	})
	if err != nil || already {
		return err
	}

	m.log.Debug("bluetooth: switching codec", "node", nodeName, "codec", codecID, "profile", target.Name, "index", target.Index)
	// "save" makes WirePlumber remember the profile for this headset.
	if err := m.setParam(ctx, deviceID, "Profile", map[string]any{"index": target.Index, "save": true}); err != nil {
		return err
	}

	confirm := func(g *graph) (bool, error) {
		dev := g.devices[deviceID]
		if dev == nil {
			return true, fmt.Errorf("%w: the headset disconnected", ErrNotConfirmed)
		}
		n := g.sinkOf(dev)
		if n == nil || n.Serial == oldSerial {
			return false, nil // PipeWire has not rebuilt the node yet
		}
		if n.Codec != codecID {
			// PipeWire falls back to a codec the headset accepts.
			return true, fmt.Errorf("%w: the headset is using %s, not %s", ErrNotConfirmed, codecLabel(n.Codec), codecLabel(codecID))
		}
		return true, nil
	}
	return m.confirm(ctx, m.opts.SwitchTimeout, mon, sub, confirm)
}

// SetLdacQuality changes the LDAC bitrate of the headset behind nodeName
// while it plays: auto, hq (990 kbps), sq (660) or mq (330).
//
// The change applies to the current connection only. PipeWire rebuilds the
// node on every reconnect and codec switch and then starts again from its
// configured default (bluez5.a2dp.ldac.quality, "auto" unless the user set
// it in WirePlumber's configuration). Call SetLdacQuality again after such a
// change if the choice should stick.
func (m *Manager) SetLdacQuality(ctx context.Context, nodeName, quality string) error {
	if !validQuality(quality) {
		return fmt.Errorf("%w: %q", ErrInvalidQuality, quality)
	}
	if m.pwCli == "" {
		return toolMissing("pw-cli")
	}
	m.setMu.Lock()
	defer m.setMu.Unlock()

	mon, sub, err := m.attach()
	if err != nil {
		return err
	}
	defer m.detach(mon, sub)

	var (
		nodeID  uint32
		serial  int64
		value   int64
		already bool
	)
	err = m.await(ctx, m.opts.QueryTimeout, mon, sub, func(g *graph) (bool, error) {
		dev, n := g.find(nodeName)
		if dev == nil {
			return true, ErrNotBluetooth
		}
		if ldacQuality(n) == "" {
			return true, ErrLdacNotActive
		}
		v, ok := ldacQualityValue(n, quality)
		if !ok {
			return true, fmt.Errorf("%w: %q", ErrInvalidQuality, quality)
		}
		if !n.Writable {
			return true, fmt.Errorf("bluetooth: PipeWire does not let this client change %s", n.Name)
		}
		nodeID, serial, value, already = n.ID, n.Serial, v, *n.Quality == v
		return true, nil
	})
	if err != nil || already {
		return err
	}

	m.log.Debug("bluetooth: setting LDAC quality", "node", nodeName, "quality", quality)
	if err := m.setParam(ctx, nodeID, "Props", map[string]any{"quality": value}); err != nil {
		return err
	}

	confirm := func(g *graph) (bool, error) {
		n := g.nodes[nodeID]
		if n == nil || n.Serial != serial {
			return true, fmt.Errorf("%w: the headset disconnected or changed codec", ErrNotConfirmed)
		}
		return n.Quality != nil && *n.Quality == value, nil
	}
	return m.confirm(ctx, m.opts.QualityTimeout, mon, sub, confirm)
}

// Watch reports changes of the Bluetooth state (a headset appearing or going
// away, a codec, profile or LDAC quality change) by sending on the returned
// channel; call Info again when it fires. Events are coalesced, so a burst of
// changes may arrive as one. There is no polling: one "pw-dump --monitor"
// process is shared by all watchers and restarted with a growing delay if
// PipeWire restarts.
//
// The channel is closed when ctx is done, when the Manager is closed, or
// when PipeWire stays unreachable; in the last case call Watch again later.
func (m *Manager) Watch(ctx context.Context) (<-chan struct{}, error) {
	mon, sub, err := m.attach()
	if err != nil {
		return nil, err
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		select {
		case <-ctx.Done():
		case <-mon.done:
		}
		m.detach(mon, sub)
	}()
	return sub, nil
}

// withGraph runs f on the current state: the monitor's if one is running and
// in sync, otherwise a fresh one-shot dump.
func (m *Manager) withGraph(ctx context.Context, f func(*graph)) error {
	m.mu.Lock()
	mon := m.mon
	m.mu.Unlock()
	if mon != nil && mon.view(f) {
		return nil
	}
	g, err := m.snapshot(ctx)
	if err != nil {
		return err
	}
	f(g)
	return nil
}

// snapshot runs pw-dump once.
func (m *Manager) snapshot(ctx context.Context) (*graph, error) {
	if m.pwDump == "" {
		return nil, toolMissing("pw-dump")
	}
	ctx, cancel := context.WithTimeout(ctx, m.opts.QueryTimeout)
	defer cancel()
	stdout, stderr, err := m.run.run(ctx, m.pwDump, m.dumpArgs(false)...)
	if err != nil {
		return nil, fmt.Errorf("bluetooth: pw-dump: %w%s", err, detail(stderr))
	}
	g, err := parseDump(bytes.NewReader(stdout))
	if err != nil {
		return nil, fmt.Errorf("bluetooth: %w", err)
	}
	return g, nil
}

func (m *Manager) dumpArgs(monitor bool) []string {
	args := []string{"--no-colors"}
	if monitor {
		args = append(args, "--monitor")
	}
	if m.opts.Remote != "" {
		args = append(args, "--remote", m.opts.Remote)
	}
	return args
}

// setParam sends one parameter to a PipeWire object with
// "pw-cli set-param <id> <param> <json>".
func (m *Manager) setParam(ctx context.Context, id uint32, param string, value any) error {
	args, err := m.setParamArgs(id, param, value)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, m.opts.QueryTimeout)
	defer cancel()
	_, stderr, err := m.run.run(ctx, m.pwCli, args...)
	if err != nil {
		return fmt.Errorf("bluetooth: pw-cli: %w%s", err, detail(stderr))
	}
	// pw-cli exits with 0 even when the command failed; it only says so.
	if msg := cliError(stderr); msg != "" {
		return fmt.Errorf("bluetooth: pw-cli: %s", msg)
	}
	return nil
}

func (m *Manager) setParamArgs(id uint32, param string, value any) ([]string, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("bluetooth: %w", err)
	}
	var args []string
	if m.opts.Remote != "" {
		args = append(args, "--remote", m.opts.Remote)
	}
	return append(args, "set-param", strconv.FormatUint(uint64(id), 10), param, string(body)), nil
}

// cliError finds pw-cli's failure messages: `Error: "..."` for a command it
// rejected and `remote 0: error id:.. res:..` for one the server rejected.
func cliError(stderr []byte) string {
	sc := bufio.NewScanner(bytes.NewReader(stderr))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "Error:") || strings.Contains(line, " error id:") {
			return line
		}
	}
	return ""
}

func detail(stderr []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(stderr)), "\n")
	if line == "" {
		return ""
	}
	return ": " + line
}

// attach joins the shared monitor, starting it if needed, and subscribes.
func (m *Manager) attach() (*monitor, chan struct{}, error) {
	if m.pwDump == "" {
		return nil, nil, toolMissing("pw-dump")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, nil, errClosed
	}
	if m.mon == nil || m.mon.over() {
		ctx, cancel := context.WithCancel(context.Background())
		mon := &monitor{m: m, cancel: cancel, done: make(chan struct{}), subs: map[chan struct{}]struct{}{}}
		m.mon = mon
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			mon.loop(ctx)
		}()
	}
	m.mon.users++
	return m.mon, m.mon.subscribe(), nil
}

// detach leaves the monitor and stops it when nobody is left.
func (m *Manager) detach(mon *monitor, sub chan struct{}) {
	mon.unsubscribe(sub)
	m.mu.Lock()
	defer m.mu.Unlock()
	mon.users--
	if mon.users == 0 {
		mon.cancel()
		if m.mon == mon {
			m.mon = nil
		}
	}
}

// await waits until check is done on the monitor's state.
func (m *Manager) await(ctx context.Context, limit time.Duration, mon *monitor, sub <-chan struct{}, check func(*graph) (bool, error)) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		var (
			done bool
			err  error
		)
		mon.view(func(g *graph) { done, err = check(g) })
		if done || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			if !mon.view(func(*graph) {}) {
				return fmt.Errorf("bluetooth: no answer from PipeWire: %w", ctx.Err())
			}
			return ctx.Err()
		case _, ok := <-sub:
			if !ok {
				return errors.New("bluetooth: lost the connection to PipeWire")
			}
		}
	}
}

// confirm waits for a requested change to show up. If the monitor does not
// report it in time, one fresh dump decides, so that a missed event cannot
// turn a change that did happen into an error.
func (m *Manager) confirm(ctx context.Context, limit time.Duration, mon *monitor, sub <-chan struct{}, check func(*graph) (bool, error)) error {
	err := m.await(ctx, limit, mon, sub, check)
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		return err
	}
	g, serr := m.snapshot(ctx)
	if serr != nil {
		return fmt.Errorf("%w: %w", ErrNotConfirmed, serr)
	}
	done, err := check(g)
	if err != nil {
		return err
	}
	if !done {
		return fmt.Errorf("%w: PipeWire did not report it within %s", ErrNotConfirmed, limit)
	}
	return nil
}

// monitor follows PipeWire through one long-running "pw-dump --monitor".
type monitor struct {
	m      *Manager
	cancel context.CancelFunc
	done   chan struct{} // closed when the loop has ended
	users  int           // guarded by Manager.mu

	mu    sync.Mutex
	graph *graph // nil until the first complete dump of the current process
	subs  map[chan struct{}]struct{}
	ended bool
}

// over reports whether the monitor has ended for good (cancelled, or
// PipeWire stayed unreachable). A new one must be started then.
func (mon *monitor) over() bool {
	mon.mu.Lock()
	defer mon.mu.Unlock()
	return mon.ended
}

// loop keeps one pw-dump process running until ctx is done or PipeWire has
// been unreachable for too long.
func (mon *monitor) loop(ctx context.Context) {
	defer close(mon.done)
	defer mon.end()
	m := mon.m
	for attempt := 1; ; attempt++ {
		synced, err := mon.stream(ctx)
		if ctx.Err() != nil {
			return
		}
		mon.setGraph(nil)
		if synced {
			attempt = 1 // it worked for a while: PipeWire was restarted, start over
		}
		if attempt > m.maxRestarts {
			m.log.Error("bluetooth: giving up on pw-dump --monitor", "error", err)
			return
		}
		delay := m.restartDelay(attempt)
		m.log.Warn("bluetooth: pw-dump --monitor ended, restarting", "error", err, "in", delay)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// stream runs pw-dump until it exits. synced reports whether it delivered at
// least one complete dump.
func (mon *monitor) stream(ctx context.Context) (synced bool, err error) {
	out, err := mon.m.run.start(ctx, mon.m.pwDump, mon.m.dumpArgs(true)...)
	if err != nil {
		return false, err
	}
	defer func() {
		// The exit status and pw-dump's own message say more than "EOF".
		if cerr := out.Close(); cerr != nil && (err == nil || errors.Is(err, io.EOF)) {
			err = cerr
		}
	}()
	g := newGraph()
	dec := json.NewDecoder(out)
	apply := func(o *dumpObject) bool {
		mon.mu.Lock()
		defer mon.mu.Unlock()
		return g.apply(o)
	}
	for {
		changed, err := readBatchWith(dec, apply)
		if err != nil {
			return synced, err
		}
		if !synced {
			synced = true
			mon.setGraph(g)
		} else if changed {
			mon.notify()
		}
	}
}

// view runs f on the current state under the lock. It returns false, without
// calling f, while the monitor has no complete dump.
func (mon *monitor) view(f func(*graph)) bool {
	mon.mu.Lock()
	defer mon.mu.Unlock()
	if mon.graph == nil {
		return false
	}
	f(mon.graph)
	return true
}

func (mon *monitor) setGraph(g *graph) {
	mon.mu.Lock()
	mon.graph = g
	mon.mu.Unlock()
	mon.notify()
}

func (mon *monitor) subscribe() chan struct{} {
	ch := make(chan struct{}, 1)
	mon.mu.Lock()
	defer mon.mu.Unlock()
	if mon.ended {
		close(ch)
		return ch
	}
	mon.subs[ch] = struct{}{}
	return ch
}

func (mon *monitor) unsubscribe(ch chan struct{}) {
	mon.mu.Lock()
	defer mon.mu.Unlock()
	if _, ok := mon.subs[ch]; ok {
		delete(mon.subs, ch)
		close(ch)
	}
}

// notify wakes every subscriber without blocking; a pending wake-up is enough.
func (mon *monitor) notify() {
	mon.mu.Lock()
	defer mon.mu.Unlock()
	for ch := range mon.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (mon *monitor) end() {
	mon.mu.Lock()
	defer mon.mu.Unlock()
	mon.ended = true
	mon.graph = nil
	for ch := range mon.subs {
		delete(mon.subs, ch)
		close(ch)
	}
}
