//go:build linux

package bluetooth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// privateConf starts a PipeWire daemon that knows no hardware: one silent
// null sink, no session manager, no D-Bus. It cannot touch the user's sound.
// %[1]s is the path of a FIFO the daemon opens once it is listening.
const privateConf = `
context.properties = {
    core.daemon     = true
    core.name       = swara-test
    support.dbus    = false
    mem.allow-mlock = false
    log.level       = 2
}
context.spa-libs = {
    audio.convert.* = audioconvert/libspa-audioconvert
    support.*       = support/libspa-support
}
context.modules = [
    { name = libpipewire-module-protocol-native }
    { name = libpipewire-module-spa-node-factory }
    { name = libpipewire-module-adapter }
    { name = libpipewire-module-metadata }
    { name = libpipewire-module-access }
]
context.objects = [
    { factory = adapter
      args = {
          factory.name     = support.null-audio-sink
          node.name        = swara-test-sink
          node.description = "Swara test sink"
          media.class      = Audio/Sink
          audio.position   = [ FL FR ]
      }
    }
]
context.exec = [
    { path = "/bin/cp" args = "/dev/null %[1]s" }
]
`

// startPrivatePipeWire runs the daemon in its own runtime directory and
// returns a function that stops it. The test is skipped where PipeWire is
// not installed.
func startPrivatePipeWire(t *testing.T) (stop func()) {
	t.Helper()
	paths := map[string]string{}
	for _, tool := range []string{"pipewire", "pw-dump", "pw-cli"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not installed", tool)
		}
		paths[tool] = path
	}
	if _, err := os.Stat("/bin/cp"); err != nil {
		t.Skip("/bin/cp is missing")
	}
	// Not t.TempDir(): a socket path must stay under 108 bytes.
	dir, err := os.MkdirTemp("", "swbt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	fifo := filepath.Join(dir, "ready")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("no FIFO here: %v", err)
	}
	conf := filepath.Join(dir, "pipewire.conf")
	if err := os.WriteFile(conf, fmt.Appendf(nil, privateConf, fifo), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PIPEWIRE_RUNTIME_DIR", dir) // inherited by pw-dump and pw-cli
	t.Setenv("PIPEWIRE_REMOTE", "")

	var log bytes.Buffer
	cmd := exec.Command(paths["pipewire"], "-c", conf)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start pipewire: %v", err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	stop = func() {
		cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			<-exited
		}
	}
	t.Cleanup(stop)

	// Opening the FIFO blocks until the daemon's "cp" opens the other end,
	// which it does after the socket is up: no sleeping, no polling.
	ready := make(chan error, 1)
	go func() {
		f, err := os.Open(fifo)
		if err == nil {
			f.Close()
		}
		ready <- err
	}()
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-exited:
		t.Skipf("pipewire did not start here:\n%s", log.String())
	case <-time.After(15 * time.Second):
		t.Fatalf("pipewire did not become ready:\n%s", log.String())
	}
	return stop
}

