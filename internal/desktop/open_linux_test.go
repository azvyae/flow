package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestXDGOpenReturnsCommandExitStatus(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	script := "#!/bin/sh\n[ \"$XDG_ACTIVATION_TOKEN\" = \"flow-test\" ] || exit 2\nexit 7\n"
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	err := xdgOpen(context.Background(), "https://example.com/", "flow-test")
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 7 {
		t.Fatalf("xdg-open error = %v, want exit status 7", err)
	}
}
