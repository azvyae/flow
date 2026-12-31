package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const browserTimeout = time.Second

var errBrowserCancelled = errors.New("opening the browser was cancelled")

// OpenURL opens a validated web link with the desktop's default browser.
func OpenURL(ctx context.Context, parent Parent, address string) error {
	var token string
	if parent.activation != nil {
		tokenCtx, cancel := context.WithTimeout(ctx, browserTimeout)
		token = parent.activation.token(tokenCtx)
		cancel()
	}
	portalCtx, cancel := context.WithTimeout(ctx, browserTimeout)
	portalErr := portalOpenURI(portalCtx, parent.Portal, address, token)
	cancel()
	if portalErr == nil || errors.Is(portalErr, errBrowserCancelled) {
		return portalErr
	}
	var activationErr error
	if token != "" {
		activationErr = xdgOpen(ctx, address, token)
		if activationErr == nil {
			return nil
		}
	}
	if err := xdgOpen(ctx, address, ""); err != nil {
		return errors.Join(portalErr, activationErr, err)
	}
	return nil
}

func portalOpenURI(ctx context.Context, parent, address, token string) error {
	const openURI = "org.freedesktop.portal.OpenURI"
	const requestInterface = "org.freedesktop.portal.Request"

	connCtx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	stop := context.AfterFunc(ctx, disconnect)
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(connCtx))
	stop()
	if err != nil {
		return fmt.Errorf("connect to the browser portal: %w", err)
	}
	defer conn.Close()
	portal := conn.Object(portalName, portalPath)
	options := make(map[string]dbus.Variant)
	if token != "" {
		var version dbus.Variant
		if err := portal.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, openURI, "version").Store(&version); err != nil {
			return fmt.Errorf("read browser portal version: %w", err)
		}
		if v, _ := version.Value().(uint32); v < 4 {
			return errors.New("browser portal does not support activation tokens")
		}
		options["activation_token"] = dbus.MakeVariant(token)
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	handle := "flow_" + hex.EncodeToString(nonce[:])
	options["handle_token"] = dbus.MakeVariant(handle)
	sender := strings.ReplaceAll(strings.TrimPrefix(conn.Names()[0], ":"), ".", "_")
	expected := dbus.ObjectPath(string(portalPath) + "/request/" + sender + "/" + handle)

	signals := make(chan *dbus.Signal, 2)
	conn.Signal(signals)
	if err := conn.AddMatchSignalContext(ctx,
		dbus.WithMatchSender(portalName),
		dbus.WithMatchInterface(requestInterface),
		dbus.WithMatchMember("Response"),
		dbus.WithMatchPathNamespace(dbus.ObjectPath(string(portalPath)+"/request/"+sender)),
	); err != nil {
		return fmt.Errorf("subscribe to browser portal responses: %w", err)
	}
	var request dbus.ObjectPath
	if err := portal.CallWithContext(ctx, openURI+".OpenURI", 0, parent, address, options).Store(&request); err != nil {
		if ctx.Err() != nil {
			conn.Object(portalName, expected).Go(requestInterface+".Close", dbus.FlagNoReplyExpected, nil)
		}
		return fmt.Errorf("open link through the browser portal: %w", err)
	}
	for {
		select {
		case <-ctx.Done():
			conn.Object(portalName, request).Go(requestInterface+".Close", dbus.FlagNoReplyExpected, nil)
			return fmt.Errorf("wait for the browser portal: %w", ctx.Err())
		case signal, ok := <-signals:
			if !ok {
				return errors.New("the browser portal disconnected")
			}
			if signal.Path != request || signal.Name != requestInterface+".Response" {
				continue
			}
			var code uint32
			var results map[string]dbus.Variant
			if err := dbus.Store(signal.Body, &code, &results); err != nil {
				return fmt.Errorf("read the browser portal response: %w", err)
			}
			switch code {
			case 0:
				return nil
			case 1:
				return errBrowserCancelled
			default:
				return fmt.Errorf("the browser portal failed with response %d", code)
			}
		}
	}
}

func xdgOpen(ctx context.Context, address, token string) error {
	ctx, cancel := context.WithTimeout(ctx, browserTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "xdg-open", address)
	if token != "" {
		cmd.Env = append(cmd.Environ(), "XDG_ACTIVATION_TOKEN="+token)
	}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return fmt.Errorf("xdg-open: %w", err)
	}
	return nil
}
