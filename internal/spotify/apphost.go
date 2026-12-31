package spotify

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// startDetached starts a program that outlives Flow.
func startDetached(args, env []string, attr *syscall.SysProcAttr) error {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env, cmd.SysProcAttr = env, attr
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("spotify: start the Spotify app: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
