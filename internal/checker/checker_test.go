package checker

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

const stdRoot = "../../std"

func TestOK(t *testing.T) {
	// In parallel (#2352): a Check shares no state (TestConcurrent), and it sets none.
	t.Parallel()
	files, _ := filepath.Glob("testdata/ok/*.dx")
	for _, ex := range []string{"wordcount.dx", "http.dx", "ffi.dx", "callbacks.dx", "lisp.dx", "errors.dx", "shapes.dx", "hello/hello.dx"} {
		files = append(files, filepath.Join("../../examples", ex))
	}
	if len(files) == 0 {
		t.Fatal("no test files")
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			if runtime.GOOS == "darwin" && filepath.Base(name) == "layout.dx" {
				t.Skip("@section is for ELF targets (TestSectionOnDarwin)")
			}
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			_, errs := Check(Config{StdRoot: stdRoot}, name, src)
			for _, e := range errs {
				t.Errorf("%v", e)
			}
		})
	}
}

// TestSectionOnDarwin checks testdata/ok/layout.dx for darwin and iOS,
// whose Mach-O objects have no ELF section names: each @section in it
// is refused there, and nothing else is (SPEC §9).
func TestSectionOnDarwin(t *testing.T) {
	const name = "testdata/ok/layout.dx"
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, tgt := range []target.Target{{OS: "darwin", Arch: "arm64"}, {OS: "darwin", Arch: "amd64"}, {OS: "ios", Arch: "arm64"}} {
		_, errs := Check(Config{StdRoot: stdRoot, Target: tgt}, name, src)
		var lines []int
		for _, e := range errs {
			if !strings.Contains(e.Msg, "@section is for ELF targets") {
				t.Errorf("%s: %v", tgt, e)
				continue
			}
			lines = append(lines, e.Pos.Line)
		}
		if len(lines) != 2 || lines[0] != 43 || lines[1] != 46 {
			t.Errorf("%s: @section refused at lines %v, want 43 and 46", tgt, lines)
		}
	}
}

var errorRe = regexp.MustCompile(`// ERROR "([^"]*)"`)

// TestPartialErrors runs the programs under testdata/partial as the
// editor checks a file, on past its syntax errors (Config.Partial):
// what parsed must be checked without a crash, and its errors are
// written as TestErrors' are.
func TestPartialErrors(t *testing.T) {
	files, _ := filepath.Glob("testdata/partial/*.dx")
	if len(files) == 0 {
		t.Fatal("no partial test files")
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			matchErrors(t, name, string(src), func() []*Error {
				_, errs := Check(Config{StdRoot: stdRoot, Partial: true}, name, src)
				return errs
			}())
		})
	}
}

// TestErrors runs every program under testdata/err. Each line that must
// produce an error carries a `// ERROR "substring"` comment; every error
// must be expected and every expectation must be met.
func TestErrors(t *testing.T) {
	files, _ := filepath.Glob("testdata/err/*.dx")
	if len(files) == 0 {
		t.Fatal("no error test files")
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			matchErrors(t, name, string(src), func() []*Error { _, errs := Check(Config{StdRoot: stdRoot}, name, src); return errs }())
		})
	}
}

// TestLibraryErrors runs every program under testdata/lib twice: checked
// as a library (Config.Library, -buildmode=c-archive or c-shared), its
// `// ERROR` comments are held as TestErrors holds them; checked as a
// program, it has no error at all. A library's header must spell an
// export's types; a program's exports are its own C's or assembly's,
// which read deox's types (#2391).
func TestLibraryErrors(t *testing.T) {
	files, _ := filepath.Glob("testdata/lib/*.dx")
	if len(files) == 0 {
		t.Fatal("no library test files")
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			matchErrors(t, name, string(src), func() []*Error {
				_, errs := Check(Config{StdRoot: stdRoot, Library: true}, name, src)
				return errs
			}())
			if _, errs := Check(Config{StdRoot: stdRoot}, name, src); len(errs) > 0 {
				t.Errorf("checked as a program: %v, want no error", errs)
			}
		})
	}
}

// matchErrors holds the errors of the file name, whose source is src, to
// its `// ERROR "substring"` comments: every error expected, and every
// expectation met. An error in another file is one too many.
func matchErrors(t *testing.T, name, src string, errs []*Error) {
	t.Helper()
	want := map[int][]string{}
	for i, line := range strings.Split(src, "\n") {
		for _, m := range errorRe.FindAllStringSubmatch(line, -1) {
			want[i+1] = append(want[i+1], m[1])
		}
	}
	got := map[int][]string{}
	for _, e := range errs {
		if e.File != name {
			t.Errorf("error in another file: %v", e)
			continue
		}
		got[e.Pos.Line] = append(got[e.Pos.Line], e.Msg)
	}
	for line, subs := range want {
		for _, sub := range subs {
			found := false
			for _, msg := range got[line] {
				if strings.Contains(msg, sub) {
					found = true
				}
			}
			if !found {
				t.Errorf("line %d: expected an error containing %q, got %v", line, sub, got[line])
			}
		}
	}
	for line, msgs := range got {
		for _, msg := range msgs {
			matched := false
			for _, sub := range want[line] {
				if strings.Contains(msg, sub) {
					matched = true
				}
			}
			if !matched {
				t.Errorf("line %d: unexpected error: %s", line, msg)
			}
		}
	}
}
