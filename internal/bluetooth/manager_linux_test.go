//go:build linux

package bluetooth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePipeWire stands in for pw-dump and pw-cli. It holds a graph loaded from
// a fixture and changes it the way PipeWire's bluez5 plugin does: a profile
// change removes the sink node, updates the device and adds a new node.
type fakePipeWire struct {
	t *testing.T

	mu       sync.Mutex
	objects  []map[string]any
	streams  map[*fakeStream]struct{}
	cliCalls [][]string
	dumps    int
	serial   int64
	startErr error  // the monitor cannot start (PipeWire is down)
	refuse   string // codec the headset refuses; PipeWire then falls back to SBC
	silent   bool   // changes happen, but the monitor does not hear of them
	cliErr   string // what pw-cli prints to stderr

	started chan struct{} // one value per monitor process started
	closed  chan struct{} // one value per monitor process ended
}

func newFake(t *testing.T, fixture string) *fakePipeWire {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + fixture)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakePipeWire{
		t:       t,
		streams: map[*fakeStream]struct{}{},
		serial:  1000,
		started: make(chan struct{}, 64),
		closed:  make(chan struct{}, 64),
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&f.objects); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fakePipeWire) run(_ context.Context, path string, args ...string) ([]byte, []byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch filepath.Base(path) {
	case "pw-dump":
		if !reflect.DeepEqual(args, []string{"--no-colors"}) {
			f.t.Errorf("pw-dump called with %q", args)
		}
		f.dumps++
		out, err := json.Marshal(f.objects)
		return out, nil, err
	case "pw-cli":
		f.cliCalls = append(f.cliCalls, args)
		if f.cliErr != "" {
			return nil, []byte(f.cliErr), nil
		}
		if len(args) != 4 || args[0] != "set-param" {
			f.t.Errorf("pw-cli called with %q", args)
			return nil, []byte(`Error: "unexpected command"`), nil
		}
		if !json.Valid([]byte(args[3])) {
			f.t.Errorf("pw-cli body %q is not JSON", args[3])
		}
		return []byte("Object: size 32, type Spa:Pod:Object:Param:" + args[2] + "\n"), []byte(f.setParam(args[1], args[2], args[3])), nil
	}
	f.t.Errorf("unexpected tool %s", path)
	return nil, nil, errors.New("unexpected tool")
}

func (f *fakePipeWire) start(ctx context.Context, path string, args ...string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if filepath.Base(path) != "pw-dump" || !reflect.DeepEqual(args, []string{"--no-colors", "--monitor"}) {
		f.t.Errorf("monitor started as %s %q", path, args)
	}
	f.started <- struct{}{}
	if f.startErr != nil {
		return nil, f.startErr
	}
	s := newFakeStream(func() { f.closed <- struct{}{} })
	f.streams[s] = struct{}{}
	s.send(f.objects) // the whole graph first, like the real tool
	go func() {
		select {
		case <-ctx.Done():
			s.Close()
		case <-s.done:
		}
	}()
	return s, nil
}

// emit tells every monitor about changed or removed objects. Callers hold f.mu.
func (f *fakePipeWire) emit(batch ...map[string]any) {
	if f.silent {
		return
	}
	for s := range f.streams {
		s.send(batch)
	}
}

// restart ends every monitor process, as a PipeWire restart does.
func (f *fakePipeWire) restart() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for s := range f.streams {
		s.Close()
		delete(f.streams, s)
	}
}

func (f *fakePipeWire) calls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.cliCalls...)
}

func (f *fakePipeWire) dumpCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dumps
}

func (f *fakePipeWire) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func at(v any, path ...string) any {
	for _, key := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[key]
	}
	return v
}

func (f *fakePipeWire) object(id string) map[string]any {
	for _, o := range f.objects {
		if fmt.Sprint(o["id"]) == id {
			return o
		}
	}
	return nil
}

func (f *fakePipeWire) sinkOf(deviceID string) map[string]any {
	for _, o := range f.objects {
		if o["type"] == typeNode && fmt.Sprint(at(o, "info", "props", "device.id")) == deviceID && at(o, "info", "props", "media.class") == classSink {
			return o
		}
	}
	return nil
}

