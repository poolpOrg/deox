package cgen

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// allocCall is a call of an allocator that may return NULL: the C
// library's names, which the runtime's macros make dx_malloc and the
// rest, those by name, or Windows text's DX_WT_ALLOC. dx_xmalloc, dx_xcalloc and dx_xrealloc panic
// instead, and are not it.
var allocCall = regexp.MustCompile(`(?:^|[^\w])(?:dx_)?(malloc|calloc|realloc|DX_WT_ALLOC)\s*\(`)

// allocTarget is what such a call's result is assigned to.
var allocTarget = regexp.MustCompile(`([\w\]\[]+(?:(?:->|\.)\w+)*)\s*=\s*(?:\([^()]*\)\s*)?(?:[^;=?]*\?\s*|[^;=]*\?[^;:]*:\s*)?(?:dx_)?(?:malloc|calloc|realloc|DX_WT_ALLOC)\s*\(`)

// allocDefinition is a line that defines or names the allocators
// themselves, not a use of one.
var allocDefinition = regexp.MustCompile(`#define (malloc|calloc|realloc|DX_WT_ALLOC)\(|void \*dx_x?(malloc|calloc|realloc)(_ext)?\(|void \*p = (malloc|calloc|realloc)\((n|count, n|old, n)\);|return dx_malloc\(n\);|return dx_free_block\(|allocFn\(|"dx_(malloc|calloc|realloc)`)

// TestAllocChecked holds the runtime's C and the C the compiler emits
// to #1594's rule: an allocation either cannot fail quietly
// (dx_xmalloc and the rest, which panic "out of memory"), or its
// result is tested for NULL within the next eight lines, as the places
// that do without what they asked for do (a profile's sample, an errno
// for the program). A call that does neither writes through NULL when
// memory runs out, and fails this test with its file and line.
func TestAllocChecked(t *testing.T) {
	var files []string
	for _, pat := range []string{"runtime/*.c", "runtime/*.h", "*.go"} {
		m, err := filepath.Glob(pat)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(src), "\n")
		for i, l := range lines {
			code := l
			if strings.HasSuffix(f, ".go") {
				// The C an emitter writes is in its strings.
				if !strings.Contains(l, `"`) && !strings.Contains(l, "`") {
					continue
				}
			} else if t := strings.TrimSpace(l); strings.HasPrefix(t, "*") || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") {
				continue
			}
			if !allocCall.MatchString(code) || allocDefinition.MatchString(code) {
				continue
			}
			checked++
			m := allocTarget.FindStringSubmatch(code)
			if m == nil {
				t.Errorf("%s:%d: an allocation whose result is not kept to test: use dx_xmalloc and the rest\n\t%s", f, i+1, strings.TrimSpace(l))
				continue
			}
			v := m[1]
			if k := strings.LastIndexAny(v, ">."); k >= 0 {
				v = v[k+1:]
			}
			v = regexp.QuoteMeta(v)
			test := regexp.MustCompile(`\b` + v + `\s*[!=]=\s*NULL|NULL\s*[!=]=\s*\b` + v + `\b|!\s*\b` + v + `\b|\b` + v + `\s*(&&|\?)`)
			end := min(len(lines), i+9)
			if !test.MatchString(strings.Join(lines[i:end], "\n")) {
				t.Errorf("%s:%d: %s is not tested for NULL in the next eight lines: use dx_xmalloc and the rest, or test it\n\t%s", f, i+1, m[1], strings.TrimSpace(l))
			}
		}
	}
	if checked < 100 {
		t.Errorf("only %d allocations found: the scan no longer reads the runtime", checked)
	}
}

// TestAllocKnobIsTests: the refusal of the test runtime
// (-DDX_TEST_ALLOC_FAIL, #1594) is in no build the driver makes. No
// file of the compiler but a test names it, so it is defined only
// where a test passes it in DEOX_CFLAGS; and in the runtime it is read
// under #ifdef alone.
func TestAllocKnobIsTests(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "testdata", "node_modules", "htdocs":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(src), "DX_TEST_ALLOC_FAIL") {
			t.Errorf("%s names DX_TEST_ALLOC_FAIL: only a test may", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"runtime/deox.h", "runtime/deox.c", "runtime/deox_free.c"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		depth, guarded := 0, false
		for i, l := range strings.Split(string(src), "\n") {
			l = strings.TrimSpace(l)
			switch {
			case l == "#ifdef DX_TEST_ALLOC_FAIL":
				depth, guarded = 1, true
				continue
			case guarded && strings.HasPrefix(l, "#if"):
				depth++
			case guarded && l == "#endif":
				if depth--; depth == 0 {
					guarded = false
				}
			}
			if !guarded && strings.Contains(l, "dx_test_alloc") && !strings.Contains(l, "DX_TEST_REFUSE") {
				t.Errorf("%s:%d: the test's refusal outside #ifdef DX_TEST_ALLOC_FAIL\n\t%s", f, i+1, l)
			}
		}
	}
}
