package repl

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// passPipes gives the host the pipe it reads its commands from and the
// one it answers on: a Windows process inherits no descriptor but its
// standard three, so the two are inherited handles, which the host
// finds in DEOX_REPL_IN and DEOX_REPL_OUT (runtime/deox_repl.c).
func passPipes(cmd *exec.Cmd, cmds, replies *os.File) error {
	var hs []syscall.Handle
	for _, f := range []*os.File{cmds, replies} {
		h := syscall.Handle(f.Fd())
		if err := syscall.SetHandleInformation(h, syscall.HANDLE_FLAG_INHERIT, syscall.HANDLE_FLAG_INHERIT); err != nil {
			return err
		}
		hs = append(hs, h)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.AdditionalInheritedHandles = hs
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(cmd.Env, fmt.Sprintf("DEOX_REPL_IN=%d", hs[0]), fmt.Sprintf("DEOX_REPL_OUT=%d", hs[1]))
	return nil
}

// interruptProcess ends the host: Windows has no signal to send it.
func interruptProcess(p *os.Process) { p.Kill() }

// signalOf is "" on Windows, where a process ends by an exit code alone.
func signalOf(err error) string { return "" }
