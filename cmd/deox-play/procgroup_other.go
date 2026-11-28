//go:build !unix

package main

import "os/exec"

// setProcessGroup does nothing where there are no process groups: the
// context then kills the compiler alone, and its children are on their
// own.
func setProcessGroup(cmd *exec.Cmd) {}
