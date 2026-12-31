//go:build !(darwin || dragonfly || freebsd || netbsd || openbsd)

package library

// watchBudget is 0 where watches do not cost open files (Linux, Windows):
// the system's own limit decides, and add notices when it is reached.
const watchBudget = 0
