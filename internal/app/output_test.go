package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/azvyae/swara/internal/bluetooth"
	"github.com/azvyae/swara/internal/core"
)

type testBluetoothOutput struct {
	info    core.BluetoothInfo
	changes chan struct{}
	closed  chan struct{}
}

func (b *testBluetoothOutput) Info(context.Context, string) (*core.BluetoothInfo, error) {
	info := b.info
	return &info, nil
}

func (b *testBluetoothOutput) SetCodec(_ context.Context, _ string, codec string) error {
	if codec != "ldac" {
		return bluetooth.ErrCodecUnavailable
	}
	b.info.Codec, b.info.CodecLabel = codec, "LDAC"
	b.info.CanSetLdacQuality = true
	b.info.LdacQuality = "auto"
	return nil
}

func (b *testBluetoothOutput) SetLdacQuality(_ context.Context, _ string, quality string) error {
	if !b.info.CanSetLdacQuality {
		return bluetooth.ErrLdacNotActive
	}
	b.info.LdacQuality = quality
	return nil
}

func (b *testBluetoothOutput) Watch(context.Context) (<-chan struct{}, error) {
	return b.changes, nil
}

func (b *testBluetoothOutput) Close() error {
	close(b.closed)
	return nil
}

func TestOutputSelectionAndBluetooth(t *testing.T) {
	initial := core.Settings{Appearance: "light", ResumeOnStart: true}
	path := filepath.Join(t.TempDir(), "settings.json")
	settings := NewSettingsService(path, initial, nil, nil, nil)
	var events [][]core.OutputDevice
	out := &OutputService{
		ctx: context.Background(), settings: settings, bt: &testBluetoothOutput{},
		list: func(context.Context) ([]core.OutputDevice, error) {
			return []core.OutputDevice{{ID: "speakers", Kind: "builtin"}, {ID: "headset", Kind: "bluetooth"}}, nil
		},
		emit: func(name string, value any) {
			if name != core.EventOutputChanged {
				t.Errorf("unexpected event %q", name)
			}
			events = append(events, value.([]core.OutputDevice))
		},
	}
	if err := out.SetDevice("missing"); err == nil {
		t.Fatal("expected missing device to be rejected")
	}
	if err := out.SetDevice("headset"); err != nil {
		t.Fatal(err)
	}
	expected := initial
	expected.OutputDeviceID = "headset"
	if got, err := LoadSettings(path); err != nil || got != expected {
		t.Errorf("persisted selection = %+v, %v", got, err)
	}

	if err := out.SetBluetoothCodec("headset", "missing"); !errors.Is(err, bluetooth.ErrCodecUnavailable) {
		t.Errorf("unsupported codec = %v", err)
	}
	if err := out.SetLdacQuality("headset", "hq"); !errors.Is(err, bluetooth.ErrLdacNotActive) {
		t.Errorf("inactive LDAC = %v", err)
	}
	if err := out.SetBluetoothCodec("headset", "ldac"); err != nil {
		t.Fatal(err)
	}
	if err := out.SetLdacQuality("headset", "hq"); err != nil {
		t.Fatal(err)
	}
	if err := out.SetDevice(""); err != nil {
		t.Fatal(err)
	}
	if got := settings.Get(); got != initial {
		t.Errorf("restored system default = %+v, want %+v", got, initial)
	}
	if len(events) != 4 {
		t.Fatalf("received %d output events, want 4", len(events))
	}
	if info := events[2][1].Bluetooth; info.Codec != "ldac" || info.LdacQuality != "hq" {
		t.Errorf("updated Bluetooth info = %+v", info)
	}
	if events[2][0].Bluetooth != nil {
		t.Error("speaker has Bluetooth details")
	}
}

func TestOutputWatcherRefreshesAndCloses(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	bt := &testBluetoothOutput{changes: make(chan struct{}, 1), closed: make(chan struct{})}
	notices := make(chan []core.OutputDevice, 1)
	audioChanges := make(chan []core.OutputDevice, 1)
	list := make(chan []core.OutputDevice, 1)
	s := &OutputService{
		ctx: ctx, bt: bt,
		list: func(ctx context.Context) ([]core.OutputDevice, error) {
			select {
			case devices := <-list:
				return devices, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		emit: func(_ string, value any) { notices <- value.([]core.OutputDevice) },
	}
	go s.watch(func(context.Context) (<-chan []core.OutputDevice, error) { return audioChanges, nil })

	list <- []core.OutputDevice{{ID: "headset", Kind: "bluetooth"}}
	audioChanges <- nil
	if devices := <-notices; len(devices) != 1 || devices[0].ID != "headset" {
		t.Errorf("connected devices = %+v", devices)
	}
	list <- []core.OutputDevice{}
	bt.changes <- struct{}{}
	if devices := <-notices; len(devices) != 0 {
		t.Errorf("disconnected devices = %+v", devices)
	}
	cancel()
	<-bt.closed
}
