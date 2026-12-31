package desktop

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// SingleInstance uses a user-owned Unix socket and lock. The lock releases
// automatically on a crash, so a new primary can remove a stale socket.
func SingleInstance(ctx context.Context, id string, launch Launch, open func(Launch)) (bool, func(), error) {
	// Darwin limits socket paths to 103 bytes. TMPDIR can be long.
	dir := filepath.Join("/tmp", id+"."+strconv.Itoa(os.Getuid()))
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return false, nil, err
	}
	var info unix.Stat_t
	if err := unix.Lstat(dir, &info); err != nil {
		return false, nil, err
	}
	if info.Mode&unix.S_IFMT != unix.S_IFDIR || info.Mode&0o777 != 0o700 || int(info.Uid) != os.Getuid() {
		return false, nil, errors.New("unsafe activation directory")
	}
	path := filepath.Join(dir, "raise.sock")
	const message = "raise"

	return retryActivation(ctx, func() (bool, func(), error) {
		lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return false, nil, err
		}
		if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			lock.Close()
			if errors.Is(err, unix.EWOULDBLOCK) {
				err = activate(ctx, "unix", path, message, launch)
			}
			return false, nil, err
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			lock.Close()
			return false, nil, err
		}
		listener, err := net.Listen("unix", path)
		if err != nil {
			lock.Close()
			return false, nil, err
		}
		stop := serveActivation(listener, message, open)
		return true, func() {
			stop()
			lock.Close()
		}, nil
	})
}
