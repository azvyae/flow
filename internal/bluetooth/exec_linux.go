//go:build linux

package bluetooth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// runner starts PipeWire's tools. Tests replace it with a fake PipeWire.
type runner interface {
	// run executes a tool to the end and returns what it printed.
	run(ctx context.Context, path string, args ...string) (stdout, stderr []byte, err error)
	// start launches a long-running tool and returns its standard output.
	// The stream ends when the tool exits or ctx is done; Close stops the
	// tool and waits for it.
	start(ctx context.Context, path string, args ...string) (io.ReadCloser, error)
}

// execRunner runs the real tools: by absolute path, with an argument list,
// never through a shell.
type execRunner struct{}

func (execRunner) run(ctx context.Context, path string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func (execRunner) start(ctx context.Context, path string, args ...string) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, path, args...)
	// pw-dump leaves cleanly on SIGTERM; WaitDelay kills it if it does not.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	stderr := &tail{max: 512}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	return &process{ReadCloser: stdout, cmd: cmd, cancel: cancel, stderr: stderr}, nil
}

// process is the output of a running tool.
type process struct {
	io.ReadCloser
	cmd    *exec.Cmd
	cancel context.CancelFunc
	stderr *tail
	once   sync.Once
	err    error
}

// Close stops the tool and reports how it ended. Being stopped by Close (or
// by any signal) is not an error; exiting on its own with a failure is.
func (p *process) Close() error {
	p.once.Do(func() {
		p.cancel()
		err := p.cmd.Wait()
		switch {
		case err == nil, errors.Is(err, context.Canceled):
			err = nil
		case p.cmd.ProcessState != nil && !p.cmd.ProcessState.Exited():
			err = nil
		default:
			if msg := p.stderr.String(); msg != "" {
				err = fmt.Errorf("%w: %s", err, msg)
			}
		}
		p.err = err
	})
	return p.err
}

// tail keeps the first bytes of a stream, enough for one error message.
type tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if room := t.max - len(t.buf); room > 0 {
		t.buf = append(t.buf, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(bytes.TrimSpace(t.buf))
}
