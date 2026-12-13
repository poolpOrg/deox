package cgen

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// ioErrCopySrc fails a call on each path the C of ioErrCopy hands it
// and returns the path its io.Error names.
const ioErrCopySrc = `import "os"
import "os/process"

extern "c" fn copy_run() -> int

fn open_path(p: string) -> string {
    match os.open(p) {
        Ok(_)  => return ""
        Err(e) => return e.path
    }
}

fn start_path(p: string) -> string {
    match process.command(p, []).start() {
        Ok(_)  => return ""
        Err(e) => return e.path
    }
}

fn main() {
    // Each called once from deox, so that each is compiled.
    discard open_path("/nope/x")
    discard start_path("/nope/x")
    let mut r = 0
    unsafe { r = copy_run() }
    println(f"{r} wrong")
}
`

// ioErrCopy cuts a path from a command line that holds a password, as a
// slice of its buffer, and checks that the error of a call that failed
// on it names the path from a buffer of its own: a count of the line's
// would keep the password alive as long as the error (#1480).
const ioErrCopy = `
#include <string.h>
static int copy_wrong(dx_string line, dx_string got, dx_size n) {
	return got.buf == line.buf || got.len != n || memcmp(dx_str_data(got), dx_str_data(line), n) != 0;
}
dx_int copy_run(void) {
	const char *text = "/nope/no-such-program --password hunter2";
	dx_string line = dx_str_from(text, strlen(text));
	dx_size n = strlen("/nope/no-such-program");
	dx_string prog = (dx_string){ line.buf, 0, n };
	dx_int wrong = 0;
	wrong += copy_wrong(line, dxe_main_f_open_path(prog), n);
	wrong += copy_wrong(line, dxe_main_f_start_path(prog), n);
	return wrong;
}
`

// TestIoErrorPathCopied checks that an io.Error holds a copy of the
// path it names, for a file system call and for a program's start.
func TestIoErrorPathCopied(t *testing.T) {
	needCC(t)
	if runtime.GOOS != "linux" {
		t.Skip("the harness is linux's")
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: runtime.GOARCH}}, "ioerrcopy.dx", []byte(ioErrCopySrc))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	const header = "#include \"deox.h\"\n"
	if !strings.Contains(c, header) {
		t.Fatalf("the C does not include deox.h as %q", header)
	}
	c = strings.Replace(c, header, header+"#undef DX_STACK_CHECK\n#define DX_STACK_CHECK() ((void)0)\n", 1)
	bin := compileCWith(t, "cc", nil, c+ioErrCopy)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "0 wrong\n" {
		t.Fatalf("run: %v\n%s", err, out)
	}
}
