package cgen

import (
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

const ptyWant = `password: Password: \r\ngot s3cret\r\n (status 0)
the child wrote raw\n: line mode false
the child panicked: true; line mode true
status 134
`

// TestPtyProgram builds testdata/pty.dx, which uses std/os/pty and
// std/os/term, with both backends. The program runs itself on
// pseudo-terminals: once to read a password, which must not be echoed,
// and once to enter raw mode and panic, after which the terminal must
// be back in the mode it was in. The settings are read by stty(1),
// which opens the terminal itself.
func TestPtyProgram(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("no pseudo-terminals of the POSIX kind on Windows")
	}
	if _, err := exec.LookPath("stty"); err != nil {
		t.Skip("no stty to read a terminal's settings with")
	}
	src, err := os.ReadFile("testdata/pty.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "pty.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	bins := map[string]string{"c": compileC(t, c, Links(info)...)}
	if _, err := exec.LookPath(clangPath()); err == nil {
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("the LLVM backend refuses the program: %v", err)
		}
		bins["llvm"] = compileLLVM(t, bc, ll)
	}
	for backend, bin := range bins {
		t.Run(backend, func(t *testing.T) {
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if string(out) != ptyWant {
				t.Errorf("got:\n%s\nwant:\n%s", out, ptyWant)
			}
		})
	}
}

// TestOpenTakesNoTerminal builds testdata/noctty.dx with both backends
// and runs it as the leader of a session of its own (setsid -w), once
// for each way std opens a path: os.open, os.open_with, os.create and
// os.append on a pseudo-terminal's slave, the master closed after. A
// leader with no controlling terminal takes the first terminal it opens
// without O_NOCTTY as its own, on Linux and Android, and the hangup at
// the master's close kills it: a test of std/os/pty did so in a batch
// that adb's shell had exec'd (#2244). Linux only: elsewhere an open
// never takes a controlling terminal.
func TestOpenTakesNoTerminal(t *testing.T) {
	needCC(t)
	if runtime.GOOS != "linux" {
		t.Skip("an open takes a controlling terminal on Linux alone")
	}
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid(1) to start a session with")
	}
	src, err := os.ReadFile("testdata/noctty.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "noctty.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	bins := map[string]string{"c": compileC(t, c, Links(info)...)}
	if _, err := exec.LookPath(clangPath()); err == nil {
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("the LLVM backend refuses the program: %v", err)
		}
		bins["llvm"] = compileLLVM(t, bc, ll)
	}
	for backend, bin := range bins {
		for _, how := range []string{"open", "open_with", "create", "append"} {
			t.Run(backend+"/"+how, func(t *testing.T) {
				out, err := exec.Command("setsid", "-w", bin, how).CombinedOutput()
				if want := how + ": the slave a terminal true\n" + how + ": alive after the master's close\n"; err != nil || string(out) != want {
					t.Errorf("%v\n%q, want %q", err, out, want)
				}
			})
		}
	}
}