func (f *fakePipeWire) remove(obj map[string]any) {
	for i, o := range f.objects {
		if fmt.Sprint(o["id"]) == fmt.Sprint(obj["id"]) {
			f.objects = append(f.objects[:i], f.objects[i+1:]...)
			return
		}
	}
}

// setParam imitates the server side of "pw-cli set-param" and returns what
// pw-cli would print on stderr.
func (f *fakePipeWire) setParam(id, param, body string) string {
	obj := f.object(id)
	if obj == nil {
		return fmt.Sprintf("Error: \"set-param: unknown global '%s'\"\n", id)
	}
	values := map[string]any{}
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	_ = dec.Decode(&values)
	params := at(obj, "info", "params").(map[string]any)

	switch {
	case param == "Props" && obj["type"] == typeNode:
		// media-sink.c hands Props to the codec; only LDAC has "quality".
		for _, p := range params["Props"].([]any) {
			if props := p.(map[string]any); props["quality"] != nil {
				props["quality"] = values["quality"]
				f.emit(obj)
			}
		}
		return ""

	case param == "Profile" && obj["type"] == typeDevice:
		var chosen, sbc map[string]any
		for _, p := range params["EnumProfile"].([]any) {
			p := p.(map[string]any)
			if fmt.Sprint(p["index"]) == fmt.Sprint(values["index"]) {
				chosen = p
			}
			if p["name"] == "a2dp-sink-sbc" {
				sbc = p
			}
		}
		if chosen == nil {
			return "remote 0: error id:" + id + " seq:30 res:-22 (Invalid argument): set param id:9 (Spa:Enum:ParamId:Profile) flags:00000000 failed\n"
		}
		codec := profileCodec(chosen)
		if codec == f.refuse {
			chosen, codec = sbc, "sbc"
		}
		old := f.sinkOf(id)
		if old != nil { // emit_remove_nodes()
			f.remove(old)
			f.emit(map[string]any{"id": old["id"], "info": nil})
		}
		current := map[string]any{"save": true}
		for k, v := range chosen {
			current[k] = v
		}
		params["Profile"] = []any{current}
		params["Props"].([]any)[0].(map[string]any)["bluetoothAudioCodec"] = codec
		f.emit(obj)
		if old != nil { // emit_nodes(): a new object under the same name
			f.serial++
			n := deepCopy(old)
			props := at(n, "info", "props").(map[string]any)
			props["object.serial"] = json.Number(fmt.Sprint(f.serial))
			props["api.bluez5.codec"] = codec
			nparams := at(n, "info", "params").(map[string]any)
			var keep []any
			for _, p := range nparams["Props"].([]any) {
				if p.(map[string]any)["quality"] == nil {
					keep = append(keep, p)
				}
			}
			if codec == "ldac" {
				keep = append(keep, map[string]any{"quality": json.Number("-1")})
			}
			nparams["Props"] = keep
			f.objects = append(f.objects, n)
			f.emit(n)
		}
		return ""
	}
	return "remote 0: error id:" + id + " seq:30 res:-95 (Operation not supported): set param failed\n"
}

func profileCodec(p map[string]any) string {
	name := fmt.Sprint(p["name"])
	if _, codec, ok := splitProfileName(name); ok && codec != "" {
		return codec
	}
	return codecIDForDescription(codecFromDescription(fmt.Sprint(p["description"]), tableDescriptions()))
}

func deepCopy(v map[string]any) map[string]any {
	raw, _ := json.Marshal(v)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	_ = dec.Decode(&out)
	return out
}

// fakeStream is the standard output of one "pw-dump --monitor".
type fakeStream struct {
	r       *io.PipeReader
	w       *io.PipeWriter
	queue   chan []byte
	done    chan struct{}
	once    sync.Once
	onClose func()
}

func newFakeStream(onClose func()) *fakeStream {
	r, w := io.Pipe()
	s := &fakeStream{r: r, w: w, queue: make(chan []byte, 256), done: make(chan struct{}), onClose: onClose}
	go func() {
		for {
			select {
			case b := <-s.queue:
				if _, err := w.Write(b); err != nil {
					return
				}
			case <-s.done:
				return
			}
		}
	}()
	return s
}

func (s *fakeStream) send(batch any) {
	b, err := json.MarshalIndent(batch, "", "  ")
	if err != nil {
		panic(err)
	}
	s.queue <- append(b, '\n')
}

