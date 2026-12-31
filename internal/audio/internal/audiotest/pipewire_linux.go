package audiotest

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// PipeWire is a PipeWire daemon with its own session manager that sees no
// hardware: what plays there is never heard, and nothing in it touches the
// streams and devices of whoever runs the test.
type PipeWire struct {
	t       *testing.T
	dir     string
	daemon  *exec.Cmd
	manager *exec.Cmd
}

// StartPipeWire runs a private PipeWire for one test and makes it the one
// that this process and its children talk to. It is opt-in, because it needs
// the pipewire, wireplumber and pw-* programs and plays in real time:
//
//	FLOW_TEST_PIPEWIRE=1 go test -run PipeWire ./internal/audio/...
func StartPipeWire(t *testing.T) *PipeWire {
	t.Helper()
	if os.Getenv("FLOW_TEST_PIPEWIRE") == "" {
		t.Skip("FLOW_TEST_PIPEWIRE is not set")
	}
	// Not t.TempDir: the path of a socket must be short.
	dir, err := os.MkdirTemp("", "flowpw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	conf := filepath.Join(dir, "wireplumber", "wireplumber.conf.d")
	if err := os.MkdirAll(conf, 0o700); err != nil {
		t.Fatal(err)
	}
	const noHardware = `wireplumber.profiles = { main = {
	monitor.alsa = disabled, monitor.alsa-midi = disabled, monitor.bluez = disabled
	monitor.bluez-midi = disabled, monitor.v4l2 = disabled, monitor.libcamera = disabled
} }`
	if err := os.WriteFile(filepath.Join(conf, "test.conf"), []byte(noHardware), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"XDG_RUNTIME_DIR", "PIPEWIRE_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		t.Setenv(v, dir)
	}
	t.Setenv("PIPEWIRE_REMOTE", filepath.Join(dir, "pipewire-0"))
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "disabled:")
	p := &PipeWire{t: t, dir: dir}
	p.daemon = p.Run("pipewire")
	p.Await("the daemon", func() bool {
		_, err := os.Stat(filepath.Join(dir, "pipewire-0"))
		return err == nil
	})
	p.manager = p.Run("wireplumber")
	return p
}

// Run starts a program that ends with the test.
func (p *PipeWire) Run(name string, args ...string) *exec.Cmd {
	p.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	p.start(cmd)
	return cmd
}

func (p *PipeWire) start(cmd *exec.Cmd) {
	p.t.Helper()
	if err := cmd.Start(); err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { Kill(cmd) })
}

// Kill ends a program at once. Killing it twice is fine.
func Kill(cmd *exec.Cmd) {
	if cmd.ProcessState == nil {
		cmd.Process.Kill()
		cmd.Wait()
	}
}

// Crash kills the daemon.
func (p *PipeWire) Crash() { Kill(p.daemon) }

// RestartManager replaces the session manager by a new one.
func (p *PipeWire) RestartManager() {
	p.t.Helper()
	Kill(p.manager)
	p.manager = p.Run("wireplumber")
}

// AddSink creates a null sink and returns what removes it.
func (p *PipeWire) AddSink(name string) (remove func()) {
	p.t.Helper()
	cmd := exec.Command("pw-cli")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	in, err := cmd.StdinPipe()
	if err != nil {
		p.t.Fatal(err)
	}
	p.start(cmd)
	// The sink lives as long as pw-cli does, which waits for more input.
	io.WriteString(in, "create-node adapter { factory.name=support.null-audio-sink node.name="+name+
		" media.class=Audio/Sink object.linger=false audio.position=[FL FR] }\n")
	p.Await("sink "+name, func() bool { return p.nodes()[name] })
	return func() {
		Kill(cmd)
		p.Await("removal of "+name, func() bool { return !p.nodes()[name] })
	}
}

// SetDefault makes a sink the default one.
func (p *PipeWire) SetDefault(name string) {
	p.t.Helper()
	p.Output("pw-metadata", "0", "default.configured.audio.sink", `{ "name": "`+name+`" }`, "Spa:String:JSON")
}

