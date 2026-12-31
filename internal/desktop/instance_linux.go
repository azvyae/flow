package desktop

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

type activation struct{ raise func() }

// Raise asks the running instance to show its window.
func (a activation) Raise() *dbus.Error {
	a.raise()
	return nil
}

// SingleInstance claims the session bus name or asks the existing owner to show.
func SingleInstance(ctx context.Context, id string, raise func()) (bool, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false, nil, err
	}
	path := dbus.ObjectPath("/" + strings.ReplaceAll(id, ".", "/"))
	if err := conn.Export(activation{raise}, path, id); err != nil {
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
	err = conn.Object(id, path).CallWithContext(ctx, id+".Raise", 0).Err
	if err != nil {
		return false, nil, fmt.Errorf("raise existing instance: %w", err)
	}
	return false, nil, nil
}
