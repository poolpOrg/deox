//go:build !unix

package repl

// signalOf is "" off unix: on Windows a process ends by an exit code
// alone, and js and plan9 have no wait status to read a signal from.
func signalOf(err error) string { return "" }
