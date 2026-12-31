package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDesktopEntryDeclaresThePlayerTypes(t *testing.T) {
	entry, err := os.ReadFile("../../build/linux/dev.azvya.flow.desktop")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.ReadFile("../../build/linux/dev.azvya.flow.metainfo.xml.in")
	if err != nil {
		t.Fatal(err)
	}
	if want := "\nMimeType=" + strings.Join(playerTypes, ";") + ";\n"; !strings.Contains(string(entry), want) {
		t.Errorf("the desktop entry lacks %q", want)
	}
	if !strings.Contains(string(entry), "\nExec=flow %F\n") {
		t.Error("the desktop entry does not pass files")
	}
	for _, mime := range playerTypes {
		if !strings.Contains(string(info), "<mediatype>"+mime+"</mediatype>") {
			t.Errorf("the metainfo lacks %s", mime)
		}
	}
	for _, mime := range checkedTypes {
		if !slices.Contains(playerTypes, mime) {
			t.Errorf("%s is checked but never set", mime)
		}
	}
}

func TestDefaultPlayer(t *testing.T) {
	bin, data := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_DATA_DIRS", data)
	t.Setenv("STORE", t.TempDir())
	// One file per type stands for the user's associations.
	script := `#!/bin/sh
name() { echo "$1" | tr / _; }
if [ "$1" = query ]; then cat "$STORE/$(name "$3")" 2>/dev/null; exit 0; fi
entry=$2; shift 2
for type; do echo "$entry" > "$STORE/$(name "$type")"; done
`
	if err := os.WriteFile(filepath.Join(bin, "xdg-mime"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if ok, err := IsDefaultPlayer(); ok || err != nil {
		t.Fatalf("before: %v, %v", ok, err)
	}
	if err := MakeDefaultPlayer(); err == nil {
		t.Fatal("Flow became the default without a desktop entry")
	}
	if err := os.MkdirAll(filepath.Join(data, "applications"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "applications", desktopFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MakeDefaultPlayer(); err != nil {
		t.Fatal(err)
	}
	if ok, err := IsDefaultPlayer(); !ok || err != nil {
		t.Fatalf("after: %v, %v", ok, err)
	}
}
