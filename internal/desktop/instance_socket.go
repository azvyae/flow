//go:build darwin || windows

package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"time"
)

const activationTimeout = 5 * time.Second

func serveActivation(listener net.Listener, message string, open func(Launch)) func() {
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
				if launch, err := readLaunch(conn); err == nil {
					open(launch)
					conn.Write([]byte{1})
				}
			}
			conn.Close()
		}
	}()
	return func() {
		listener.Close()
		<-done
	}
}

// encodeLaunch writes the length of the file list and the list, separated by NUL.
func encodeLaunch(launch Launch) []byte {
	list := strings.Join(launch.Files, "\x00")
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(list))), list...)
}

func readLaunch(r io.Reader) (Launch, error) {
	var size uint32
	if err := binary.Read(r, binary.BigEndian, &size); err != nil {
		return Launch{}, err
	}
	if size > maxLaunchBytes {
		return Launch{}, errors.New("launch message is too long")
	}
	list := make([]byte, size)
	if _, err := io.ReadFull(r, list); err != nil {
		return Launch{}, err
	}
	var launch Launch
	if size > 0 {
		launch.Files = strings.Split(string(list), "\x00")
	}
	if !launch.valid() {
		return Launch{}, errors.New("launch message is invalid")
	}
	return launch, nil
}

func activate(ctx context.Context, network, address, message string, launch Launch) error {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, network, address)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write(append([]byte(message), encodeLaunch(launch)...)); err != nil {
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
