//go:build !linux

package bluetooth

import (
	"context"
	"errors"
	"testing"
)

// Outside Linux the codec is unknown and nothing can be switched.
func TestUnsupportedSystem(t *testing.T) {
	m, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx := context.Background()
	info, err := m.Info(ctx, "any device")
	if err != nil || info == nil {
		t.Fatalf("Info = %+v, %v", info, err)
	}
	if info.Codec != "" || info.CanSwitch || info.CanSetLdacQuality || info.LdacQuality != "" || len(info.Available) != 0 {
		t.Errorf("info = %+v, want everything unknown", info)
	}
	if err := m.SetCodec(ctx, "any device", "ldac"); !errors.Is(err, ErrNotSupported) {
		t.Errorf("SetCodec = %v", err)
	}
	if err := m.SetLdacQuality(ctx, "any device", "hq"); !errors.Is(err, ErrNotSupported) {
		t.Errorf("SetLdacQuality = %v", err)
	}
	if _, err := m.Watch(ctx); !errors.Is(err, ErrNotSupported) {
		t.Errorf("Watch = %v", err)
	}
}
