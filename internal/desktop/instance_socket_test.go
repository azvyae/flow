//go:build darwin || windows

package desktop

import (
	"bytes"
	"context"
	"net"
	"slices"
	"testing"
)

func TestActivationCarriesFiles(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan Launch, 1)
	defer serveActivation(listener, "secret", func(l Launch) { got <- l })()
	root := t.TempDir()
	for _, files := range [][]string{nil, {root + "one.flac", root + "zwei ü.mp3"}} {
		if err := activate(context.Background(), "tcp4", listener.Addr().String(), "secret", Launch{Files: files}); err != nil {
			t.Fatal(err)
		}
		if l := <-got; !slices.Equal(l.Files, files) {
			t.Errorf("files = %q, want %q", l.Files, files)
		}
	}
	if err := activate(context.Background(), "tcp4", listener.Addr().String(), "wrong!", Launch{}); err == nil {
		t.Error("a wrong secret was accepted")
	}
}

func TestReadLaunchRefusesBadMessages(t *testing.T) {
	for _, message := range [][]byte{
		{}, {0, 0}, {0xff, 0xff, 0xff, 0xff}, {0, 0, 0, 5, 'a'}, encodeLaunch(Launch{Files: []string{"relative"}}),
	} {
		if l, err := readLaunch(bytes.NewReader(message)); err == nil {
			t.Errorf("%v gave %v", message, l)
		}
	}
}
