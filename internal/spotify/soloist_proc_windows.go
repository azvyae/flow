//go:build windows

package spotify

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// childGroup is a job object holding one Soloist run. The job is set to
// kill its processes when its last handle closes, so Soloist and anything
// it started end with Swara even if Swara crashes.
type childGroup struct {
	job windows.Handle
}

func newChildGroup() (*childGroup, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("spotify: create job object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("spotify: configure job object: %w", err)
	}
	return &childGroup{job: job}, nil
}

// configure must be called before the command starts.
func (g *childGroup) configure(cmd *exec.Cmd) { hideWindow(cmd) }

// attach must be called right after the command started.
func (g *childGroup) attach(cmd *exec.Cmd) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return fmt.Errorf("spotify: open Soloist process: %w", err)
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(g.job, h); err != nil {
		return fmt.Errorf("spotify: put Soloist in its job object: %w", err)
	}
	return nil
}

// interrupt stops the job. Windows has no polite signal for a console
// program without a console, so this is the same as kill.
func (g *childGroup) interrupt() error { return g.kill() }

func (g *childGroup) kill() error {
	if g.job == 0 {
		return nil
	}
	return windows.TerminateJobObject(g.job, 1)
}

func (g *childGroup) close() {
	if g.job != 0 {
		_ = windows.CloseHandle(g.job)
		g.job = 0
	}
}

// hideWindow keeps Soloist, a console program, from opening a console
// window on the user's desktop.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}
}

func isExecutableFile(fi os.FileInfo, path string) bool {
	if !fi.Mode().IsRegular() {
		return false
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".com":
		return true
	}
	return false
}

// lockChildThread is only needed where a parent death signal is used.
func lockChildThread() (unlock func()) { return func() {} }
