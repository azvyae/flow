//go:build linux && cgo

package output

/*
#cgo pkg-config: libpipewire-0.3
#cgo LDFLAGS: -lm
#include "pw.h"

// cgo cannot take the address of a field of a C struct that holds atomics
// cleanly from Go, so the few direct calls go through these helpers.
static void sw_set_gain(struct sw_stream *s, double g) { flow_rt_set_gain(&s->rt, g); }
static void sw_lock(struct sw_conn *c) { pw_thread_loop_lock(c->loop); }
static void sw_unlock(struct sw_conn *c) { pw_thread_loop_unlock(c->loop); }
static int sw_is_gone(struct sw_conn *c) { return c->gone; }
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/azvyae/flow/internal/audio/ring"
	"github.com/azvyae/flow/internal/core"
)

// pipewire is the Linux backend: one connection to the PipeWire daemon,
// shared by the device list and all streams.
type pipewire struct {
	conn   *C.struct_sw_conn
	notify *os.File // read end of the pipe the C side writes change notes to

	mu       sync.Mutex
	streams  map[*pwStream]struct{}
	watchers map[chan []core.OutputDevice]struct{}
	last     []core.OutputDevice
	gone     bool
}

func newSystem() (Backend, error) {
	var fds [2]int
	if err := syscall.Pipe2(fds[:], syscall.O_NONBLOCK|syscall.O_CLOEXEC); err != nil {
		return nil, fmt.Errorf("pipewire: %w", err)
	}
	errbuf := (*C.char)(C.calloc(1, 256))
	defer C.free(unsafe.Pointer(errbuf))
	conn := C.sw_connect(C.int(fds[1]), errbuf, 256)
	if conn == nil {
		syscall.Close(fds[0])
		syscall.Close(fds[1])
		return nil, fmt.Errorf("%w: %s (Flow needs PipeWire; there is no ALSA or PulseAudio fallback)",
			ErrNoAudioSystem, C.GoString(errbuf))
	}
	b := &pipewire{
		conn:     conn,
		notify:   os.NewFile(uintptr(fds[0]), "pipewire-notes"),
		streams:  map[*pwStream]struct{}{},
		watchers: map[chan []core.OutputDevice]struct{}{},
	}
	b.last = b.devices()
	go b.listen(fds[1])
	return b, nil
}

func (b *pipewire) Name() string { return "pipewire" }

// Close disconnects from PipeWire. The shared backend returned by System is
// never closed.
func (b *pipewire) Close() error {
	b.mu.Lock()
	n := len(b.streams)
	b.mu.Unlock()
	if n > 0 {
		return fmt.Errorf("pipewire: %d streams are still open", n)
	}
	b.notify.Close() // ends listen, which frees the connection
	return nil
}

// listen turns the notes the PipeWire thread writes into the pipe into
// device-list updates and stream events. It blocks in the netpoller, so it
// costs nothing while nothing happens.
func (b *pipewire) listen(writeFD int) {
	defer func() {
		C.sw_disconnect(b.conn)
		syscall.Close(writeFD)
	}()
	buf := make([]byte, 512)
	for {
		n, err := b.notify.Read(buf)
		if err != nil {
			return
		}
		notes := string(buf[:n])
		gone := strings.ContainsRune(notes, C.SW_NOTE_GONE)
		b.mu.Lock()
		if gone {
			b.gone = true
		}
		streams := make([]*pwStream, 0, len(b.streams))
		for s := range b.streams {
			streams = append(streams, s)
		}
		b.mu.Unlock()
		for _, s := range streams {
			s.check(gone)
		}
		if gone || strings.ContainsRune(notes, C.SW_NOTE_REGISTRY) {
			b.publish()
		}
	}
}

// publish sends the device list to the watchers when it changed.
func (b *pipewire) publish() {
	list := b.devices()
	b.mu.Lock()
	defer b.mu.Unlock()
	if reflect.DeepEqual(list, b.last) {
		return
	}
	b.last = list
	for ch := range b.watchers {
		// A watcher that is behind gets the newest list, not a queue of
		// old ones.
		select {
		case <-ch:
		default:
		}
		ch <- list
	}
}

func (b *pipewire) snapshot() ([]C.struct_sw_node_info, string) {
	nodes := make([]C.struct_sw_node_info, C.SW_MAX_NODES)
	var def [256]C.char
	n := C.sw_snapshot(b.conn, &nodes[0], C.SW_MAX_NODES, &def[0], 256)
	return nodes[:n], C.GoString(&def[0])
}

func (b *pipewire) devices() []core.OutputDevice {
	nodes, def := b.snapshot()
	out := make([]core.OutputDevice, 0, len(nodes))
	for i := range nodes {
		out = append(out, pwDevice(&nodes[i], def))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (b *pipewire) Devices(context.Context) ([]core.OutputDevice, error) {
	if b.isGone() {
		return nil, fmt.Errorf("%w: the connection to PipeWire was lost", ErrNoAudioSystem)
	}
	return b.devices(), nil
}

func (b *pipewire) isGone() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.gone
}

func (b *pipewire) Watch(ctx context.Context) (<-chan []core.OutputDevice, error) {
	ch := make(chan []core.OutputDevice, 1)
	b.mu.Lock()
	b.watchers[ch] = struct{}{}
	b.mu.Unlock()
	go func() {
		<-ctx.Done()
		b.mu.Lock()
		delete(b.watchers, ch)
		b.mu.Unlock()
		close(ch)
	}()
	return ch, nil
}

// commonRates are the rates listed for a device that accepts a range.
var commonRates = []int{8000, 11025, 16000, 22050, 32000, 44100, 48000, 88200, 96000, 176400, 192000, 352800, 384000, 705600, 768000}

func pwDevice(n *C.struct_sw_node_info, def string) core.OutputDevice {
	d := core.OutputDevice{
		ID:          C.GoString(&n.name[0]),
		Name:        C.GoString(&n.description[0]),
		Kind:        pwKind(n),
		SampleRates: []int{},
		MaxBitDepth: int(n.max_bits),
	}
	if d.Name == "" {
		d.Name = d.ID
	}
	d.IsDefault = d.ID != "" && d.ID == def
	for i := 0; i < int(n.n_rates); i++ {
		d.SampleRates = append(d.SampleRates, int(n.rates[i]))
	}
	if n.rate_max > 0 {
		for _, r := range commonRates {
			if r >= int(n.rate_min) && r <= int(n.rate_max) {
				d.SampleRates = append(d.SampleRates, r)
			}
		}
	}
	sort.Ints(d.SampleRates)
	return d
}

// pwKind guesses what kind of device a sink is from the properties its
// node carries.
func pwKind(n *C.struct_sw_node_info) string {
	name := strings.ToLower(C.GoString(&n.name[0]))
	desc := strings.ToLower(C.GoString(&n.description[0]))
	api := C.GoString(&n.api[0])
	bus := C.GoString(&n.bus[0])
	form := C.GoString(&n.form_factor[0])
	profile := strings.ToLower(C.GoString(&n.profile[0]))
	factory := C.GoString(&n.factory[0])
	has := func(s string, subs ...string) bool {
		for _, sub := range subs {
			if strings.Contains(s, sub) {
				return true
			}
		}
		return false
	}
	switch {
	case api == "bluez5" || bus == "bluetooth" || strings.HasPrefix(name, "bluez_"):
		return "bluetooth"
	case n.is_network != 0 || has(name, "raop_", "rtp-", "rtp_", "tunnel.", "roc-", "snapcast") || has(factory, "raop", "rtp", "tunnel", "roc"):
		return "network"
	case n.has_device == 0 || n.is_virtual != 0 || factory == "support.null-audio-sink":
		return "virtual"
	case has(profile, "hdmi", "displayport") || has(name, "hdmi") || has(desc, "hdmi", "displayport"):
		return "hdmi"
	case has(profile, "headphone", "headset") || form == "headphone" || form == "headset":
		return "headphones"
	case bus == "usb":
		return "usb"
	case bus == "pci" || bus == "platform" || form == "internal" || has(profile, "speaker"):
		return "builtin"
	}
	return "unknown"
}

func (b *pipewire) Open(_ context.Context, cfg Config) (Stream, error) {
	if err := cfg.check(); err != nil {
		return nil, err
	}
	if b.isGone() {
		return nil, fmt.Errorf("%w: the connection to PipeWire was lost", ErrNoAudioSystem)
	}
	nodes, def := b.snapshot()
	target := cfg.DeviceID
	if target != "" {
		found := false
		for i := range nodes {
			if C.GoString(&nodes[i].name[0]) == target {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("%w: no PipeWire sink is named %q", ErrDeviceNotFound, target)
		}
	}
	s := &pwStream{b: b, cfg: cfg, enc: Natural(cfg.Format), events: make(chan Event, 8)}
	samples := ring.SamplesFor(cfg.bufferFrames(), cfg.Format.Channels)
	s.state = C.calloc(1, ring.StateSize)
	s.data = C.calloc(C.size_t(samples), 4)
	if s.state == nil || s.data == nil {
		s.free()
		return nil, fmt.Errorf("pipewire: out of memory")
	}
	s.rb = ring.Over((*ring.State)(s.state), unsafe.Slice((*int32)(s.data), samples), cfg.Format.Channels)
	s.samples = samples

	denied := ""
	if cfg.Exclusive {
		// Exclusive access is to one sink: with no device chosen, to the
		// one that is the default right now.
		exclusiveTarget := target
		if exclusiveTarget == "" {
			exclusiveTarget = def
		}
		err := s.connect(exclusiveTarget, true)
		if err == nil {
			s.exclusive = true
		} else {
			denied = err.Error()
		}
	}
	if !s.exclusive {
		if err := s.connect(target, false); err != nil {
			s.free()
			return nil, fmt.Errorf("pipewire: %w", err)
		}
	}
	s.denied = denied
	s.signature = s.sign(s.Info())
	b.mu.Lock()
	b.streams[s] = struct{}{}
	b.mu.Unlock()
	return s, nil
}

type pwStream struct {
	b       *pipewire
	cfg     Config
	enc     Encoding
	c       *C.struct_sw_stream
	state   unsafe.Pointer // C memory of the ring's control block
	data    unsafe.Pointer // C memory of the ring's samples
	samples int
	rb      *ring.Buffer
	events  chan Event

	exclusive bool   // the stream was linked with node.exclusive
	denied    string // why exclusive access was refused

	mu        sync.Mutex
	signature string
	lost      bool
	closed    bool
}

// connect creates the PipeWire stream and waits until it is linked.
func (s *pwStream) connect(target string, exclusive bool) error {
	b := s.b
	f := s.cfg.Format
	var cfg C.struct_sw_stream_config
	if target != "" {
		cfg.target = C.CString(target)
		defer C.free(unsafe.Pointer(cfg.target))
	}
	cfg.media_name = C.CString(s.cfg.MediaName)
	defer C.free(unsafe.Pointer(cfg.media_name))
	cfg.rate, cfg.channels = C.uint32_t(f.SampleRate), C.uint32_t(f.Channels)
	cfg.src_bits = C.uint32_t(f.BitDepth)
	if f.Float {
		cfg.src_float = 1
	}
	cfg.enc = C.uint32_t(s.enc)
	if Lossless(f, s.enc) {
		cfg.exact = 1
	}
	if exclusive {
		cfg.exclusive = 1
	}
	if s.cfg.FadeIn {
		cfg.fade_in = 1
	}
	// A tenth of a second per cycle is plenty for music and keeps the
	// realtime thread asleep most of the time; the graph clamps it. An
	// equalizer has to follow the user's finger, so there half of that is the
	// most. With PipeWire's default limit of 2048 frames both come out the
	// same, which matters: a graph that changes its cycle can drop samples.
	cfg.period = C.uint32_t(f.SampleRate / 10)
	if s.cfg.Processed {
		cfg.period = C.uint32_t(f.SampleRate / 20)
	}
	cfg.ring_state = (*C.struct_flow_ring_state)(s.state)
	cfg.ring_data = (*C.int32_t)(s.data)
	cfg.ring_mask = C.uint64_t(s.samples - 1)

	errbuf := (*C.char)(C.calloc(1, 256))
	defer C.free(unsafe.Pointer(errbuf))
	// The loop's lock belongs to the thread that took it.
	runtime.LockOSThread()
	C.sw_lock(b.conn)
	defer runtime.UnlockOSThread()
	defer C.sw_unlock(b.conn)
	st := C.sw_stream_open(b.conn, &cfg, errbuf, 256)
	if st == nil {
		return fmt.Errorf("%s", C.GoString(errbuf))
	}
	switch C.sw_stream_wait(st, 3) {
	case 0:
		s.c = st
		return nil
	case -1:
		reason := C.GoString(&st.error[0])
		C.sw_stream_close(st)
		if reason == "" {
			reason = "the stream was disconnected"
		}
		if exclusive && strings.Contains(reason, "no target node available") {
			reason = "the device is in use by another application"
		}
		return fmt.Errorf("%s", reason)
	default:
		C.sw_stream_close(st)
		return fmt.Errorf("the session manager did not link the stream to a device")
	}
}

func (s *pwStream) free() {
	if s.state != nil {
		C.free(s.state)
		s.state = nil
	}
	if s.data != nil {
		C.free(s.data)
		s.data = nil
	}
}

func (s *pwStream) Ring() *ring.Buffer    { return s.rb }
func (s *pwStream) Events() <-chan Event  { return s.events }
func (s *pwStream) Need() <-chan struct{} { return nil }
func (s *pwStream) Wake()                 {}

// Quantum implements Quantumer.
func (s *pwStream) Quantum() int {
	if !s.alive() {
		return 0
	}
	return int(C.sw_stream_quantum(s.c))
}

func (s *pwStream) alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed
}

func (s *pwStream) Start() error {
	if !s.alive() {
		return nil
	}
	if res := C.sw_stream_set_active(s.c, 1); res < 0 {
		return fmt.Errorf("pipewire: cannot start the stream (%d)", int(res))
	}
	return nil
}

func (s *pwStream) Stop() error {
	if !s.alive() {
		return nil
	}
	if res := C.sw_stream_set_active(s.c, 0); res < 0 {
		return fmt.Errorf("pipewire: cannot stop the stream (%d)", int(res))
	}
	return nil
}

func (s *pwStream) SetGain(g float64) {
	if s.alive() {
		C.sw_set_gain(s.c, C.double(clampGain(g)))
	}
}

func (s *pwStream) Delay() int64 {
	if !s.alive() {
		return 0
	}
	runtime.LockOSThread()
	C.sw_lock(s.b.conn)
	defer runtime.UnlockOSThread()
	defer C.sw_unlock(s.b.conn)
	return int64(C.sw_stream_delay(s.c))
}

func (s *pwStream) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	s.b.mu.Lock()
	delete(s.b.streams, s)
	s.b.mu.Unlock()
	runtime.LockOSThread()
	C.sw_lock(s.b.conn)
	C.sw_stream_close(s.c)
	C.sw_unlock(s.b.conn)
	runtime.UnlockOSThread()
	// The realtime callback is gone with the stream: the ring can go too.
	s.free()
	close(s.events)
	return nil
}

func (s *pwStream) send(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.events <- ev:
	default:
	}
}

// check is called when PipeWire reported a change: it tells the player when
// the stream died or the facts about it are no longer the same.
func (s *pwStream) check(gone bool) {
	s.mu.Lock()
	if s.closed || s.lost {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	var f C.struct_sw_facts
	C.sw_stream_facts(s.c, &f)
	if gone || f.state == C.PW_STREAM_STATE_ERROR || f.state == C.PW_STREAM_STATE_UNCONNECTED {
		reason := C.GoString(&f.error[0])
		if gone {
			reason = "the connection to PipeWire was lost"
		} else if reason == "" {
			reason = "the device was removed"
		}
		s.mu.Lock()
		s.lost = true
		s.mu.Unlock()
		s.send(Event{Kind: Lost, Err: fmt.Errorf("pipewire: %s", reason)})
		return
	}
	sig := s.sign(s.info(&f))
	s.mu.Lock()
	changed := sig != s.signature
	s.signature = sig
	s.mu.Unlock()
	if changed {
		s.send(Event{Kind: InfoChanged})
	}
}

// sign reduces Info to what matters for "did something change".
func (s *pwStream) sign(i Info) string {
	return fmt.Sprint(i.Device.ID, i.Exclusive, i.GraphRate, i.DeviceRate, i.DeviceBits, i.DeviceChannels, i.Reasons)
}

func (s *pwStream) Info() Info {
	if !s.alive() {
		return Info{Encoding: s.enc, Reasons: []string{"unknown"}}
	}
	var f C.struct_sw_facts
	C.sw_stream_facts(s.c, &f)
	return s.info(&f)
}

// info turns the facts PipeWire reports into Info. The stream is only
// called transparent when every step between it and the device is known to
// leave the samples alone.
func (s *pwStream) info(f *C.struct_sw_facts) Info {
	src := s.cfg.Format
	if bits := s.cfg.SourceBits; bits > 0 && bits <= 24 {
		// Integers the player carries as floats, which hold them exactly.
		src.Float, src.BitDepth = false, bits
	}
	_, def := "", ""
	if f.have_sink != 0 {
		_, def = s.b.snapshot()
	}
	info := Info{Encoding: s.enc, ExclusiveDenied: s.denied, GraphRate: int(f.graph_rate)}
	var resampled, volume, unknown bool
	note := func(format string, args ...any) { info.Notes = append(info.Notes, fmt.Sprintf(format, args...)) }

	if f.have_sink != 0 {
		info.Device = pwDevice(&f.sink, def)
		info.DeviceRate, info.DeviceBits, info.DeviceChannels = int(f.sink.cur_rate), int(f.sink.cur_bits), int(f.sink.cur_channels)
	} else {
		info.Device = core.OutputDevice{ID: s.cfg.DeviceID, Name: s.cfg.DeviceID, Kind: "unknown", SampleRates: []int{}}
		unknown = true
		note("the stream is not linked to a sink")
	}

	// Sample rate: the stream's own converter resamples when the graph runs
	// at another rate, the sink's converter when the device does.
	switch {
	case info.GraphRate == 0:
		unknown = true
		note("the graph has not run yet: its rate is not known")
	case info.GraphRate != src.SampleRate:
		resampled = true
		note("the PipeWire graph runs at %d Hz, the file is %d Hz: the stream is resampled", info.GraphRate, src.SampleRate)
	}
	if info.DeviceRate != 0 && info.GraphRate != 0 && info.DeviceRate != info.GraphRate {
		resampled = true
		note("the device runs at %d Hz, the graph at %d Hz: the sink resamples", info.DeviceRate, info.GraphRate)
	}
	if f.have_sink != 0 && f.driver_id != 0 && f.driver_id != f.sink.id {
		resampled = true
		note("the device follows the clock of another device: the sink resamples to keep in step")
	}

	if f.have_sink != 0 {
		switch {
		case f.sink.soft_known == 0:
			unknown = true
			note("the software volume of the sink is not known")
		case f.sink.soft_mute != 0 || f.sink.soft_min != 1 || f.sink.soft_max != 1:
			volume = true
			note("the sink applies a software volume (%.3f)", float64(f.sink.soft_min))
		}
		if info.DeviceRate == 0 {
			unknown = true
			note("the device format is not known")
		} else {
			if info.DeviceChannels != src.Channels {
				unknown = true
				note("%d channels are mixed to the device's %d", src.Channels, info.DeviceChannels)
			}
			if f.sink.cur_float == 0 && info.DeviceBits < src.BitDepth && !src.Float {
				unknown = true
				note("the device takes %d bits, the file has %d", info.DeviceBits, src.BitDepth)
			}
		}
		if info.Device.Kind == "virtual" || info.Device.Kind == "network" {
			unknown = true
			note("what a %s sink does with the samples cannot be seen", info.Device.Kind)
		}
	}
	// The PipeWire graph carries float32: integers up to 24 bits pass
	// through it exactly, wider ones and float files headed for an integer
	// device do not.
	if !src.Float && src.BitDepth > 24 {
		unknown = true
		note("PipeWire carries 24 bits of precision; %d-bit samples are rounded", src.BitDepth)
	}
	if src.Float && (f.have_sink == 0 || f.sink.cur_float == 0) {
		unknown = true
		note("float samples are converted to the device's integers")
	}

	info.Exclusive = s.exclusive && f.have_sink != 0 && f.other_links == 0
	if s.exclusive && !info.Exclusive && f.have_sink != 0 {
		note("another stream is linked to the device although exclusive access was granted")
	}
	info.Resampled = resampled
	if resampled {
		info.Reasons = append(info.Reasons, "resampled")
	}
	if volume {
		info.Reasons = append(info.Reasons, "volume")
	}
	if !info.Exclusive {
		info.Reasons = append(info.Reasons, "shared")
		if s.denied != "" {
			note("exclusive access was refused: %s", s.denied)
		}
	}
	if info.Device.Kind == "bluetooth" {
		info.Reasons = append(info.Reasons, "bluetooth")
	}
	if unknown {
		info.Reasons = append(info.Reasons, "unknown")
	}
	return info
}
