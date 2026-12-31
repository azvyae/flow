//go:build unix

package spotify

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// childGroup is the process group of one Soloist run. Soloist is started as
// the leader of its own group so that stopping it also stops anything it
// started, and nothing is left running after Swara.
type childGroup struct {
	pgid int
}

func newChildGroup() (*childGroup, error) { return &childGroup{}, nil }

// configure must be called before the command starts.
func (g *childGroup) configure(cmd *exec.Cmd) {
	attr := &syscall.SysProcAttr{Setpgid: true}
	setParentDeathSignal(attr)
	cmd.SysProcAttr = attr
}

// attach must be called right after the command started.
func (g *childGroup) attach(cmd *exec.Cmd) error {
	g.pgid = cmd.Process.Pid
	return nil
}

func (g *childGroup) signal(sig syscall.Signal) error {
	if g.pgid <= 0 {
		return nil
	}
	// A negative PID addresses the whole group.
	err := syscall.Kill(-g.pgid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil // already gone
	}
	return err
}

// interrupt asks the group to stop, the way a service manager would.
func (g *childGroup) interrupt() error { return g.signal(syscall.SIGTERM) }

// kill stops the whole group at once.
func (g *childGroup) kill() error { return g.signal(syscall.SIGKILL) }

func (g *childGroup) close() {}

// hideWindow is only needed on Windows.
func hideWindow(*exec.Cmd) {}

func isExecutableFile(fi os.FileInfo, _ string) bool {
	return fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}
