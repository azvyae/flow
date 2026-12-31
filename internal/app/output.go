package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sync"

	"github.com/azvyae/swara/internal/audio"
	"github.com/azvyae/swara/internal/bluetooth"
	"github.com/azvyae/swara/internal/core"
)

type bluetoothOutput interface {
	Info(context.Context, string) (*core.BluetoothInfo, error)
	SetCodec(context.Context, string, string) error
	SetLdacQuality(context.Context, string, string) error
	Watch(context.Context) (<-chan struct{}, error)
	Close() error
}

// OutputService lists outputs and manages selection and Bluetooth codecs.
type OutputService struct {
	ctx      context.Context
	settings *SettingsService
	emit     func(string, any)
	list     func(context.Context) ([]core.OutputDevice, error)
	bt       bluetoothOutput

	publishMu sync.Mutex
	last      []core.OutputDevice
}

// NewOutputService starts watching output changes until ctx is cancelled.
// Device selection updates both playback engines through settings.
func NewOutputService(ctx context.Context, settings *SettingsService, _ *audio.Player, emit func(string, any)) *OutputService {
	s := &OutputService{ctx: ctx, settings: settings, emit: emit, list: audio.Devices}
	manager, err := bluetooth.New(bluetooth.Options{})
	if err != nil {
		slog.Warn("initialize Bluetooth output", "error", err)
	} else {
		s.bt = manager
	}
	go s.watch(audio.WatchDevices)
	return s
}

// Devices lists the system's audio outputs with Bluetooth details when known.
func (s *OutputService) Devices() ([]core.OutputDevice, error) {
	devices, err := s.list(s.ctx)
	if err != nil {
		return nil, plain(fmt.Errorf("list output devices: %w", err))
	}
	out := make([]core.OutputDevice, 0, len(devices))
	for _, device := range devices {
		if device.SampleRates == nil {
			device.SampleRates = []int{}
		}
		if device.Kind == "bluetooth" {
			device.Bluetooth = s.bluetoothInfo(device.ID)
		}
		out = append(out, device)
	}
	return out, nil
}

func (s *OutputService) bluetoothInfo(id string) *core.BluetoothInfo {
	if s.bt != nil {
		info, err := s.bt.Info(s.ctx, id)
		if err == nil && info != nil {
			return info
		}
		if err != nil && s.ctx.Err() == nil {
			slog.Debug("read Bluetooth output", "device", id, "error", err)
		}
	}
	return &core.BluetoothInfo{Available: []core.BluetoothCodec{}}
}

// SetDevice selects a connected output, or the system default for an empty ID.
func (s *OutputService) SetDevice(id string) error {
	if id != "" {
		devices, err := s.list(s.ctx)
		if err != nil {
			return fmt.Errorf("find output device: %w", err)
		}
		found := false
		for _, device := range devices {
			if device.ID == id {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("output device %q is unavailable", id)
		}
	}
	if err := s.settings.setOutputDevice(id); err != nil {
		return plain(err)
	}
	s.publish(true)
	return nil
}

// SetBluetoothCodec switches the device to a codec offered by the system.
func (s *OutputService) SetBluetoothCodec(deviceID, codecID string) error {
	if s.bt == nil {
		return bluetooth.ErrNotSupported
	}
	if err := s.bt.SetCodec(s.ctx, deviceID, codecID); err != nil {
		return fmt.Errorf("set Bluetooth codec: %w", err)
	}
	s.publish(true)
	return nil
}

// SetLdacQuality changes the LDAC quality of the current Bluetooth connection.
func (s *OutputService) SetLdacQuality(deviceID, quality string) error {
	if s.bt == nil {
		return bluetooth.ErrNotSupported
	}
	if err := s.bt.SetLdacQuality(s.ctx, deviceID, quality); err != nil {
		return fmt.Errorf("set LDAC quality: %w", err)
	}
	s.publish(true)
	return nil
}

func (s *OutputService) publish(force bool) {
	if s.emit == nil {
		return
	}
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	devices, err := s.Devices()
	if err != nil {
		if s.ctx.Err() == nil {
			slog.Warn("refresh audio outputs", "error", err)
		}
		return
	}
	if force || !reflect.DeepEqual(s.last, devices) {
		s.last = devices
		s.emit(core.EventOutputChanged, devices)
	}
}

func (s *OutputService) watch(watchAudio func(context.Context) (<-chan []core.OutputDevice, error)) {
	var codecChanges <-chan struct{}
	if s.bt != nil {
		defer func() {
			if err := s.bt.Close(); err != nil {
				slog.Warn("close Bluetooth output monitoring", "error", err)
			}
		}()
	}
	if s.emit == nil {
		<-s.ctx.Done()
		return
	}
	if s.bt != nil {
		var err error
		codecChanges, err = s.bt.Watch(s.ctx)
		if err != nil && !errors.Is(err, bluetooth.ErrNotSupported) {
			slog.Warn("watch Bluetooth output", "error", err)
		}
	}
	devices, err := watchAudio(s.ctx)
	if err != nil {
		slog.Warn("watch audio outputs", "error", err)
	}
	for devices != nil || codecChanges != nil {
		select {
		case <-s.ctx.Done():
			return
		case _, ok := <-devices:
			if !ok {
				devices = nil
				continue
			}
			s.publish(false)
		case _, ok := <-codecChanges:
			if !ok {
				codecChanges = nil
				continue
			}
			s.publish(false)
		}
	}
	// Setters and device queries still use the Bluetooth manager after a watch ends.
	<-s.ctx.Done()
}