func (s *fakeStream) Read(p []byte) (int, error) { return s.r.Read(p) }

func (s *fakeStream) Close() error {
	s.once.Do(func() {
		close(s.done)
		s.w.Close()
		s.r.Close()
		s.onClose()
	})
	return nil
}

func newTestManager(t *testing.T, fixture string) (*Manager, *fakePipeWire) {
	t.Helper()
	fake := newFake(t, fixture)
	m := &Manager{
		opts:         Options{QueryTimeout: 10 * time.Second, SwitchTimeout: 10 * time.Second, QualityTimeout: 10 * time.Second}.withDefaults(),
		log:          slog.New(slog.DiscardHandler),
		run:          fake,
		pwDump:       "/fake/bin/pw-dump",
		pwCli:        "/fake/bin/pw-cli",
		restartDelay: func(int) time.Duration { return 0 },
		maxRestarts:  2,
	}
	t.Cleanup(func() { m.Close() })
	return m, fake
}

// receive waits for one value, failing the test instead of hanging.
func receive(t *testing.T, ch <-chan struct{}, what string) bool {
	t.Helper()
	select {
	case _, ok := <-ch:
		return ok
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		return false
	}
}

// eventually waits for cond, re-checking after every event.
func eventually(t *testing.T, events <-chan struct{}, what string, cond func() bool) {
	t.Helper()
	for !cond() {
		if !receive(t, events, what) {
			t.Fatalf("channel closed while waiting for %s", what)
		}
	}
}

func TestInfoOneShot(t *testing.T) {
	m, fake := newTestManager(t, "headset-ldac.json")
	ctx := context.Background()

	info, err := m.Info(ctx, headsetNode)
	if err != nil {
		t.Fatal(err)
	}
	if info == nil || info.Codec != "ldac" || info.LdacQuality != "auto" || !info.CanSwitch || !info.CanSetLdacQuality {
		t.Errorf("info = %+v", info)
	}
	for _, name := range []string{"bluez_midi.server", "alsa_output.something", ""} {
		if info, err := m.Info(ctx, name); info != nil || err != nil {
			t.Errorf("Info(%q) = %+v, %v; want nil, nil", name, info, err)
		}
	}
	if got := fake.dumpCount(); got != 4 {
		t.Errorf("pw-dump ran %d times, want 4 (once per call)", got)
	}
	select {
	case <-fake.started:
		t.Error("Info must not start a monitor process")
	default:
	}
}

func TestInfoWithoutPwCliIsReadOnly(t *testing.T) {
	m, _ := newTestManager(t, "headset-ldac.json")
	m.pwCli = ""
	info, err := m.Info(context.Background(), headsetNode)
	if err != nil {
		t.Fatal(err)
	}
	if info.Codec != "ldac" || info.LdacQuality != "auto" || info.CanSwitch || info.CanSetLdacQuality {
		t.Errorf("info = %+v", info)
	}
	if err := m.SetCodec(context.Background(), headsetNode, "aac"); !errors.Is(err, ErrToolMissing) {
		t.Errorf("SetCodec = %v", err)
	}
	if err := m.SetLdacQuality(context.Background(), headsetNode, "hq"); !errors.Is(err, ErrToolMissing) {
		t.Errorf("SetLdacQuality = %v", err)
	}
}

func TestToolsMissing(t *testing.T) {
	m, _ := newTestManager(t, "desktop.json")
	m.pwDump = ""
	ctx := context.Background()
	if _, err := m.Info(ctx, headsetNode); !errors.Is(err, ErrToolMissing) || !strings.Contains(err.Error(), "pw-dump") {
		t.Errorf("Info = %v", err)
	}
	if _, err := m.Watch(ctx); !errors.Is(err, ErrToolMissing) {
		t.Errorf("Watch = %v", err)
	}
	if err := m.SetCodec(ctx, headsetNode, "aac"); !errors.Is(err, ErrToolMissing) {
		t.Errorf("SetCodec = %v", err)
	}
	if got := resolveTool("", "swara-no-such-tool"); got != "" {
		t.Errorf("resolveTool = %q", got)
	}
	if got := resolveTool("/opt/pw/bin/pw-dump", "pw-dump"); got != "/opt/pw/bin/pw-dump" {
		t.Errorf("resolveTool = %q", got)
	}
}

