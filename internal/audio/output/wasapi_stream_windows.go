package output

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/azvyae/flow/internal/audio/ring"
	"github.com/azvyae/flow/internal/core"
	"golang.org/x/sys/windows"
)

func (b *wasapi) Open(ctx context.Context, cfg Config) (Stream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := wasapiCheckFormat(cfg); err != nil {
		return nil, err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, ErrNoAudioSystem
	}
	b.active++
	b.mu.Unlock()

	s := &wasapiStream{
		follow: cfg.DeviceID == "", requests: make(chan wasapiRequest), done: make(chan struct{}),
		events: make(chan Event, 1),
	}
	ready := make(chan error)
	go b.runStream(ctx, s, cfg, ready)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case err := <-ready:
		if err != nil {
			<-s.done
			return nil, err
		}
		return s, nil
	}
}

type wasapiOp uint8

const (
	wasapiStart wasapiOp = iota
	wasapiStop
	wasapiDelay
	wasapiClose
)

type wasapiRequest struct {
	op    wasapiOp
	reply chan wasapiResult
}

type wasapiResult struct {
	delay int64
	err   error
}

type wasapiStream struct {
	follow   bool
	rb       *ring.Buffer
	render   *Renderer
	requests chan wasapiRequest
	done     chan struct{}
	events   chan Event

	mu   sync.Mutex // serializes device notifications, Info and event delivery
	info Info
	lost error
}

func (s *wasapiStream) Ring() *ring.Buffer    { return s.rb }
func (s *wasapiStream) Events() <-chan Event  { return s.events }
func (s *wasapiStream) Need() <-chan struct{} { return nil }
func (s *wasapiStream) Wake()                 {}
func (s *wasapiStream) SetGain(g float64)     { s.render.SetGain(g) }
func (s *wasapiStream) Start() error          { return s.request(wasapiStart).err }
func (s *wasapiStream) Stop() error           { return s.request(wasapiStop).err }
func (s *wasapiStream) Delay() int64          { return s.request(wasapiDelay).delay }
func (s *wasapiStream) Close() error {
	res := s.request(wasapiClose)
	<-s.done
	return res.err
}

func (s *wasapiStream) request(op wasapiOp) wasapiResult {
	reply := make(chan wasapiResult, 1)
	select {
	case <-s.done:
		return wasapiResult{}
	case s.requests <- wasapiRequest{op, reply}:
		return <-reply
	}
}

func (s *wasapiStream) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	info := s.info
	info.Device.SampleRates = slices.Clone(info.Device.SampleRates)
	info.Reasons = slices.Clone(info.Reasons)
	info.Notes = slices.Clone(info.Notes)
	return info
}

func (s *wasapiStream) markLost(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markLostLocked(err)
}

func (s *wasapiStream) markLostLocked(err error) {
	if s.lost == nil {
		s.lost = err
		s.notify(Event{Kind: Lost, Err: err})
	}
}

// notify is called with s.mu held. A loss or default change supersedes any
// older event. An InfoChanged event cannot replace either of those events.
func (s *wasapiStream) notify(ev Event) {
	if ev.Kind != InfoChanged {
		select {
		case <-s.events:
		default:
		}
	}
	select {
	case s.events <- ev:
	default:
	}
}

func (s *wasapiStream) devicesChanged(devices []core.OutputDevice) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lost != nil {
		return
	}
	var device core.OutputDevice
	var defaultID string
	for _, d := range devices {
		if d.ID == s.info.Device.ID {
			device = d
		}
		if d.IsDefault {
			defaultID = d.ID
		}
	}
	if device.ID == "" {
		s.markLostLocked(fmt.Errorf("WASAPI render endpoint %q was removed or disabled", s.info.Device.Name))
		return
	}
	prev := s.info.Device
	if device.Name != prev.Name || device.IsDefault != prev.IsDefault || device.Kind != prev.Kind {
		s.info.Device = device
		info := &s.info
		info.Reasons = slices.DeleteFunc(info.Reasons, func(reason string) bool { return reason == "bluetooth" })
		if device.Kind == "bluetooth" {
			i := slices.Index(info.Reasons, "unknown")
			if i < 0 {
				i = len(info.Reasons)
			}
			info.Reasons = slices.Insert(info.Reasons, i, "bluetooth")
		}
		s.notify(Event{Kind: InfoChanged})
	}
	if s.follow && defaultID != "" && defaultID != device.ID {
		s.notify(Event{Kind: Reopen})
	}
}