// The fixtures show what PipeWire's tools print; this shows that the real
// tools of this machine still behave the way the Manager assumes: the dump
// parses, the monitor stream is a sequence of arrays, pw-cli understands the
// two parameters Swara writes and reports refusals the way cliError expects,
// and a vanished PipeWire ends a Watch.
func TestAgainstPrivatePipeWire(t *testing.T) {
	stop := startPrivatePipeWire(t)
	m, err := New(Options{Remote: "swara-test", QueryTimeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.restartDelay = func(int) time.Duration { return 0 }
	m.maxRestarts = 1
	ctx := context.Background()

	if info, err := m.Info(ctx, "swara-test-sink"); info != nil || err != nil {
		t.Fatalf("Info on a null sink = %+v, %v; want nil, nil", info, err)
	}

	// The sink's ID, from the real dump.
	stdout, _, err := m.run.run(ctx, m.pwDump, m.dumpArgs(false)...)
	if err != nil {
		t.Fatal(err)
	}
	var objects []dumpObject
	if err := json.Unmarshal(stdout, &objects); err != nil {
		t.Fatal(err)
	}
	sink := uint32(0)
	for _, o := range objects {
		if o.Info != nil && propString(o.Info.Props, "node.name") == "swara-test-sink" {
			sink = o.ID
		}
	}
	if sink == 0 {
		t.Fatal("the null sink is not in the dump")
	}

	// pw-cli prints the pod it built. A key it does not know is dropped
	// silently, so the printout is the proof that Swara's keys are right.
	for _, tc := range []struct {
		param string
		value map[string]any
		want  []string
	}{
		{"Props", map[string]any{"quality": 0}, []string{"Spa:Pod:Object:Param:Props:quality", "Int 0"}},
		{"Props", map[string]any{"quality": -1}, []string{"Spa:Pod:Object:Param:Props:quality", "Int -1"}},
		{"Profile", map[string]any{"index": 131080, "save": true}, []string{"Spa:Pod:Object:Param:Profile:index", "Int 131080", "Spa:Pod:Object:Param:Profile:save", "Bool true"}},
	} {
		args, err := m.setParamArgs(sink, tc.param, tc.value)
		if err != nil {
			t.Fatal(err)
		}
		stdout, stderr, err := m.run.run(ctx, m.pwCli, args...)
		if err != nil {
			t.Fatalf("pw-cli %q: %v\n%s", args, err, stderr)
		}
		for _, want := range tc.want {
			if !strings.Contains(string(stdout), want) {
				t.Errorf("pw-cli %q did not build %q:\n%s", args, want, stdout)
			}
		}
	}
	if err := m.setParam(ctx, sink, "Props", map[string]any{"quality": 0}); err != nil {
		t.Errorf("a Props write the node accepts: %v", err)
	}
	// A null sink has no profiles, so the server refuses; pw-cli still exits with 0.
	if err := m.setParam(ctx, sink, "Profile", map[string]any{"index": 131080, "save": true}); err == nil || !strings.Contains(err.Error(), "error id") {
		t.Errorf("a refused write must be an error, got %v", err)
	}
	if err := m.setParam(ctx, 4000000, "Props", map[string]any{"quality": 0}); err == nil || !strings.Contains(err.Error(), "unknown global") {
		t.Errorf("an unknown object must be an error, got %v", err)
	}

	// The real monitor stream: the whole graph, then the sink again once its
	// mute changes.
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	stream, err := m.run.start(streamCtx, m.pwDump, m.dumpArgs(true)...)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(stream)
	first := 0
	if _, err := readBatchWith(dec, func(*dumpObject) bool { first++; return false }); err != nil {
		t.Fatal(err)
	}
	if first < len(objects) {
		t.Errorf("first array has %d objects, the dump had %d", first, len(objects))
	}
	if err := m.setParam(ctx, sink, "Props", map[string]any{"mute": true}); err != nil {
		t.Fatal(err)
	}
	for seen := false; !seen; {
		_, err := readBatchWith(dec, func(o *dumpObject) bool {
			if o.ID == sink && o.Type == typeNode {
				var props []map[string]any
				_ = json.Unmarshal(o.Info.Params["Props"], &props)
				seen = len(props) > 0 && props[0]["mute"] == true
			}
			return false
		})
		if err != nil {
			t.Fatalf("waiting for the sink's update: %v", err)
		}
	}
	cancelStream()
	if err := stream.Close(); err != nil {
		t.Errorf("stopping pw-dump --monitor: %v", err)
	}

	// Watch runs the same tool; when PipeWire goes away for good it ends.
	events, err := m.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	receive(t, events, "the first dump")
	stop()
	for receive(t, events, "the watcher to end after PipeWire stopped") {
	}
	if _, err := m.Info(ctx, "swara-test-sink"); err == nil {
		t.Error("Info without PipeWire must be an error")
	}
}

// TestLive reads the Bluetooth state of a node from the real PipeWire of the
// machine it runs on, once with a one-shot dump and once through the monitor.
// It only reads. It is the quick check to run with a real headset connected:
//
//	SWARA_LIVE_NODE=bluez_output.AA_BB_CC_DD_EE_FF.1 go test -run TestLive -v ./internal/bluetooth/
func TestLive(t *testing.T) {
	name := os.Getenv("SWARA_LIVE_NODE")
	if name == "" {
		t.Skip("set SWARA_LIVE_NODE to a PipeWire node.name to read its Bluetooth state")
	}
	m, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx := context.Background()

	direct, err := m.Info(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("one-shot dump: %+v", direct)

	events, err := m.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	receive(t, events, "the first dump from pw-dump --monitor")
	watched, err := m.Info(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("monitor:       %+v", watched)
	if (direct == nil) != (watched == nil) || (direct != nil && fmt.Sprint(*direct) != fmt.Sprint(*watched)) {
		t.Error("the one-shot dump and the monitor disagree")
	}
}
