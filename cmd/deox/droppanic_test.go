package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDropPanicOnce runs testdata/droppanic under AddressSanitizer on
// both backends: a value whose drop panics is dropped once (#2080). A
// local's drop flag is cleared before its drop is called, so the
// frame's unwind does not call it again; a drop method's receiver is a
// local of that method's frame whose unwind drops its fields, so a
// value whose own drop body panics still has its fields dropped (SPEC
// §11.14). Before, every local whose scope end, return or ? began a
// drop that panicked was dropped again, a heap use after free.
func TestDropPanicOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs("testdata/droppanic/droppanic.dx")
	if err != nil {
		t.Fatal(err)
	}
	// What each run says, in order: the lines of drops, scope ends and
	// the panic, the rest left out.
	want := map[string][]string{
		"plain":    {"plain ends", "drop P true", "panic: a drop panics"},
		"field":    {"field ends", "drop P true", "panic: a drop panics"},
		"loop":     {"loop 0", "drop P false", "loop 1", "drop P true", "panic: a drop panics"},
		"moved":    {"moved ends", "drop P true", "panic: a drop panics"},
		"early":    {"drop P true", "panic: a drop panics"},
		"question": {"drop P true", "panic: a drop panics"},
		"chain":    {"drop Item false", "drop Item false", "drop Item false", "drop Item false", "drop Item false", "drop Item true", "panic: an item's drop panics"},
		// The value's own drop body panics: its fields drop, once.
		"stage1": {"stage1 ends", "drop S1", "panic: S1's drop panics", "drop G g1", "drop G g2"},
		// A field's drop panics: the value is touched no more, and the
		// field after it is not dropped.
		"stage2": {"stage2 ends", "drop G before", "drop Boom", "panic: a field's drop panics"},
	}
	keep := regexp.MustCompile(`^(drop |panic: |loop |[a-z0-9]+ ends$)`)
	dir := t.TempDir()
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			bin := filepath.Join(dir, "droppanic-"+backend)
			build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
			build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address,undefined -g")
			if out, err := build.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize") {
					t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
				}
				t.Fatalf("build: %v\n%s", err, out)
			}
			for shape, lines := range want {
				out, err := exec.Command(bin, shape).CombinedOutput()
				text := string(out)
				if err == nil {
					t.Errorf("%s: the program did not fail on its panic:\n%s", shape, text)
					continue
				}
				if strings.Contains(text, "Sanitizer") || strings.Contains(text, "runtime error:") {
					t.Errorf("%s: a value was dropped again:\n%s", shape, text)
					continue
				}
				var got []string
				for _, l := range strings.Split(text, "\n") {
					if keep.MatchString(l) {
						got = append(got, l)
					}
				}
				if strings.Join(got, "\n") != strings.Join(lines, "\n") {
					t.Errorf("%s:\n%s\nwant\n%s\n(the whole output:\n%s)", shape, strings.Join(got, "\n"), strings.Join(lines, "\n"), text)
				}
			}
		})
	}
}