// volumeActive records whether a hardware volume alters an exclusive stream.
func (s *wasapiStream) volumeActive(active bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.Contains(s.info.Reasons, "volume") == active {
		return
	}
	if active {
		s.info.Reasons = slices.Insert(s.info.Reasons, 0, "volume")
	} else {
		s.info.Reasons = slices.DeleteFunc(s.info.Reasons, func(reason string) bool { return reason == "volume" })
	}
	s.notify(Event{Kind: InfoChanged})
}

func (b *wasapi) runStream(ctx context.Context, s *wasapiStream, cfg Config, ready chan<- error) {
	defer close(s.done)
	defer func() {
		b.mu.Lock()
		delete(b.streams, s)
		b.active--
		close(s.events)
		b.mu.Unlock()
	}()
	uninit, err := wasapiApartment()
	var playback *wasapiPlayback
	if err == nil {
		defer uninit()
		playback, err = wasapiOpen(ctx, s, cfg)
	}
	if err == nil {
		defer playback.client.release()
		defer playback.render.release()
		defer playback.volume.release()
		b.mu.Lock()
		b.streams[s] = struct{}{}
		b.mu.Unlock()
		wasapiSignal(b.changed)
	}
	select {
	case <-ctx.Done():
		return
	case ready <- err:
	}
	if err == nil {
		playback.run(s)
	}
}

type wasapiPlayback struct {
	client, render *wasapiObject
	volume         *wasapiObject // hardware volume of an exclusive stream, or nil
	exclusive      bool
	layout         wasapiLayout
	period         time.Duration
	capacity       uint32
	written        int64 // frames submitted to WASAPI, including padded silence
	pending        []wasapiPacket
	lastDelay      int64
	paddingFrames  uint32
	buffer         *byte // borrowed only between GetBuffer and ReleaseBuffer
}

type wasapiPacket struct{ start, end int64 }

