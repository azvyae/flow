//go:build !unix && !windows

package spotify

import (
	"errors"
	"os"
	"os/exec"
)

// errProcUnsupported is returned where Swara cannot supervise a child
// process group.
var errProcUnsupported = errors.New("spotify: running Soloist is not supported on this system")

type childGroup struct{}

func newChildGroup() (*childGroup, error)       { return nil, errProcUnsupported }
func (g *childGroup) configure(*exec.Cmd)       {}
func (g *childGroup) attach(*exec.Cmd) error    { return errProcUnsupported }
func (g *childGroup) interrupt() error          { return errProcUnsupported }
func (g *childGroup) kill() error               { return errProcUnsupported }
func (g *childGroup) close()                    {}
func hideWindow(*exec.Cmd)                      {}
func isExecutableFile(os.FileInfo, string) bool { return false }
func lockChildThread() (unlock func())          { return func() {} }
