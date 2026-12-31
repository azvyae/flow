package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

var allowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")

// SingleInstance uses a per-user Windows mutex and an authenticated local
// activation socket. The endpoint lives in the user's config directory.
func SingleInstance(ctx context.Context, id string, launch Launch, open func(Launch)) (bool, func(), error) {
	account, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, nil, err
	}
	name, err := windows.UTF16PtrFromString(`Global\` + id + "." + account.User.Sid.String())
	if err != nil {
		return false, nil, err
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return false, nil, err
	}
	path := filepath.Join(config, "."+id+".instance")
	return retryActivation(ctx, func() (bool, func(), error) {
		handle, err := windows.CreateMutex(nil, false, name)
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			windows.CloseHandle(handle)
			content, err := os.ReadFile(path)
			if err != nil {
				return false, nil, err
			}
			address, token, ok := strings.Cut(string(content), "\n")
			if !ok || !strings.HasPrefix(address, "127.0.0.1:") || len(token) != 32 {
				return false, nil, errors.New("invalid activation endpoint")
			}
			// Windows only lets the process the user just started pass on the
			// right to take the foreground.
			allowSetForegroundWindow.Call(^uintptr(0))
			return false, nil, activate(ctx, "tcp4", address, token, launch)
		}
		if err != nil {
			return false, nil, err
		}
		if err := os.MkdirAll(config, 0o700); err != nil {
			windows.CloseHandle(handle)
			return false, nil, err
		}
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			windows.CloseHandle(handle)
			return false, nil, err
		}
		var secret [16]byte
		rand.Read(secret[:])
		token := hex.EncodeToString(secret[:])
		if err := os.WriteFile(path, []byte(listener.Addr().String()+"\n"+token), 0o600); err != nil {
			listener.Close()
			windows.CloseHandle(handle)
			return false, nil, err
		}
		stop := serveActivation(listener, token, open)
		return true, func() {
			stop()
			os.Remove(path)
			windows.CloseHandle(handle)
		}, nil
	})
}
