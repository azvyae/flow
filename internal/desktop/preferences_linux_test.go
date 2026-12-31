package desktop

import (
	"os"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestCursorEnvironment(t *testing.T) {
	for _, name := range []string{"XCURSOR_SIZE", "XCURSOR_THEME"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	setCursorEnvironment(nil)
	if got := os.Getenv("XCURSOR_SIZE"); got != "24" {
		t.Fatalf("fallback size = %q, want 24", got)
	}
	if err := os.Unsetenv("XCURSOR_SIZE"); err != nil {
		t.Fatal(err)
	}
	setCursorEnvironment(map[string]dbus.Variant{
		"cursor-size":  dbus.MakeVariant(int32(48)),
		"cursor-theme": dbus.MakeVariant("Adwaita"),
	})
	if got := os.Getenv("XCURSOR_SIZE"); got != "48" {
		t.Errorf("portal size = %q, want 48", got)
	}
	if got := os.Getenv("XCURSOR_THEME"); got != "Adwaita" {
		t.Errorf("portal theme = %q, want Adwaita", got)
	}
	setCursorEnvironment(nil)
	setCursorEnvironment(map[string]dbus.Variant{
		"cursor-size":  dbus.MakeVariant(int32(32)),
		"cursor-theme": dbus.MakeVariant("Yaru"),
	})
	if size, theme := os.Getenv("XCURSOR_SIZE"), os.Getenv("XCURSOR_THEME"); size != "48" || theme != "Adwaita" {
		t.Errorf("existing cursor environment changed to %q, %q", size, theme)
	}
}
