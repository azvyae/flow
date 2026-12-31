//go:build darwin && cgo

package output

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework AudioUnit -framework AudioToolbox -framework CoreAudio -framework CoreFoundation
#include <stdlib.h>
#include "coreaudio_darwin.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/azvyae/flow/internal/audio/ring"
	"github.com/azvyae/flow/internal/core"
)

type coreAudio struct {
	mu       sync.Mutex
	monitor  *C.struct_ca_monitor
	writer   *os.File
	done     chan struct{}
	closed   chan struct{}
	watchers map[chan []core.OutputDevice]struct{}
	streams  map[*coreAudioStream]struct{}
	last     []core.OutputDevice
}

func newSystem() (Backend, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("coreaudio: open notification pipe: %w", err)
	}
	var status C.OSStatus
	monitor := C.ca_monitor_open(C.int(writer.Fd()), &status)
	if monitor == nil {
		reader.Close()
		writer.Close()
		return nil, fmt.Errorf("%w: %w", ErrNoAudioSystem, caError("watch output devices", status))
	}
	b := &coreAudio{
		monitor: monitor, writer: writer, done: make(chan struct{}), closed: make(chan struct{}),
		watchers: make(map[chan []core.OutputDevice]struct{}), streams: make(map[*coreAudioStream]struct{}),
	}
	go b.run(reader)
	return b, nil
}

func caError(op string, status C.OSStatus) error {
	n := uint32(status)
	code := []byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	for _, c := range code {
		if c < 32 || c > 126 {
			return fmt.Errorf("coreaudio: %s (OSStatus %d)", op, int32(status))
		}
	}
	return fmt.Errorf("coreaudio: %s (OSStatus %q)", op, code)
}

func (*coreAudio) Name() string { return "coreaudio" }

func (b *coreAudio) Close() error {
	b.mu.Lock()
	if b.monitor == nil {
		b.mu.Unlock()
		<-b.done
		return nil
	}
	if len(b.streams) != 0 {
		b.mu.Unlock()
		return errors.New("coreaudio: close streams before closing the backend")
	}
	C.ca_monitor_close(b.monitor)
	b.monitor = nil
	close(b.closed)
	err := b.writer.Close()
	b.mu.Unlock()
	<-b.done
	return err
}

func caString(s *C.char) string {
	defer C.free(unsafe.Pointer(s))
	return C.GoString(s)
}

func caOutputDevice(id, def C.AudioDeviceID, uid string) core.OutputDevice {
	name := caString(C.ca_name(id))
	if name == "" {
		name = uid
	}
	var count C.size_t
	ranges := C.ca_rates(id, &count)
	defer C.free(unsafe.Pointer(ranges))
	rates := []int{}
	for _, span := range unsafe.Slice(ranges, int(count)) {
		low, high := float64(span.mMinimum), float64(span.mMaximum)
		if low == high && low > 0 {
			rates = append(rates, int(math.Round(low)))
			continue
		}
		for _, r := range caCommonRates {
			if float64(r) >= low && float64(r) <= high {
				rates = append(rates, r)
			}
		}
	}
	if rate := caRate(C.ca_rate(id)); rate > 0 {
		rates = append(rates, rate)
	}
	slices.Sort(rates)
	return core.OutputDevice{
		ID: uid, Name: name, Kind: C.GoString(C.ca_kind(id)), IsDefault: id == def,
		SampleRates: slices.Compact(rates), MaxBitDepth: int(C.ca_max_bits(id)),
	}
}

// HAL can publish continuous rate ranges. These are the standard PCM rates
// to expose for those devices, in addition to the current nominal rate.
var caCommonRates = []int{8000, 11025, 16000, 22050, 24000, 32000, 44100, 48000, 64000, 88200, 96000,
	128000, 176400, 192000, 256000, 352800, 384000, 705600, 768000}

func caRate(rate C.double) int {
	if rate <= 0 || rate > math.MaxUint32 || math.IsNaN(float64(rate)) {
		return 0
	}
	return int(math.Round(float64(rate)))
}

func caDeviceIDs() ([]C.AudioDeviceID, error) {
	var ids *C.AudioDeviceID
	var count C.size_t
	if status := C.ca_devices(&ids, &count); status != 0 {
		return nil, fmt.Errorf("%w: %w", ErrNoAudioSystem, caError("list devices", status))
	}
	defer C.free(unsafe.Pointer(ids))
	return slices.Clone(unsafe.Slice(ids, int(count))), nil
}

