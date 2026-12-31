package output

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"unsafe"

	"github.com/azvyae/swara/internal/core"
)

type wasapi struct {
	mu       sync.Mutex
	active   int // includes streams still opening
	closed   bool
	streams  map[*wasapiStream]struct{}
	watchers map[chan []core.OutputDevice]struct{}
	last     []core.OutputDevice
	changed  chan struct{}
	requests chan chan wasapiDevices
	stop     chan struct{}
	done     chan struct{}
}

type wasapiDevices struct {
	list []core.OutputDevice
	err  error
}

func newSystem() (Backend, error) {
	b := &wasapi{
		streams:  make(map[*wasapiStream]struct{}),
		watchers: make(map[chan []core.OutputDevice]struct{}),
		changed:  make(chan struct{}, 1),
		requests: make(chan chan wasapiDevices),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	ready := make(chan error, 1)
	go b.run(ready)
	if err := <-ready; err != nil {
		<-b.done
		return nil, err
	}
	return b, nil
}

func (b *wasapi) Name() string { return "wasapi" }

func (b *wasapi) Close() error {
	b.mu.Lock()
	if b.active != 0 {
		b.mu.Unlock()
		return fmt.Errorf("WASAPI: %d streams are still open", b.active)
	}
	if !b.closed {
		b.closed = true
		close(b.stop)
	}
	b.mu.Unlock()
	<-b.done
	return nil
}

func (b *wasapi) run(ready chan<- error) {
	defer close(b.done)
	uninit, err := wasapiApartment()
	if err != nil {
		ready <- fmt.Errorf("%w: %w", ErrNoAudioSystem, err)
		return
	}
	defer uninit()
	enum, err := wasapiNewEnumerator()
	if err != nil {
		ready <- err
		return
	}
	defer enum.release()
	listener := newWasapiNotification(b.changed)
	defer wasapiNotifyRelease(listener)
	hr := enum.call(6, uintptr(unsafe.Pointer(listener))) // RegisterEndpointNotificationCallback
	if err := wasapiError("register device notifications", hr); err != nil {
		ready <- err
		return
	}
	defer func() {
		hr := enum.call(7, uintptr(unsafe.Pointer(listener))) // UnregisterEndpointNotificationCallback
		if err := wasapiError("unregister device notifications", hr); err != nil {
			slog.Debug("WASAPI device notifications", "err", err)
		}
	}()
	b.last, err = wasapiEnumerate(enum)
	ready <- err
	if err != nil {
		return
	}
	for {
		select {
		case <-b.stop:
			return
		case <-b.changed:
			list, err := wasapiEnumerate(enum)
			if err != nil {
				slog.Debug("WASAPI refresh devices", "err", err)
				continue
			}
			b.publish(list)
		case response := <-b.requests:
			list, err := wasapiEnumerate(enum)
			response <- wasapiDevices{list: list, err: err}
		}
	}
}

func (b *wasapi) Devices(ctx context.Context) ([]core.OutputDevice, error) {
	response := make(chan wasapiDevices, 1)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.stop:
		return nil, ErrNoAudioSystem
	case b.requests <- response:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-response:
		return result.list, result.err
	}
}

func (b *wasapi) Watch(ctx context.Context) (<-chan []core.OutputDevice, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ch := make(chan []core.OutputDevice, 1)
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, ErrNoAudioSystem
	}
	b.watchers[ch] = struct{}{}
	b.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
		case <-b.stop:
		}
		b.mu.Lock()
		delete(b.watchers, ch)
		close(ch)
		b.mu.Unlock()
	}()
	return ch, nil
}

func wasapiSignal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (b *wasapi) publish(list []core.OutputDevice) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !reflect.DeepEqual(list, b.last) {
		b.last = list
		for ch := range b.watchers {
			select {
			case <-ch:
			default:
			}
			ch <- cloneWasapiDevices(list)
		}
	}
	for s := range b.streams {
		s.devicesChanged(list)
	}
}