func TestSetCodec(t *testing.T) {
	m, fake := newTestManager(t, "headset-ldac.json")
	ctx := context.Background()

	if err := m.SetCodec(ctx, headsetNode, "aac"); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"set-param", "70", "Profile", `{"index":131076,"save":true}`}}
	if got := fake.calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("pw-cli calls = %q\nwant           %q", got, want)
	}
	info, err := m.Info(ctx, headsetNode)
	if err != nil {
		t.Fatal(err)
	}
	if info.Codec != "aac" || info.CodecLabel != "AAC" || info.LdacQuality != "" || info.CanSetLdacQuality {
		t.Errorf("after the switch: %+v", info)
	}
	// LDAC keeps its place in the list although its profile has no codec in its name.
	if len(info.Available) != 6 || info.Available[0].ID != "ldac" {
		t.Errorf("available = %+v", info.Available)
	}

	// And back, through the bare "a2dp-sink" profile.
	if err := m.SetCodec(ctx, headsetNode, "ldac"); err != nil {
		t.Fatal(err)
	}
	if got := fake.calls(); got[len(got)-1][3] != `{"index":131080,"save":true}` {
		t.Errorf("last call = %q", got[len(got)-1])
	}
	if info, _ := m.Info(ctx, headsetNode); info.Codec != "ldac" || info.LdacQuality != "auto" {
		t.Errorf("back on LDAC: %+v", info)
	}

	// Asking for the active codec does nothing.
	if err := m.SetCodec(ctx, headsetNode, "ldac"); err != nil {
		t.Fatal(err)
	}
	if got := len(fake.calls()); got != 2 {
		t.Errorf("pw-cli ran %d times, want 2", got)
	}
}

func TestSetCodecErrors(t *testing.T) {
	m, fake := newTestManager(t, "headset-ldac.json")
	ctx := context.Background()

	if err := m.SetCodec(ctx, headsetNode, "aptx_ll"); !errors.Is(err, ErrCodecUnavailable) {
		t.Errorf("unknown codec: %v", err)
	}
	if err := m.SetCodec(ctx, headsetNode, "msbc"); !errors.Is(err, ErrCodecUnavailable) {
		t.Errorf("call codec: %v", err)
	}
	if err := m.SetCodec(ctx, speakerNode, "aac"); !errors.Is(err, ErrNotBluetooth) {
		t.Errorf("not Bluetooth: %v", err)
	}
	if n := len(fake.calls()); n != 0 {
		t.Fatalf("pw-cli ran %d times for requests that cannot work", n)
	}

	// The headset refuses aptX HD; PipeWire falls back to SBC and Swara says so.
	fake.set(func() { fake.refuse = "aptx_hd" })
	err := m.SetCodec(ctx, headsetNode, "aptx_hd")
	if !errors.Is(err, ErrNotConfirmed) || !strings.Contains(err.Error(), "SBC") {
		t.Errorf("refused codec: %v", err)
	}
	if info, _ := m.Info(ctx, headsetNode); info.Codec != "sbc" {
		t.Errorf("after the refusal: %+v", info)
	}

	// pw-cli exits with 0 on failure; its message must not be missed.
	fake.set(func() { fake.cliErr = "Error: \"set-param: unknown global '70'\"\n" })
	if err := m.SetCodec(ctx, headsetNode, "aac"); err == nil || !strings.Contains(err.Error(), "unknown global") {
		t.Errorf("pw-cli failure: %v", err)
	}
}

// If the monitor misses the change, a fresh dump still confirms it.
func TestSetCodecConfirmedByFreshDump(t *testing.T) {
	m, fake := newTestManager(t, "headset-ldac.json")
	m.opts.SwitchTimeout = 30 * time.Millisecond
	fake.set(func() { fake.silent = true })
	before := fake.dumpCount()
	if err := m.SetCodec(context.Background(), headsetNode, "aptx"); err != nil {
		t.Fatal(err)
	}
	if fake.dumpCount() != before+1 {
		t.Errorf("want exactly one confirming dump, got %d", fake.dumpCount()-before)
	}
}

