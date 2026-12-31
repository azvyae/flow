// Package library is Swara's index of local music: the folders the user
// added, the tracks found in them, the albums and artists those tracks form,
// local playlists, search and cover artwork.
//
// The index is a SQLite database (pure Go driver, WAL mode) in the data
// folder the caller chooses. One goroutine writes at a time; any number may
// read, also while a scan runs. Audio properties come from a Prober the
// caller injects, so this package never decodes audio and does not depend on
// the audio engine. Tags are read by the tags subpackage.
//
// Identifiers are "local:track:<n>", "local:album:<n>", "local:artist:<n>"
// and "local:playlist:<n>". They stay the same across rescans, also when a
// file is retagged, renamed or moved inside the library.
package library