func wasapiOpen(ctx context.Context, s *wasapiStream, cfg Config) (*wasapiPlayback, error) {
	enum, err := wasapiNewEnumerator()
	if err != nil {
		return nil, err
	}
	defer enum.release()
	device, err := wasapiEndpoint(enum, cfg.DeviceID)
	if err != nil {
		return nil, err
	}
	defer device.release()
	var state uint32
	if err := wasapiError("get endpoint state", device.call(6, uintptr(unsafe.Pointer(&state)))); err != nil {
		return nil, err
	}
	if state != wasapiActive {
		return nil, fmt.Errorf("%w: endpoint %q is inactive", ErrDeviceNotFound, cfg.DeviceID)
	}
	var defaultID string
	defaultDevice, err := wasapiEndpoint(enum, "")
	if err == nil {
		defaultID, _ = wasapiEndpointID(defaultDevice)
		defaultDevice.release()
	}
	desc, endpoint, err := wasapiDescribe(device, defaultID)
	if err != nil {
		return nil, err
	}
	info := Info{Device: desc}
	var client *wasapiObject
	var layout wasapiLayout
	if cfg.Exclusive {
		client, layout, err = wasapiOpenExclusive(ctx, device, cfg.Format, cfg.Processed)
		if err == nil {
			info.Exclusive = true
			endpoint = wasapiFormat{cfg.Format.SampleRate, cfg.Format.Channels, layout.validBits}
		} else {
			info.ExclusiveDenied = err.Error()
		}
	}
	if err := ctx.Err(); err != nil {
		client.release()
		return nil, err
	}
	if !info.Exclusive {
		var mixer wasapiFormat
		client, layout, mixer, err = wasapiOpenShared(device, cfg.Format)
		if err != nil {
			if info.ExclusiveDenied != "" {
				err = fmt.Errorf("exclusive access failed (%s), and shared playback failed: %w", info.ExclusiveDenied, err)
			}
			return nil, err
		}
		info.GraphRate = mixer.rate
		info.Resampled = mixer.rate > 0 && mixer.rate != cfg.Format.SampleRate ||
			endpoint.rate > 0 && endpoint.rate != cfg.Format.SampleRate
		if info.Resampled {
			info.Reasons = append(info.Reasons, "resampled")
			info.Notes = append(info.Notes, fmt.Sprintf("Windows shared audio converts the %d Hz stream through a %d Hz mixer", cfg.Format.SampleRate, mixer.rate))
		}
		info.Reasons = append(info.Reasons, "shared")
		info.Notes = append(info.Notes, "Windows shared audio can apply mixing, effects and volume")
		if info.ExclusiveDenied != "" {
			info.Notes = append(info.Notes, "exclusive access was refused: "+info.ExclusiveDenied)
		}
		wasapiSetMediaName(client, cfg.MediaName)
	}
	info.Encoding = layout.encoding
	info.DeviceRate, info.DeviceBits, info.DeviceChannels = endpoint.rate, endpoint.validBits, endpoint.channels
	if desc.Kind == "bluetooth" {
		info.Reasons = append(info.Reasons, "bluetooth")
	}
	if endpoint.rate == 0 || endpoint.validBits == 0 || endpoint.channels == 0 {
		info.Reasons = append(info.Reasons, "unknown")
		info.Notes = append(info.Notes, "Windows did not report the endpoint format")
	}

	var capacity uint32
	if err := wasapiError("get render buffer size", client.call(4, uintptr(unsafe.Pointer(&capacity)))); err != nil {
		client.release()
		return nil, err
	}
	if capacity == 0 {
		client.release()
		return nil, errors.New("WASAPI returned an empty render buffer")
	}
	render, err := wasapiService(client, &wasapiRenderClientID)
	if err != nil {
		client.release()
		return nil, err
	}
	var volume *wasapiObject
	if info.Exclusive {
		if volume, err = wasapiHardwareVolume(device); err != nil {
			if !slices.Contains(info.Reasons, "unknown") {
				info.Reasons = append(info.Reasons, "unknown")
			}
			info.Notes = append(info.Notes, "Windows did not say whether the device has a hardware volume: "+err.Error())
		} else if !wasapiUnity(volume) {
			info.Reasons = slices.Insert(info.Reasons, 0, "volume")
			info.Notes = append(info.Notes, "the device's hardware volume was not at 0 dB when the stream was opened")
		}
	}
	s.info = info
	s.rb = ring.New(cfg.bufferFrames(), cfg.Format.Channels)
	enc := layout.encoding
	if enc == S32 && layout.validBits == 24 {
		enc = S24 // dither at the actual precision, then left-align the words
	}
	s.render = NewRenderer(s.rb, cfg.Format, enc)
	if cfg.FadeIn {
		s.render.FadeIn()
	}
	bufferDuration := time.Duration(capacity) * time.Second / time.Duration(cfg.Format.SampleRate)
	period := min(10*time.Millisecond, max(time.Millisecond, bufferDuration/4))
	return &wasapiPlayback{
		client: client, render: render, volume: volume, exclusive: info.Exclusive, layout: layout, capacity: capacity, period: period,
		pending: make([]wasapiPacket, 0, int(bufferDuration/period)+2),
	}, nil
}