func cloneWasapiDevices(list []core.OutputDevice) []core.OutputDevice {
	list = slices.Clone(list)
	for i := range list {
		list[i].SampleRates = slices.Clone(list[i].SampleRates)
	}
	return list
}

func wasapiEnumerate(enum *wasapiObject) ([]core.OutputDevice, error) {
	var defaultID string
	defaultDevice, err := wasapiEndpoint(enum, "")
	if err == nil {
		defaultID, err = wasapiEndpointID(defaultDevice)
		defaultDevice.release()
	}
	if err != nil && !errors.Is(err, ErrDeviceNotFound) {
		return nil, err
	}
	var devices *wasapiObject
	hr := enum.call(3, wasapiRender, wasapiActive, uintptr(unsafe.Pointer(&devices))) // EnumAudioEndpoints
	if err := wasapiError("enumerate render endpoints", hr); err != nil {
		return nil, err
	}
	defer devices.release()
	var count uint32
	if err := wasapiError("count render endpoints", devices.call(3, uintptr(unsafe.Pointer(&count)))); err != nil {
		return nil, err
	}
	list := make([]core.OutputDevice, 0, count)
	for i := uint32(0); i < count; i++ {
		var device *wasapiObject
		hr := devices.call(4, uintptr(i), uintptr(unsafe.Pointer(&device))) // IMMDeviceCollection::Item
		if err := wasapiError("read render endpoint", hr); err != nil {
			return nil, err
		}
		info, _, err := wasapiDescribe(device, defaultID)
		device.release()
		if err != nil {
			return nil, err
		}
		list = append(list, info)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Name == list[j].Name {
			return list[i].ID < list[j].ID
		}
		return list[i].Name < list[j].Name
	})
	return list, nil
}

func wasapiDescribe(device *wasapiObject, defaultID string) (core.OutputDevice, wasapiFormat, error) {
	id, err := wasapiEndpointID(device)
	if err != nil {
		return core.OutputDevice{}, wasapiFormat{}, err
	}
	info := core.OutputDevice{ID: id, Name: id, Kind: "unknown", IsDefault: id == defaultID, SampleRates: []int{}}
	var store *wasapiObject
	hr := device.call(4, 0, uintptr(unsafe.Pointer(&store))) // OpenPropertyStore, STGM_READ
	if int32(hr) < 0 {
		return info, wasapiFormat{}, nil
	}
	defer store.release()
	if name := wasapiPropertyString(store, &wasapiFriendlyName); name != "" {
		info.Name = name
	}
	info.Kind = wasapiKind(store)
	var v wasapiProperty
	if !wasapiGetProperty(store, &wasapiDeviceFormat, &v) {
		return info, wasapiFormat{}, nil
	}
	defer v.clear()
	var format wasapiFormat
	if v.kind == 65 && v.blob.data != nil { // VT_BLOB
		format = wasapiParseWave(unsafe.Slice((*byte)(v.blob.data), min(v.blob.size, 40)))
	}
	// The selected shared format does not describe the endpoint's maximum
	// bit depth or its supported sample rates.
	return info, format, nil
}

func wasapiKind(store *wasapiObject) string {
	enum := strings.ToUpper(wasapiPropertyString(store, &wasapiEnumerator))
	switch {
	case strings.HasPrefix(enum, "BTH"):
		return "bluetooth"
	case enum == "USB":
		return "usb"
	}
	var v wasapiProperty
	if wasapiGetProperty(store, &wasapiFormFactor, &v) {
		defer v.clear()
		if v.kind == 19 { // VT_UI4, EndpointFormFactor
			switch v.blob.size {
			case 3, 5: // Headphones, Headset
				return "headphones"
			case 9: // DigitalAudioDisplayDevice
				return "hdmi"
			}
		}
	}
	return "unknown"
}
