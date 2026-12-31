package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"

	"github.com/godbus/dbus/v5"
)

const (
	portalName = "org.freedesktop.portal.Desktop"
	portalPath = "/org/freedesktop/portal/desktop"
	response   = "org.freedesktop.portal.Request.Response"
)

// PickPath waits for the portal on the caller's worker goroutine.
func PickPath(ctx context.Context, parent Parent, folder bool) (string, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return "", fmt.Errorf("connect to the file chooser portal: %w", err)
	}
	defer conn.Close()

	// Subscribe before invoking OpenFile. Even a response sent before the
	// method reply is safe, including when an old portal chooses its own path.
	signals := make(chan *dbus.Signal, 4)
	conn.Signal(signals)
	if err := conn.AddMatchSignalContext(ctx,
		dbus.WithMatchSender(portalName),
		dbus.WithMatchInterface("org.freedesktop.portal.Request"),
		dbus.WithMatchMember("Response"),
	); err != nil {
		return "", fmt.Errorf("subscribe to the file chooser response: %w", err)
	}

	var nonce [16]byte
	rand.Read(nonce[:])
	options := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant("flow_" + hex.EncodeToString(nonce[:])),
		"directory":    dbus.MakeVariant(folder),
	}
	var request dbus.ObjectPath
	if err := conn.Object(portalName, portalPath).CallWithContext(ctx,
		"org.freedesktop.portal.FileChooser.OpenFile", 0, parent.Portal, pickerTitle(folder), options,
	).Store(&request); err != nil {
		return "", fmt.Errorf("open the file chooser: %w", err)
	}

	for {
		select {
		case <-ctx.Done():
			conn.Object(portalName, request).Go("org.freedesktop.portal.Request.Close", dbus.FlagNoReplyExpected, nil)
			return "", ctx.Err()
		case signal, ok := <-signals:
			if !ok {
				return "", errors.New("the file chooser disconnected")
			}
			if signal.Name != response || signal.Path != request {
				continue
			}
			return portalSelection(signal.Body)
		}
	}
}

func portalSelection(body []any) (string, error) {
	var code uint32
	var results map[string]dbus.Variant
	if err := dbus.Store(body, &code, &results); err != nil {
		return "", fmt.Errorf("read the file chooser response: %w", err)
	}
	switch code {
	case 1:
		return "", nil
	case 0:
		uris, _ := results["uris"].Value().([]string)
		if len(uris) != 1 {
			return "", fmt.Errorf("expected one selected path, got %d", len(uris))
		}
		uri, err := url.Parse(uris[0])
		if err != nil {
			return "", fmt.Errorf("parse selected path: %w", err)
		}
		if uri.Scheme != "file" || (uri.Host != "" && uri.Host != "localhost") || uri.Path == "" || uri.Path[0] != '/' {
			return "", errors.New("the file chooser returned a non-local path")
		}
		return uri.Path, nil
	default:
		return "", fmt.Errorf("the file chooser failed with response %d", code)
	}
}

// OpenURL opens a validated web link with the desktop's default browser.
func OpenURL(address string) error {
	return openWith(context.Background(), "xdg-open", address)
}
