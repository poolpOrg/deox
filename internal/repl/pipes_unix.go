//go:build !windows

package repl

import (
	"os"
	"os/exec"
)

// passPipes gives the host the pipe it reads its commands from and the
// one it answers on, as descriptors 3 and 4.
func passPipes(cmd *exec.Cmd, cmds, replies *os.File) error {
	cmd.ExtraFiles = []*os.File{cmds, replies}
	return nil
}

// interruptProcess interrupts the host, which ends it.
func interruptProcess(p *os.Process) { p.Signal(os.Interrupt) }
