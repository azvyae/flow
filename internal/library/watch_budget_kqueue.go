//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package library

// watchBudget caps the open files spent on watching. On these systems a
// watch holds one open file per folder and one per file in it, and a
// process may have about ten thousand open files in total (macOS). Using
// them all would leave none for the database and the player, so watching
// stops at this many and WatchState reports Limited.
const watchBudget = 4096
