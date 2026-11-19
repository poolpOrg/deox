package cgen

import (
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

const ptyWant = `password: Password: \r\ngot s3cret\r\n (status 0)
the child wrote raw\n: line mode false
the child panicked: true; line mode true
status 134
`

// TestPtyProgram builds testdata/pty.aj, which uses std/pty and
// std/term, with both backends. The program runs itself on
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
	src, err := os.ReadFile("testdata/pty.aj")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "pty.aj", src)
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
