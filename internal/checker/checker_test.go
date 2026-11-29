package checker

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const stdRoot = "../../std"

func TestOK(t *testing.T) {
	files, _ := filepath.Glob("testdata/ok/*.dx")
	for _, ex := range []string{"wordcount.dx", "http.dx", "ffi.dx", "callbacks.dx", "lisp.dx", "errors.dx", "shapes.dx", "hello/hello.dx"} {
		files = append(files, filepath.Join("../../examples", ex))
	}
	if len(files) == 0 {
		t.Fatal("no test files")
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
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

var errorRe = regexp.MustCompile(`// ERROR "([^"]*)"`)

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