func wasapiOpenExclusive(ctx context.Context, device *wasapiObject, src Format, processed bool) (*wasapiObject, wasapiLayout, error) {
	unsupported := fmt.Errorf("the endpoint does not accept %v in exclusive mode", src)
	for _, layout := range wasapiExclusiveLayouts(src, processed) {
		if err := ctx.Err(); err != nil {
			return nil, wasapiLayout{}, err
		}
		client, err := wasapiActivate(device)
		if err != nil {
			return nil, wasapiLayout{}, err
		}
		w := layout.wave(src)
		hr := client.call(7, wasapiExclusive, uintptr(unsafe.Pointer(&w)), 0) // IsFormatSupported
		if hr == 0 {
			err = wasapiInitialize(client, wasapiExclusive, 0, wasapiBufferHNS, &w)
			if errors.Is(err, syscall.Errno(wasapiNotAligned)) {
				// The failed client knows the next aligned size; a new
				// one has to be initialized with it.
				var frames uint32
				err = wasapiError("get aligned buffer size", client.call(4, uintptr(unsafe.Pointer(&frames))))
				client.release()
				if err != nil {
					return nil, wasapiLayout{}, err
				}
				if client, err = wasapiActivate(device); err != nil {
					return nil, wasapiLayout{}, err
				}
				rate := uint64(src.SampleRate)
				duration := (uint64(frames)*10_000_000 + rate/2) / rate
				err = wasapiInitialize(client, wasapiExclusive, 0, uintptr(duration), &w)
			}
			if err == nil {
				return client, layout, nil
			}
		} else {
			err = wasapiError("check exclusive format", hr)
		}
		client.release()
		switch {
		case err == nil, errors.Is(err, syscall.Errno(wasapiUnsupported)):
			continue
		case errors.Is(err, syscall.Errno(wasapiExclusiveDenied)):
			err = fmt.Errorf("exclusive access is disabled in Windows sound settings: %w", err)
		case errors.Is(err, syscall.Errno(wasapiDeviceInUse)):
			err = fmt.Errorf("the endpoint is in use by another application: %w", err)
		}
		return nil, wasapiLayout{}, err
	}
	return nil, wasapiLayout{}, unsupported
}

func wasapiOpenShared(device *wasapiObject, src Format) (*wasapiObject, wasapiLayout, wasapiFormat, error) {
	var lastErr error
	for _, enc := range []Encoding{Natural(src), F32} {
		client, err := wasapiActivate(device)
		if err != nil {
			return nil, wasapiLayout{}, wasapiFormat{}, err
		}
		mixer, err := wasapiMix(client)
		if err != nil {
			client.release()
			return nil, wasapiLayout{}, wasapiFormat{}, err
		}
		layout := wasapiLayout{encoding: enc, validBits: enc.Bits()}
		w := layout.wave(src)
		err = wasapiInitialize(client, wasapiShared, wasapiAutoConvert|wasapiSRCQuality, wasapiBufferHNS, &w)
		if err == nil {
			return client, layout, mixer, nil
		}
		client.release()
		lastErr = err
		if enc == F32 || !errors.Is(err, syscall.Errno(wasapiUnsupported)) {
			break
		}
	}
	return nil, wasapiLayout{}, wasapiFormat{}, lastErr
}

func wasapiSetMediaName(client *wasapiObject, name string) {
	if name == "" {
		return
	}
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return
	}
	session, err := wasapiService(client, &wasapiSessionID)
	if err != nil {
		return
	}
	defer session.release()
	hr := session.call(5, uintptr(unsafe.Pointer(wide)), 0) // IAudioSessionControl::SetDisplayName
	if err := wasapiError("set mixer display name", hr); err != nil {
		slog.Debug("WASAPI session", "err", err)
	}
}

