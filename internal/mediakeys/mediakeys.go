// Package mediakeys connects Swara to the operating system's media controls
// and "now playing" display: MPRIS on Linux, the System Media Transport
// Controls on Windows, and the Now Playing centre on macOS.
//
// The player tells the system what is playing with Session.Update and reads
// what the system asks for (media keys, headset buttons, the lock screen,
// desktop widgets) from Session.Commands.
//
// What each system can ask for:
//
//   - Linux (MPRIS): every command.
//   - Windows: play, pause, stop, next, previous and seek-to.
//   - macOS: play, pause, toggle, stop, next, previous and seek-to.
//
// The session never runs a timer: it does something only when the player
// reports a change or the system sends a command.
package mediakeys

import (
	"log/slog"
	"sync"

	"github.com/azvyae/swara/internal/core"
)

// CommandKind says what the system asked the player to do.
type CommandKind string

const (
	CmdPlay       CommandKind = "play"
	CmdPause      CommandKind = "pause"
	CmdToggle     CommandKind = "toggle"      // play if paused, pause if playing
	CmdStop       CommandKind = "stop"        //
	CmdNext       CommandKind = "next"        //
	CmdPrevious   CommandKind = "previous"    //
	CmdSeekTo     CommandKind = "seek-to"     // PositionMs
	CmdSeekBy     CommandKind = "seek-by"     // OffsetMs
	CmdSetVolume  CommandKind = "set-volume"  // Volume
	CmdSetShuffle CommandKind = "set-shuffle" // Shuffle
	CmdSetRepeat  CommandKind = "set-repeat"  // Repeat
	CmdRaise      CommandKind = "raise"       // bring the window to the front
	CmdQuit       CommandKind = "quit"        //
)

// Command is one request from the system. Only the field that belongs to the
// Kind is set.
type Command struct {
	Kind       CommandKind
	PositionMs int64           // CmdSeekTo: position in the current track
	OffsetMs   int64           // CmdSeekBy: forward (positive) or back (negative)
	Volume     float64         // CmdSetVolume: 0..1
	Shuffle    bool            // CmdSetShuffle
	Repeat     core.RepeatMode // CmdSetRepeat
}

// Options configures a Session.
type Options struct {
	// AppName is the name the system shows for the player ("Swara").
	AppName string
	// DesktopEntry is the name of the application's .desktop file without
	// the extension. Linux desktops use it to find the icon and to start
	// the application. Linux only.
	DesktopEntry string
	// WindowHandle is the HWND of the main window. Windows ties its media
	// controls to a window, so it is required there. Windows only.
	WindowHandle uintptr
	// ArtworkPath turns a track's ArtworkURL into the path of an image file
	// on disk, or "" when there is none. The system reads the picture from
	// that file. Without it (or for ""), an http(s) ArtworkURL is handed to
	// the system as it is and anything else is shown without a picture.
	// It is called from the session's own goroutine, never from Update.
	ArtworkPath func(url string) string
	// Logger receives diagnostics. Nil means slog.Default().
	Logger *slog.Logger
}

// Session is the player's presence in the system's media controls.
type Session interface {
	// Update tells the system what is playing. It is cheap, never blocks,
	// may be called from any goroutine, and does nothing when the state has
	// not changed in a way the system can show. The position is sent as
	// (PositionMs, PositionAt); the system extrapolates, so there is no
	// need to call Update while a track simply plays on.
	Update(state core.PlaybackState)
	// Commands delivers what the system asks for. Read it for as long as
	// the session lives: at most 32 commands wait, further ones are dropped.
	// The channel is closed by Close.
	Commands() <-chan Command
	// Close removes the player from the system's media controls and stops
	// every goroutine of the session.
	Close() error
}

// Noop returns a session that shows nothing and never sends a command. Use
// it when New fails, so the rest of the player needs no special case.
func Noop() Session {
	return &noop{commands: make(chan Command)}
}

type noop struct {
	once     sync.Once
	commands chan Command
}

func (*noop) Update(core.PlaybackState)  {}
func (n *noop) Commands() <-chan Command { return n.commands }
func (n *noop) Close() error {
	n.once.Do(func() { close(n.commands) })
	return nil
}
