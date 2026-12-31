package checker

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/types"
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

// TestBoundHeaderFollowsIncludes: one process, as a REPL session or the
// language server is, checks a program that imports x.h twice, a header
// edited between, and the second check has the header's new binding
// (#2426): x.h's struct s holds a char[Y], y.h's Y 7741, then 7742, the
// same size, and the bound field's array type says which. Rows:
//   - own: x.h itself edited;
//   - included: y.h, which x.h includes, edited;
//   - kept: y.h edited with its size and time of last write kept, seen
//     by its change time alone;
//   - shadowing: y.h found along a pkg-config -I directory, and a y.h
//     put beside the package, which the compiler searches first.
//
// Before, a binding was kept by x.h's own path, size and time: every row
// but own gave 7741 again. The first check waits out the slack a file's
// change is not cached within (target.ChangedSince), so that its binding
// is kept, as it is in a session.
func TestBoundHeaderFollowsIncludes(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the pkg-config stand-in is a shell script")
	}
	// The shadowing row's pkg-config, which says -I inc: the process's
	// environment, set once for the rows.
	inc := t.TempDir()
	pc := filepath.Join(t.TempDir(), "pkg-config")
	if err := os.WriteFile(pc, []byte("#!/bin/sh\ncase \" $* \" in *--cflags*) printf '%s\\n' '-I"+inc+"' ;; *) printf '\\n' ;; esac\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PKG_CONFIG", pc)
	for _, row := range []string{"own", "included", "kept", "shadowing"} {
		t.Run(row, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pkg := filepath.Join(dir, "pkg")
			if err := os.MkdirAll(pkg, 0o755); err != nil {
				t.Fatal(err)
			}
			write := func(path, text string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			yh := filepath.Join(pkg, "y.h")
			include := `"y.h"`
			if row == "shadowing" {
				yh, include = filepath.Join(inc, "y.h"), "<y.h>"
			}
			xh := filepath.Join(pkg, "x.h")
			if row == "own" {
				write(xh, "#define V 7741\nstruct s { char a[V]; };\n")
			} else {
				write(xh, "#include "+include+"\n#define V Y\nstruct s { char a[Y]; };\n")
				write(yh, "#define Y 7741\n")
			}
			src := "import \"x.h\"\n\nfn main() {\n    println(f\"{x.V}\")\n}\n"
			if row == "shadowing" {
				src = "import \"x.h\"\n\nlink \"pkg-config:deoxpc\"\n\nfn main() {\n    println(f\"{x.V}\")\n}\n"
			}
			path := filepath.Join(pkg, "main.dx")
			write(path, src)
			// The length of struct s's field a, as the binding has it.
			value := func(info *Info) []int64 {
				for _, p := range info.Packages {
					if p.Path != "x.h" {
						continue
					}
					tn, _ := p.Scope.LookupLocal("s").(*types.TypeName)
					if tn == nil {
						return nil
					}
					st, _ := types.Underlying(tn.Type).(*types.Struct)
					if st == nil || len(st.Fields) == 0 {
						return nil
					}
					if a, ok := st.Fields[0].Type.(*types.Array); ok {
						return []int64{a.Len}
					}
				}
				return nil
			}
			check := func() *Info {
				t.Helper()
				info, errs := Check(Config{StdRoot: stdRoot}, path, []byte(src))
				if len(errs) > 0 {
					t.Fatalf("check: %v", errs[0])
				}
				return info
			}
			time.Sleep(2100 * time.Millisecond)
			first := check()
			if got := value(first); len(got) == 0 || got[0] != 7741 {
				t.Fatalf("the first check's s.a: %v, want 7741", got)
			}
			if !first.HeadersCurrent() {
				t.Fatalf("the first check's headers are not current, with nothing edited")
			}
			switch row {
			case "own":
				write(xh, "#define V 7742\nstruct s { char a[V]; };\n")
			case "included":
				write(yh, "#define Y 7742\n")
			case "kept":
				st, err := os.Stat(yh)
				if err != nil {
					t.Fatal(err)
				}
				write(yh, "#define Y 7742\n")
				if err := os.Chtimes(yh, st.ModTime(), st.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "shadowing":
				write(filepath.Join(pkg, "y.h"), "#define Y 7742\n")
			}
			if first.HeadersCurrent() {
				t.Errorf("after the edit, the first check's headers are still current: a language server would keep it")
			}
			if got := value(check()); len(got) == 0 || got[0] != 7742 {
				t.Errorf("after the edit, s.a is %v, want 7742: the binding of the header before it was kept", got)
			}
		})
	}
}
