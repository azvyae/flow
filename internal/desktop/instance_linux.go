package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

type activation struct{ open func(Launch) }

// Raise asks the running instance to show its window.
func (a activation) Raise() *dbus.Error {
	a.open(Launch{})
	return nil
}

// Open shows the window and plays files. Paths are bytes because a Linux file
// name need not be valid UTF-8, which D-Bus strings must be.
func (a activation) Open(files [][]byte, token string) *dbus.Error {
	launch := Launch{Token: token}
	for _, file := range files[:min(len(files), maxLaunchFiles+1)] {
		launch.Files = append(launch.Files, string(file))
	}
	if !launch.valid() {
		return dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"invalid files or token"})
	}
	a.open(launch)
	return nil
}

// SingleInstance claims the session bus name or hands launch to the existing owner.
// open runs on another goroutine for each later start.
func SingleInstance(ctx context.Context, id string, launch Launch, open func(Launch)) (bool, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false, nil, err
	}
	path := dbus.ObjectPath("/" + strings.ReplaceAll(id, ".", "/"))
	if err := conn.Export(activation{open}, path, id); err != nil {
		conn.Close()
		return false, nil, err
	}
	var reply uint32
	if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.RequestName", 0, id, uint32(dbus.NameFlagDoNotQueue)).Store(&reply); err != nil {
		conn.Close()
		return false, nil, fmt.Errorf("claim %s: %w", id, err)
	}
	if dbus.RequestNameReply(reply) == dbus.RequestNameReplyPrimaryOwner {
		return true, func() { conn.Close() }, nil
	}
	defer conn.Close()
	files := make([][]byte, len(launch.Files))
	for i, file := range launch.Files {
		files[i] = []byte(file)
	}
	err = conn.Object(id, path).CallWithContext(ctx, id+".Open", 0, files, launch.Token).Err
	var refused dbus.Error
	if errors.As(err, &refused) && refused.Name == "org.freedesktop.DBus.Error.UnknownMethod" {
		// Flow was updated while an older version kept running.
		err = conn.Object(id, path).CallWithContext(ctx, id+".Raise", 0).Err
	}
	if err != nil {
		return false, nil, fmt.Errorf("reach the running instance: %w", err)
	}
	return false, nil, nil
}
