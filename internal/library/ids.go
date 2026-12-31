package library

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Errors that callers are expected to test with errors.Is.
var (
	// ErrNotFound is returned when an ID names nothing in the library.
	ErrNotFound = errors.New("library: not found")
	// ErrBadID is returned for an ID that is not a local ID of the right kind.
	ErrBadID = errors.New("library: malformed ID")
	// ErrClosed is returned by calls made after Close.
	ErrClosed = errors.New("library: closed")
	// ErrLocked is returned by Open when another Library, in this or another
	// process, already uses the data folder.
	ErrLocked = errors.New("library: data folder is in use by another instance")
)

const (
	trackPrefix    = "local:track:"
	albumPrefix    = "local:album:"
	artistPrefix   = "local:artist:"
	playlistPrefix = "local:playlist:"

	// SongsContext is the context ID of "all songs".
	SongsContext = "local:songs"
)

func trackID(n int64) string    { return trackPrefix + strconv.FormatInt(n, 10) }
func albumID(n int64) string    { return albumPrefix + strconv.FormatInt(n, 10) }
func artistID(n int64) string   { return artistPrefix + strconv.FormatInt(n, 10) }
func playlistID(n int64) string { return playlistPrefix + strconv.FormatInt(n, 10) }

// parseID returns the number in an ID with the given prefix.
func parseID(prefix, id string) (int64, error) {
	rest, ok := strings.CutPrefix(id, prefix)
	if !ok || rest == "" || len(rest) > 18 {
		return 0, fmt.Errorf("%w: %q", ErrBadID, id)
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%w: %q", ErrBadID, id)
	}
	return n, nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