func TestSetCodecNeverHappens(t *testing.T) {
	m, fake := newTestManager(t, "headset-ldac.json")
	m.opts.SwitchTimeout = 30 * time.Millisecond
	fake.set(func() { fake.cliErr = "\n" }) // pw-cli says nothing and nothing changes
	err := m.SetCodec(context.Background(), headsetNode, "aac")
	if !errors.Is(err, ErrNotConfirmed) {
		t.Errorf("err = %v", err)
	}
}

func TestSetLdacQuality(t *testing.T) {
	m, fake := newTestManager(t, "headset-ldac.json")
	ctx := context.Background()

	for _, step := range []struct{ quality, body string }{
		{"hq", `{"quality":0}`},
		{"mq", `{"quality":2}`},
		{"sq", `{"quality":1}`},
		{"auto", `{"quality":-1}`},
	} {
		if err := m.SetLdacQuality(ctx, headsetNode, step.quality); err != nil {
			t.Fatalf("%s: %v", step.quality, err)
		}
		calls := fake.calls()
		if got, want := calls[len(calls)-1], []string{"set-param", "71", "Props", step.body}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: pw-cli %q, want %q", step.quality, got, want)
		}
		if info, _ := m.Info(ctx, headsetNode); info.LdacQuality != step.quality {
			t.Errorf("%s: info says %q", step.quality, info.LdacQuality)
		}
	}
	if err := m.SetLdacQuality(ctx, headsetNode, "auto"); err != nil {
		t.Fatal(err)
	}
	if n := len(fake.calls()); n != 4 {
		t.Errorf("setting the same quality again ran pw-cli (%d calls)", n)
	}
}

func TestSetLdacQualityErrors(t *testing.T) {
	ctx := context.Background()
	m, fake := newTestManager(t, "headset-aac.json")
	if err := m.SetLdacQuality(ctx, headsetNode, "hq"); !errors.Is(err, ErrLdacNotActive) {
		t.Errorf("on AAC: %v", err)
	}
	if err := m.SetLdacQuality(ctx, headsetNode, "best"); !errors.Is(err, ErrInvalidQuality) {
		t.Errorf("bad name: %v", err)
	}
	if err := m.SetLdacQuality(ctx, speakerNode, "hq"); !errors.Is(err, ErrNotBluetooth) {
		t.Errorf("not Bluetooth: %v", err)
	}
	if n := len(fake.calls()); n != 0 {
		t.Errorf("pw-cli ran %d times", n)
	}

	// The node ignores the request: reported, not assumed.
	m, fake = newTestManager(t, "headset-ldac.json")
	m.opts.QualityTimeout = 30 * time.Millisecond
	fake.set(func() { fake.cliErr = "\n" })
	if err := m.SetLdacQuality(ctx, headsetNode, "hq"); !errors.Is(err, ErrNotConfirmed) {
		t.Errorf("ignored request: %v", err)
	}
}

func TestWatch(t *testing.T) {
	m, fake := newTestManager(t, "headset-ldac.json")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	events, err := m.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	quality := func() string {
		info, err := m.Info(context.Background(), headsetNode)
		if err != nil || info == nil {
			return ""
		}
		return info.LdacQuality
	}
	receive(t, events, "the first dump")
	if got := quality(); got != "auto" {
		t.Errorf("quality = %q, want auto", got)
	}
	if fake.dumpCount() != 0 {
		t.Error("with a monitor running, Info must answer from it instead of running pw-dump")
	}

	// Somebody else changes the quality (pavucontrol, a script, ...).
	fake.set(func() { fake.setParam("71", "Props", `{"quality":0}`) })
	eventually(t, events, "the quality change", func() bool { return quality() == "hq" })

	// A second watcher shares the same process.
	ctx2, cancel2 := context.WithCancel(context.Background())
	events2, err := m.Watch(ctx2)
	if err != nil {
		t.Fatal(err)
	}
	fake.set(func() { fake.setParam("70", "Profile", `{"index":131073,"save":true}`) })
	codec := func() string {
		info, _ := m.Info(context.Background(), headsetNode)
		if info == nil {
			return ""
		}
		return info.Codec
	}
	eventually(t, events, "the codec change (first watcher)", func() bool { return codec() == "sbc" })
	eventually(t, events2, "the codec change (second watcher)", func() bool { return codec() == "sbc" })
	if n := len(fake.started); n != 1 {
		t.Errorf("%d monitor processes started, want 1", n)
	}

	// Cancelling one watcher closes its channel and leaves the process alone.
	cancel2()
	for receive(t, events2, "the second watcher to end") {
	}
	select {
	case <-fake.closed:
		t.Fatal("the monitor stopped while a watcher was left")
	default:
	}
	// Cancelling the last one stops the process.
	cancel()
	for receive(t, events, "the first watcher to end") {
	}
	receive(t, fake.closed, "the monitor process to stop")
}