func caDevices(def C.AudioDeviceID) ([]core.OutputDevice, error) {
	ids, err := caDeviceIDs()
	if err != nil {
		return nil, err
	}
	list := []core.OutputDevice{}
	for _, id := range ids {
		if C.ca_is_output(id) != 0 {
			if uid := caString(C.ca_uid(id)); uid != "" {
				list = append(list, caOutputDevice(id, def, uid))
			}
		}
	}
	slices.SortFunc(list, func(a, b core.OutputDevice) int {
		if order := strings.Compare(a.Name, b.Name); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return list, nil
}

func (b *coreAudio) Devices(ctx context.Context) ([]core.OutputDevice, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.monitor == nil {
		return nil, ErrNoAudioSystem
	}
	return caDevices(C.ca_default())
}

func (b *coreAudio) Watch(ctx context.Context) (<-chan []core.OutputDevice, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.monitor == nil {
		return nil, ErrNoAudioSystem
	}
	if len(b.watchers) == 0 {
		var err error
		b.last, err = caDevices(C.ca_default())
		if err != nil {
			return nil, err
		}
	}
	ch := make(chan []core.OutputDevice, 1)
	b.watchers[ch] = struct{}{}
	go func() {
		select {
		case <-ctx.Done():
		case <-b.closed:
		}
		b.mu.Lock()
		delete(b.watchers, ch)
		b.mu.Unlock()
		close(ch)
	}()
	return ch, nil
}

func (b *coreAudio) run(reader *os.File) {
	defer close(b.done)
	defer reader.Close()
	var buf [256]byte
	for {
		if _, err := reader.Read(buf[:]); err != nil {
			if !errors.Is(err, io.EOF) {
				b.mu.Lock()
				for s := range b.streams {
					s.notify(Event{Kind: Lost, Err: fmt.Errorf("coreaudio: read notifications: %w", err)})
				}
				b.mu.Unlock()
			}
			return
		}
		b.refresh()
	}
}

func (b *coreAudio) refresh() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.monitor == nil || (len(b.watchers) == 0 && len(b.streams) == 0) {
		return
	}
	def := C.ca_default()
	if len(b.watchers) > 0 {
		if list, err := caDevices(def); err == nil && !reflect.DeepEqual(b.last, list) {
			b.last = list
			for ch := range b.watchers {
				select {
				case <-ch:
				default:
				}
				copy := slices.Clone(list)
				for i := range copy {
					copy[i].SampleRates = slices.Clone(copy[i].SampleRates)
				}
				ch <- copy
			}
		}
	}
	for s := range b.streams {
		s.refresh(def)
	}
}

func caFindDevice(uid string) (C.AudioDeviceID, string, error) {
	if uid == "" {
		id := C.ca_default()
		if id != 0 && C.ca_is_output(id) != 0 {
			return id, caString(C.ca_uid(id)), nil
		}
		return 0, "", fmt.Errorf("%w: Core Audio has no default output", ErrDeviceNotFound)
	}
	ids, err := caDeviceIDs()
	if err != nil {
		return 0, "", err
	}
	for _, id := range ids {
		if C.ca_is_output(id) != 0 && caString(C.ca_uid(id)) == uid {
			return id, uid, nil
		}
	}
	return 0, "", fmt.Errorf("%w: Core Audio output %q", ErrDeviceNotFound, uid)
}

type coreAudioStream struct {
	backend  *coreAudio
	cfg      Config
	id       C.AudioDeviceID
	uid      string
	native   *C.struct_ca_stream
	state    unsafe.Pointer
	data     unsafe.Pointer
	rb       *ring.Buffer
	events   chan Event
	info     Info
	denied   string
	finished bool // a terminal event was queued

	// macOS makes another device the default while this process hogs the
	// default one. That stand-in is not a choice of the user to follow.
	opened  time.Time
	standIn C.AudioDeviceID
}

func (b *coreAudio) Open(ctx context.Context, cfg Config) (Stream, error) {
	if err := cfg.check(); err != nil {
		return nil, err
	}
	if cfg.Format.SampleRate > math.MaxUint32 || cfg.bufferFrames() > math.MaxInt/8/cfg.Format.Channels {
		return nil, fmt.Errorf("coreaudio: out of range PCM configuration %v", cfg.Format)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.monitor == nil {
		return nil, ErrNoAudioSystem
	}
	id, uid, err := caFindDevice(cfg.DeviceID)
	if err != nil {
		return nil, err
	}
	canHog := cfg.Exclusive
	for s := range b.streams {
		if s.id == id {
			if s.info.Exclusive {
				return nil, errors.New("coreaudio: this device is already open exclusively in Flow")
			}
			canHog = false
		}
	}

	samples := ring.SamplesFor(cfg.bufferFrames(), cfg.Format.Channels)
	s := &coreAudioStream{
		backend: b, cfg: cfg, id: id, uid: uid, events: make(chan Event, 1),
		state: C.calloc(1, C.size_t(ring.StateSize)), data: C.calloc(C.size_t(samples), 4),
	}
	if s.state == nil || s.data == nil {
		s.freeRing()
		return nil, errors.New("coreaudio: allocate sample ring")
	}
	s.rb = ring.Over((*ring.State)(s.state), unsafe.Slice((*int32)(s.data), samples), cfg.Format.Channels)
	native := C.struct_ca_config{
		rate: C.uint32_t(cfg.Format.SampleRate), channels: C.uint32_t(cfg.Format.Channels),
		bits: C.uint32_t(cfg.Format.BitDepth), ring_state: (*C.struct_flow_ring_state)(s.state),
		ring_data: (*C.int32_t)(s.data), ring_mask: C.uint64_t(samples - 1),
	}
	if cfg.Format.Float {
		native.is_float = 1
	}
	if cfg.Processed {
		native.processed = 1
	}
	if cfg.FadeIn {
		native.fade_in = 1
	}
	if canHog {
		openErr, cleanupErr := s.openNative(&native, true)
		if cleanupErr != nil {
			s.freeRing()
			return nil, errors.Join(openErr, cleanupErr)
		}
		if openErr != nil {
			s.denied = openErr.Error()
			if cfg.DeviceID == "" {
				caAwaitDefault(id)
			}
		}
	} else if cfg.Exclusive {
		s.denied = "another Flow stream is using the device"
	}
	if s.native == nil && ctx.Err() == nil {
		openErr, cleanupErr := s.openNative(&native, false)
		if err := errors.Join(openErr, cleanupErr); err != nil {
			s.freeRing()
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, s.closeNative())
	}
	var facts C.struct_ca_facts
	C.ca_facts(s.native, &facts)
	if facts.alive == 0 {
		return nil, errors.Join(fmt.Errorf("%w: Core Audio output %q was removed", ErrDeviceNotFound, uid), s.closeNative())
	}
	s.opened = time.Now()
	s.info = s.makeInfo(s.effectiveDefault(C.ca_default()), &facts)
	b.streams[s] = struct{}{}
	return s, nil
}

// caAwaitDefault gives macOS a moment to make id the default output again
// after its hog mode ended, so that the next Open does not take the stand-in.
func caAwaitDefault(id C.AudioDeviceID) {
	for i := 0; i < 50 && C.ca_default() != id; i++ {
		time.Sleep(10 * time.Millisecond)
	}
}

// effectiveDefault is the default output as the user chose it: the stand-in
// that macOS picks when an exclusive stream takes the default device counts
// as that device.
func (s *coreAudioStream) effectiveDefault(def C.AudioDeviceID) C.AudioDeviceID {
	if s.cfg.DeviceID != "" || def == 0 || def == s.id || C.ca_is_exclusive(s.native) == 0 {
		return def
	}
	if s.standIn == 0 && time.Since(s.opened) < 2*time.Second {
		s.standIn = def
	}
	if def == s.standIn {
		return s.id
	}
	return def
}

func (s *coreAudioStream) openNative(cfg *C.struct_ca_config, exclusive bool) (error, error) {
	var status, cleanup C.OSStatus
	var operation *C.char
	var hog C.int
	if exclusive {
		hog = 1
	}
	s.native = C.ca_open(s.id, cfg, s.backend.monitor, hog, &operation, &status, &cleanup)
	if status == 0 {
		return nil, nil
	}
	var err error
	if cleanup != 0 {
		err = caError("restore the device after an unsuccessful open", cleanup)
	}
	return caError(C.GoString(operation), status), err
}

func (s *coreAudioStream) freeRing() {
	C.free(s.state)
	C.free(s.data)
	s.state, s.data = nil, nil
}

func (s *coreAudioStream) closeNative() error {
	var status C.OSStatus
	quiesced := C.int(1)
	if s.native != nil {
		status = C.ca_close(s.native, &quiesced)
		s.native = nil
	}
	if quiesced != 0 {
		s.freeRing()
	}
	if status != 0 {
		return caError("close the stream", status)
	}
	return nil
}

func (s *coreAudioStream) Ring() *ring.Buffer    { return s.rb }
func (s *coreAudioStream) Events() <-chan Event  { return s.events }
func (s *coreAudioStream) Need() <-chan struct{} { return nil }
func (s *coreAudioStream) Wake()                 {}

func (s *coreAudioStream) Start() error {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	if s.native != nil {
		if status := C.ca_start(s.native); status != 0 {
			return caError("start playback", status)
		}
	}
	return nil
}

func (s *coreAudioStream) Stop() error {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	if s.native != nil {
		if status := C.ca_stop(s.native); status != 0 {
			return caError("stop playback", status)
		}
	}
	return nil
}

func (s *coreAudioStream) Delay() int64 {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	if s.native == nil {
		return 0
	}
	return int64(C.ca_delay(s.native))
}

func (s *coreAudioStream) SetGain(gain float64) {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	if s.native != nil {
		C.ca_gain(s.native, C.double(clampGain(gain)))
	}
}

func (s *coreAudioStream) Close() error {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	if s.native == nil {
		return nil
	}
	delete(s.backend.streams, s)
	close(s.events)
	err := s.closeNative()
	if s.standIn != 0 && C.ca_is_output(s.id) != 0 {
		caAwaitDefault(s.id)
	}
	return err
}

func (s *coreAudioStream) Info() Info {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	if s.native == nil {
		return Info{Encoding: s.info.Encoding, Reasons: []string{"unknown"}}
	}
	i := s.info
	i.Device.SampleRates = slices.Clone(i.Device.SampleRates)
	i.Reasons, i.Notes = slices.Clone(i.Reasons), slices.Clone(i.Notes)
	return i
}

func (s *coreAudioStream) notify(event Event) {
	if s.finished {
		return
	}
	if event.Kind != InfoChanged {
		s.finished = true
	}
	select {
	case <-s.events:
	default:
	}
	s.events <- event
}

func (s *coreAudioStream) refresh(def C.AudioDeviceID) {
	if s.finished {
		return
	}
	def = s.effectiveDefault(def)
	if s.cfg.DeviceID == "" && def != 0 && def != s.id {
		s.notify(Event{Kind: Reopen})
		return
	}
	var facts C.struct_ca_facts
	C.ca_facts(s.native, &facts)
	if facts.alive == 0 {
		s.notify(Event{Kind: Lost, Err: fmt.Errorf("%w: Core Audio output %q was removed", ErrDeviceNotFound, s.uid)})
		return
	}
	info := s.makeInfo(def, &facts)
	previous := s.info
	s.info = info
	if facts.stale != 0 || (previous.Exclusive && (!info.Exclusive || facts.direct_match == 0)) {
		s.notify(Event{Kind: Reopen})
	} else if !reflect.DeepEqual(previous, info) {
		s.notify(Event{Kind: InfoChanged})
	}
}

func (s *coreAudioStream) makeInfo(def C.AudioDeviceID, f *C.struct_ca_facts) Info {
	info := Info{
		Device: caOutputDevice(s.id, def, s.uid), Encoding: Encoding(f.encoding),
		Exclusive: f.owned != 0, ExclusiveDenied: s.denied,
		GraphRate: caRate(f.graph_rate), DeviceRate: caRate(f.device_rate),
		DeviceBits: int(f.physical_bits), DeviceChannels: int(f.physical_channels),
	}
	src := s.cfg.Format
	if bits := s.cfg.SourceBits; bits > 0 && bits <= 24 && info.Encoding == F32 {
		// Integers the player carries as floats, which hold them exactly.
		src.Float, src.BitDepth = false, bits
	}
	info.Resampled = info.GraphRate > 0 && info.GraphRate != src.SampleRate ||
		info.DeviceRate > 0 && info.GraphRate > 0 && info.GraphRate != info.DeviceRate
	if info.Resampled {
		info.Reasons = append(info.Reasons, "resampled")
		info.Notes = append(info.Notes, fmt.Sprintf("source %d Hz, HAL %d Hz, device %d Hz", src.SampleRate, info.GraphRate, info.DeviceRate))
	}
	if !info.Exclusive {
		info.Reasons = append(info.Reasons, "shared")
		if info.ExclusiveDenied != "" {
			info.Notes = append(info.Notes, info.ExclusiveDenied)
		}
	}
	if info.Device.Kind == "bluetooth" {
		info.Reasons = append(info.Reasons, "bluetooth")
	}
	unknown := false
	add := func(note string) {
		info.Notes = append(info.Notes, note)
		unknown = true
	}
	if info.GraphRate == 0 || info.DeviceRate == 0 || info.DeviceBits == 0 || info.DeviceChannels == 0 {
		add("Core Audio did not report a uniform physical PCM format")
	} else if info.DeviceChannels != src.Channels {
		add(fmt.Sprintf("Core Audio maps %d source channels to %d device channels", src.Channels, info.DeviceChannels))
	}
	if !Lossless(src, info.Encoding) {
		add("the Core Audio client format has less precision than the source")
	}
	if f.direct_match == 0 {
		add("the HAL client format and physical PCM data path are not verified to match")
	}
	if f.volume != 0 {
		add("a device volume or mute control is active and Core Audio does not identify where it is applied")
	}
	if info.Device.Kind == "virtual" || info.Device.Kind == "network" {
		add("the output transport does not expose how PCM reaches the final device")
	}
	if unknown {
		info.Reasons = append(info.Reasons, "unknown")
	}
	return info
}
