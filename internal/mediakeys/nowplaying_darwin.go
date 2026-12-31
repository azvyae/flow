//go:build darwin && cgo

package mediakeys

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework MediaPlayer
#include <stdlib.h>
#include "nowplaying_darwin.h"
*/
import "C"

import (
	"errors"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/azvyae/swara/internal/core"
)

// macOS has one Now Playing centre per process, so there is one session at a
// time; activeEmit is where its commands go. The Objective-C handlers can
// still fire for a moment after Close, and then find nil here.
var activeEmit atomic.Pointer[func(Command)]

// New shows the player in macOS's Now Playing and listens to its remote
// commands (media keys, headset buttons, Control Centre). The application's
// main run loop must be running, which it is in a windowed application.
func New(opts Options) (Session, error) {
	return newSession(opts, false, func(emit func(Command)) (backend, error) {
		if !activeEmit.CompareAndSwap(nil, &emit) {
			return nil, errors.New("mediakeys: macOS allows one Now Playing session per application")
		}
		C.swaraNowPlayingStart()
		return &nowPlaying{opts: opts, emit: &emit}, nil
	})
}

type nowPlaying struct {
	opts Options
	emit *func(Command)
}

func flag(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

func (n *nowPlaying) apply(v *view) {
	file, remote := artwork(n.opts, v.artworkURL)
	strs := []*C.char{
		C.CString(v.title),
		C.CString(strings.Join(v.artists, ", ")),
		C.CString(v.album),
		C.CString(file),
		C.CString(remote),
	}
	defer func() {
		for _, s := range strs {
			C.free(unsafe.Pointer(s))
		}
	}()
	info := C.SwaraNowPlaying{
		hasTrack:    flag(v.hasTrack),
		status:      C.SwaraStopped,
		canNext:     flag(v.canNext),
		canPrevious: flag(v.canPrevious),
		canSeek:     flag(v.canSeek),
		duration:    C.double(float64(v.durationMs) / 1000),
		position:    C.double(float64(v.position(time.Now())) / 1000),
		title:       strs[0],
		artist:      strs[1],
		album:       strs[2],
		artworkFile: strs[3],
		artworkURL:  strs[4],
	}
	switch v.status {
	case core.StatusPlaying:
		info.status = C.SwaraPlaying
	case core.StatusPaused, core.StatusBuffering:
		info.status = C.SwaraPaused
	}
	C.swaraNowPlayingUpdate(&info)
}

func (n *nowPlaying) close() error {
	activeEmit.CompareAndSwap(n.emit, nil)
	C.swaraNowPlayingStop()
	return nil
}

// swaraMediaCommand is called by the Objective-C handlers, on the main thread.
//
//export swaraMediaCommand
func swaraMediaCommand(kind C.int, value C.double) {
	emit := activeEmit.Load()
	if emit == nil {
		return
	}
	switch kind {
	case C.SwaraCommandPlay:
		(*emit)(Command{Kind: CmdPlay})
	case C.SwaraCommandPause:
		(*emit)(Command{Kind: CmdPause})
	case C.SwaraCommandToggle:
		(*emit)(Command{Kind: CmdToggle})
	case C.SwaraCommandStop:
		(*emit)(Command{Kind: CmdStop})
	case C.SwaraCommandNext:
		(*emit)(Command{Kind: CmdNext})
	case C.SwaraCommandPrevious:
		(*emit)(Command{Kind: CmdPrevious})
	case C.SwaraCommandSeekTo:
		if value >= 0 {
			(*emit)(Command{Kind: CmdSeekTo, PositionMs: int64(float64(value) * 1000)})
		}
	}
}