func (p *wasapiPlayback) run(s *wasapiStream) {
	var ticker *time.Ticker
	var tick <-chan time.Time
	var ringPos int64
	var volumeAt time.Time
	checkVolume := func() {
		if p.volume != nil && time.Since(volumeAt) >= 500*time.Millisecond {
			volumeAt = time.Now()
			s.volumeActive(!wasapiUnity(p.volume))
		}
	}
	stopTicker := func() {
		if ticker != nil {
			ticker.Stop()
			ticker, tick = nil, nil
		}
	}
	defer stopTicker()
	for {
		select {
		case <-tick:
			if err := p.fill(s); err != nil {
				stopTicker()
				s.markLost(err)
			} else {
				checkVolume()
			}
		case req := <-s.requests:
			var res wasapiResult
			switch req.op {
			case wasapiStart:
				if ticker == nil {
					s.mu.Lock()
					res.err = s.lost
					s.mu.Unlock()
					if res.err == nil && s.rb.ReadPos() > ringPos {
						// The producer flushed while stopped. Discard the
						// PCM staged before that discontinuity as well.
						res.err = wasapiError("reset render stream", p.client.call(12))
						if res.err == nil {
							p.written, p.lastDelay, p.pending = 0, 0, p.pending[:0]
						}
					}
					if res.err == nil {
						res.err = p.fill(s)
					}
					if res.err == nil {
						res.err = wasapiError("start render stream", p.client.call(10))
					}
					if res.err == nil {
						ticker = time.NewTicker(p.period)
						tick = ticker.C
						checkVolume()
					}
				}
			case wasapiStop, wasapiClose:
				stopTicker()
				res.err = wasapiError("stop render stream", p.client.call(11))
				ringPos = s.rb.ReadPos()
			case wasapiDelay:
				padding, err := p.padding()
				if err == nil {
					p.measure(padding)
				} else {
					s.markLost(err)
				}
				res.delay = p.lastDelay
			}
			req.reply <- res
			if req.op == wasapiClose {
				return
			}
		}
	}
}

func (p *wasapiPlayback) padding() (uint32, error) {
	hr := p.client.call(6, uintptr(unsafe.Pointer(&p.paddingFrames))) // GetCurrentPadding
	return min(p.paddingFrames, p.capacity), wasapiError("get render buffer padding", hr)
}

func (p *wasapiPlayback) measure(padding uint32) {
	played := p.written - int64(padding)
	first := 0
	for first < len(p.pending) && p.pending[first].end <= played {
		first++
	}
	if first > 0 {
		p.pending = p.pending[:copy(p.pending, p.pending[first:])]
	}
	var queued int64
	for _, packet := range p.pending {
		queued += packet.end - max(packet.start, played)
	}
	p.lastDelay = queued
}

func (p *wasapiPlayback) fill(s *wasapiStream) error {
	padding, err := p.padding()
	if err != nil {
		return err
	}
	p.measure(padding)
	frames := p.capacity - padding
	if frames == 0 {
		return nil
	}
	hr := p.render.call(3, uintptr(frames), uintptr(unsafe.Pointer(&p.buffer))) // IAudioRenderClient::GetBuffer
	if err := wasapiError("get render buffer", hr); err != nil {
		return err
	}
	channels := s.rb.Channels()
	dst := unsafe.Slice(p.buffer, int(frames)*channels*p.layout.encoding.Bytes())
	p.buffer = nil
	got := s.render.Render(dst, int(frames), true)
	if got == 0 && p.exclusive {
		// No mixer fills in for a starved exclusive stream, and the device
		// may play what is left in its buffer again.
		hr := p.render.call(4, uintptr(frames), 2) // AUDCLNT_BUFFERFLAGS_SILENT
		if err := wasapiError("submit silence", hr); err != nil {
			return err
		}
		p.written += int64(frames)
		return nil
	}
	if got == 0 {
		// With timer-driven buffering, a zero-frame release leaves the
		// device buffer untouched. Avoid queuing a buffer of silence.
		return wasapiError("release empty render buffer", p.render.call(4, 0, 0))
	}
	if p.layout.encoding == S32 && p.layout.validBits == 24 {
		// WAVEFORMATEXTENSIBLE requires valid bits left-aligned in the
		// container. Expanding backwards preserves the packed samples.
		for i := int(frames)*channels - 1; i >= 0; i-- {
			a, b, c := dst[3*i], dst[3*i+1], dst[3*i+2]
			dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = 0, a, b, c
		}
	}
	if err := wasapiError("submit render buffer", p.render.call(4, uintptr(frames), 0)); err != nil {
		return err
	}
	end := p.written + int64(got)
	if n := len(p.pending); n > 0 && p.pending[n-1].end == p.written {
		p.pending[n-1].end = end
	} else {
		p.pending = append(p.pending, wasapiPacket{p.written, end})
	}
	p.written += int64(frames)
	p.lastDelay += int64(got)
	return nil
}