func TestWatchSurvivesPipeWireRestart(t *testing.T) {
	m, fake := newTestManager(t, "headset-ldac.json")
	events, err := m.Watch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	receive(t, fake.started, "the monitor to start")
	receive(t, events, "the first dump")

	fake.restart()
	receive(t, fake.started, "the monitor to start again")
	fake.set(func() { fake.setParam("71", "Props", `{"quality":2}`) })
	eventually(t, events, "a change after the restart", func() bool {
		info, err := m.Info(context.Background(), headsetNode)
		return err == nil && info != nil && info.LdacQuality == "mq"
	})
}

func TestWatchGivesUpWhenPipeWireIsGone(t *testing.T) {
	m, fake := newTestManager(t, "headset-ldac.json")
	fake.set(func() { fake.startErr = errors.New("can't connect: Host is down") })

	events, err := m.Watch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for receive(t, events, "the watcher to give up") {
	}
	// One try plus maxRestarts (2) more, then no timer is left running.
	if n := len(fake.started); n != 3 {
		t.Errorf("%d start attempts, want 3", n)
	}

	// Later, PipeWire is back: a new Watch works.
	fake.set(func() { fake.startErr = nil })
	events, err = m.Watch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !receive(t, events, "the first dump") {
		t.Error("the new watcher ended at once")
	}
}

func TestClose(t *testing.T) {
	m, fake := newTestManager(t, "headset-ldac.json")
	events, err := m.Watch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	receive(t, events, "the first dump")
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	for receive(t, events, "the watcher to end") {
	}
	receive(t, fake.closed, "the monitor process to stop")
	if _, err := m.Watch(context.Background()); err == nil {
		t.Error("Watch after Close should fail")
	}
}

func TestCliError(t *testing.T) {
	// Real output of pw-cli 1.6.2, see testdata/README.md.
	for stderr, want := range map[string]string{
		"": "",
		"Error: \"set-param: unknown global '999'\"\n": `Error: "set-param: unknown global '999'"`,
		"syntax error in json '{ \"mute\": tru': Mismatched bracket\nline:     1 | { \"mute\": tru\nError: \"set-param: invalid pod: Mismatched bracket\"\n": `Error: "set-param: invalid pod: Mismatched bracket"`,
		"remote 0: error id:12 seq:30 res:-95 (Operation not supported): set param id:9 (Spa:Enum:ParamId:Profile) flags:00000000 failed\n":                  "remote 0: error id:12 seq:30 res:-95 (Operation not supported): set param id:9 (Spa:Enum:ParamId:Profile) flags:00000000 failed",
		"[W][00012.345678] pw.conf      | [          conf.c: 1031 try_load_conf()] can't load config client.conf: No such file or directory\n":               "",
	} {
		if got := cliError([]byte(stderr)); got != want {
			t.Errorf("cliError(%q) = %q, want %q", stderr, got, want)
		}
	}
}

func TestRestartDelayIsBounded(t *testing.T) {
	var total time.Duration
	for attempt := 1; attempt <= 6; attempt++ {
		total += defaultRestartDelay(attempt)
	}
	if total != 31500*time.Millisecond {
		t.Errorf("total wait = %s", total)
	}
	if d := defaultRestartDelay(50); d != 16*time.Second {
		t.Errorf("late attempts wait %s", d)
	}
}

func TestNewFindsNothingToBreakOn(t *testing.T) {
	m, err := New(Options{PwDump: "/nonexistent/pw-dump", PwCli: "/nonexistent/pw-cli", QueryTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err := m.Info(context.Background(), headsetNode); err == nil {
		t.Error("a tool that cannot be run must give an error")
	}
}
