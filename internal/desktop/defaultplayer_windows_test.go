package desktop

import (
	"os"
	"strings"
	"testing"
)

func TestInstallerRegistersThePlayerExtensions(t *testing.T) {
	script, err := os.ReadFile("../../build/windows/nsis/project.nsi")
	if err != nil {
		t.Fatal(err)
	}
	for _, extension := range playerExtensions {
		if !strings.Contains(string(script), `!insertmacro ${ACTION} "`+extension[1:]+`"`) {
			t.Errorf("the installer does not register %s", extension)
		}
	}
	if n := strings.Count(string(script), "!insertmacro ${ACTION} "); n != len(playerExtensions) {
		t.Errorf("the installer registers %d types, want %d", n, len(playerExtensions))
	}
	if _, err := IsDefaultPlayer(); err != nil {
		t.Error(err)
	}
}
