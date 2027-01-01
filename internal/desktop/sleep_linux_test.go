package desktop

import (
	"bufio"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeLogin stands in for systemd-logind on a private bus. Each Inhibit call
// hands out one end of a pipe; the other end reports when Flow lets go.
type fakeLogin struct{ holds chan *os.File }

func (l *fakeLogin) Inhibit(what, _, _, mode string) (dbus.UnixFD, *dbus.Error) {
	if what != "sleep" || mode != "delay" {
		return 0, dbus.MakeFailedError(os.ErrInvalid)
	}
	r, w, err := os.Pipe()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	fd, err := syscall.Dup(int(w.Fd()))
	w.Close()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	l.holds <- r
	// godbus sends a copy; this one has to go for the pipe to end.
	time.AfterFunc(200*time.Millisecond, func() { syscall.Close(fd) })
	return dbus.UnixFD(fd), nil
}

func privateBus(t *testing.T) string {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon is not installed")
	}
	cmd := exec.Command(daemon, "--session", "--nofork", "--nopidfile", "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start dbus-daemon: %v", err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	address, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Skipf("dbus-daemon did not start: %v", err)
	}
	return strings.TrimSpace(address)
}

func TestWatchSleepHoldsSleepUntilFlowIsReady(t *testing.T) {
	address := privateBus(t)
	server, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	login := &fakeLogin{holds: make(chan *os.File, 4)}
	if err := server.Export(login, loginPath, loginInterface); err != nil {
		t.Fatal(err)
	}
	if _, err := server.RequestName(loginName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	client, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}

	asked, ready := make(chan struct{}), make(chan struct{})
	stop := watchSleep(context.Background(), client, slog.New(slog.DiscardHandler), func() {
		asked <- struct{}{}
		<-ready
	})
	next := func() *os.File {
		t.Helper()
		select {
		case r := <-login.holds:
			return r
		case <-time.After(10 * time.Second):
			t.Fatal("Flow did not ask logind to wait")
			return nil
		}
	}
	// released returns a channel that closes when nobody holds the pipe.
	released := func(r *os.File) <-chan struct{} {
		ch := make(chan struct{})
		go func() {
			defer close(ch)
			defer r.Close()
			r.Read(make([]byte, 1))
		}()
		return ch
	}
	wait := func(what string, ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for " + what)
		}
	}

	first := released(next())
	if err := server.Emit(loginPath, loginInterface+".PrepareForSleep", true); err != nil {
		t.Fatal(err)
	}
	wait("the call before sleep", asked)
	select {
	case <-first:
		t.Fatal("the computer could sleep before Flow was ready")
	case <-time.After(400 * time.Millisecond): // longer than the fake keeps its own copy
	}
	close(ready)
	wait("Flow to let the computer sleep", first)

	if err := server.Emit(loginPath, loginInterface+".PrepareForSleep", false); err != nil {
		t.Fatal(err)
	}
	second := released(next())
	stop()
	wait("the hold to end with the watch", second)
}
