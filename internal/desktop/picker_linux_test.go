package desktop

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestPortalSelection(t *testing.T) {
	tests := []struct {
		name string
		code uint32
		uris []string
		want string
		bad  bool
	}{
		{name: "path with spaces", uris: []string{"file:///media/Music%20Library"}, want: "/media/Music Library"},
		{name: "cancel", code: 1},
		{name: "backend error", code: 2, bad: true},
		{name: "remote file", uris: []string{"file://other/media"}, bad: true},
		{name: "multiple files", uris: []string{"file:///a", "file:///b"}, bad: true},
		{name: "empty result", bad: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := portalSelection([]any{test.code, map[string]dbus.Variant{"uris": dbus.MakeVariant(test.uris)}})
			if got != test.want || (err != nil) != test.bad {
				t.Errorf("portalSelection = %q, %v, want %q (error %v)", got, err, test.want, test.bad)
			}
		})
	}
}
