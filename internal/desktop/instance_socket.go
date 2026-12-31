//go:build darwin || windows

package desktop

import (
	"context"
	"errors"
	"io"
	"net"
	"time"
)

const activationTimeout = 5 * time.Second

func serveActivation(listener net.Listener, message string, raise func()) func() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.SetDeadline(time.Now().Add(time.Second))
			got := make([]byte, len(message))
			if _, err := io.ReadFull(conn, got); err == nil && string(got) == message {
				raise()
				conn.Write([]byte{1})
			}
			conn.Close()
		}
	}()
	return func() {
		listener.Close()
		<-done
	}
}

func activate(ctx context.Context, network, address, message string) error {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, network, address)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := io.WriteString(conn, message); err != nil {
		return err
	}
	var ack [1]byte
	if _, err := io.ReadFull(conn, ack[:]); err != nil {
		return err
	}
	if ack[0] != 1 {
		return errors.New("invalid activation reply")
	}
	return nil
}

func retryActivation(ctx context.Context, try func() (bool, func(), error)) (bool, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, activationTimeout)
	defer cancel()
	for {
		primary, release, err := try()
		if err == nil {
			return primary, release, nil
		}
		select {
		case <-ctx.Done():
			return false, nil, errors.Join(ctx.Err(), err)
		case <-time.After(30 * time.Millisecond):
		}
	}
}
