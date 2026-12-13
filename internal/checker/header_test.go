package checker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestHeaderImport imports a C header beside the package as a package
// (SPEC §9): its constants, structs and functions are there by the
// header's name or an alias, a call is C's and needs unsafe, and a header
// that is nowhere is an error that says where it was looked for.
func TestHeaderImport(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	dir := t.TempDir()
	demo, err := os.ReadFile("../bind/testdata/demo.h")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.h"), demo, 0o644); err != nil {
		t.Fatal(err)
	}
	src := `import "ffi"
import "demo.h"
import d2 "demo.h"

fn main() {
    let p = demo.demo_point{ x: 1 as ffi.c_int, y: 2 as ffi.c_int, weight: 0.5 as ffi.c_double, tag: [0 as ffi.c_uchar, 0 as ffi.c_uchar, 0 as ffi.c_uchar, 0 as ffi.c_uchar] }
    println(f"{demo.DEMO_VERSION} {demo.DEMO_NAME} {d2.DEMO_OK} {p.x}")
    unsafe {
        let name = ffi.to_cstring("x")
        let ctx = demo.demo_open(name.ptr(), 0 as ffi.c_int)
        demo.demo_close(ctx)
    }
    discard demo.demo_open(nil, 0 as ffi.c_int)
}
`
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs := Check(Config{StdRoot: stdRoot}, path, []byte(src))
	want := map[int]string{
		13: "unsafe",
	}
	found := map[int]bool{}
	for _, e := range errs {
		if w, ok := want[e.Pos.Line]; !ok || !strings.Contains(e.Msg, w) {
			t.Errorf("unexpected %v", e)
		}
		found[e.Pos.Line] = true
	}
	for line, w := range want {
		if !found[line] {
			t.Errorf("line %d: no error about %q", line, w)
		}
	}
	missing := "import \"no_such_header_here.h\"\n\nfn main() {}\n"
	_, errs = Check(Config{StdRoot: stdRoot}, path, []byte(missing))
	if len(errs) != 1 || !strings.Contains(errs[0].Msg, `cannot import "no_such_header_here.h": no header no_such_header_here.h, beside the package or where clang looks`) {
		t.Errorf("a header that is nowhere: %v", errs)
	}
}

// TestIncludedHeader reads clang's -H output for the file an include
// led to, past what Xcode's clang reports before it.
func TestIncludedHeader(t *testing.T) {
	out := ". /SDK/MacOSX.sdk/SDKSettings.json\n. /opt/homebrew/include/SDL3/SDL.h\n.. /opt/homebrew/include/SDL3/SDL_stdinc.h\n"
	if got := includedHeader(out, "SDL3/SDL.h"); got != "/opt/homebrew/include/SDL3/SDL.h" {
		t.Errorf("got %q", got)
	}
	if got := includedHeader(". /usr/include/zlib.h\n", "zlib.h"); got != "/usr/include/zlib.h" {
		t.Errorf("got %q", got)
	}
	if got := includedHeader(". /SDK/SDKSettings.json\n", "zlib.h"); got != "" {
		t.Errorf("got %q for a file that is not the header", got)
	}
}