// Output runs a program to its end.
func (p *PipeWire) Output(name string, args ...string) string {
	p.t.Helper()
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		p.t.Fatalf("%s: %v", name, err)
	}
	return string(out)
}

type object struct {
	ID   int    `json:"id"`
	Type string `json:"type"`
	Info struct {
		Props map[string]any `json:"props"`
	} `json:"info"`
}

func (p *PipeWire) dump() (list []object) {
	out, err := exec.Command("pw-dump").Output()
	if err == nil {
		json.Unmarshal(out, &list)
	}
	return list
}

func (p *PipeWire) nodes() map[string]bool {
	names := map[string]bool{}
	for _, o := range p.dump() {
		if name, ok := o.Info.Props["node.name"].(string); ok && strings.HasSuffix(o.Type, ":Node") {
			names[name] = true
		}
	}
	return names
}

// NodeID returns the ID of the playback stream of a process, 0 = none.
func (p *PipeWire) NodeID(pid int) int {
	list := p.dump()
	client := -1
	for _, o := range list {
		if v, ok := o.Info.Props["pipewire.sec.pid"].(float64); ok && int(v) == pid {
			client = o.ID
		}
	}
	for _, o := range list {
		if v, ok := o.Info.Props["client.id"].(float64); ok && int(v) == client && o.Info.Props["media.class"] == "Stream/Output/Audio" {
			return o.ID
		}
	}
	return 0
}

// Links returns the names of the nodes that a node with the given name or
// ID plays into.
func (p *PipeWire) Links(from any) []string {
	names, ids := map[int]string{}, map[int]bool{}
	list := p.dump()
	for _, o := range list {
		if name, ok := o.Info.Props["node.name"].(string); ok && strings.HasSuffix(o.Type, ":Node") {
			names[o.ID] = name
			ids[o.ID] = name == from || o.ID == from
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, o := range list {
		a, _ := o.Info.Props["link.output.node"].(float64)
		b, _ := o.Info.Props["link.input.node"].(float64)
		if to := names[int(b)]; ids[int(a)] && !seen[to] {
			seen[to] = true
			out = append(out, to)
		}
	}
	return out
}

// Await polls until something is true.
func (p *PipeWire) Await(what string, ok func() bool) {
	p.t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			p.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// AwaitLink waits until a node plays into one other node only.
func (p *PipeWire) AwaitLink(from any, to string) {
	p.t.Helper()
	var last []string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if last = p.Links(from); len(last) == 1 && last[0] == to {
			return
		}
	}
	p.t.Fatalf("%v plays into %v, want %s", from, last, to)
}

// Record records what a sink receives, at 48 kHz and without asking for
// shorter cycles than the player does, until stop is called,
// which returns the left channel.
func (p *PipeWire) Record(sink string) (stop func() []float64) {
	p.t.Helper()
	path := filepath.Join(p.dir, fmt.Sprintf("rec%d", time.Now().UnixNano()))
	cmd := p.Run("pw-record", "--raw", "--format", "f32", "--rate", "48000", "--channels", "2", "--latency", "4096",
		"-P", "{ stream.capture.sink=true }", "--target", sink, path)
	p.Await("the recording", func() bool {
		st, err := os.Stat(path)
		return err == nil && st.Size() > 0
	})
	return func() []float64 {
		cmd.Process.Signal(os.Interrupt)
		cmd.Wait()
		b, err := os.ReadFile(path)
		if err != nil {
			p.t.Fatal(err)
		}
		out := make([]float64, len(b)/8)
		for i := range out {
			out[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(b[8*i:])))
		}
		return out
	}
}

// Tone returns the amplitude of one frequency in a recording.
func Tone(x []float64, freq, rate float64) float64 {
	var re, im, sum float64
	for i, v := range x {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(len(x)))
		s, c := math.Sincos(2 * math.Pi * freq * float64(i) / rate)
		re, im, sum = re+w*v*c, im+w*v*s, sum+w
	}
	return 2 * math.Hypot(re, im) / sum
}
