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
var allocDefinition = regexp.MustCompile(`#define (dx_x?)?(malloc|calloc|realloc|DX_WT_ALLOC)\(|void \*dx_x?(malloc|calloc|realloc)(_ext)?\(|void \*p = (malloc|calloc|realloc)\((n|count, n|old, n)\);|return dx_malloc\(n\);|return dx_free_block\(|allocFn\(|"dx_(malloc|calloc|realloc)`)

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
	for _, f := range []string{"runtime/deox.h", "runtime/deox.c", "runtime/deox_free.c", "runtime/deox_core.h"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		depth, guarded := 0, false
		for i, l := range strings.Split(string(src), "\n") {
			l = strings.TrimSpace(l)
			switch {
			case l == "#ifdef DX_TEST_ALLOC_FAIL" || l == "#ifdef DX_ASITES" || strings.HasPrefix(l, "#if defined(DX_TEST_ALLOC_FAIL) "):
				depth, guarded = 1, true
				continue
			case guarded && strings.HasPrefix(l, "#if"):
				depth++
			case guarded && l == "#endif":
				if depth--; depth == 0 {
					guarded = false
				}
			}
			if guarded && depth == 1 && l == "#else" {
				// DX_LIBC_SITE's plain half (deox_core.h).
				guarded = false
				depth = 0
				continue
			}
			if !guarded && (strings.Contains(l, "dx_test_alloc") && !strings.Contains(l, "DX_TEST_REFUSE") || !strings.HasPrefix(l, "*") && !strings.HasPrefix(l, "/*") && (strings.Contains(l, "dx_asite") || strings.Contains(l, "DX_ASITE"))) {
				t.Errorf("%s:%d: the test's refusal outside #ifdef DX_TEST_ALLOC_FAIL\n\t%s", f, i+1, l)
			}
		}
	}
}

// allocEscape is a call of the C library's allocator past the runtime's
// macros, (malloc)(...), or of one the macros do not cover.
var allocEscape = regexp.MustCompile(`\((malloc|calloc|realloc)\)\s*\(|(?:^|[^*\w])dx_os_stack_map\s*\(|\b(aligned_alloc|posix_memalign|memalign|valloc|pvalloc|reallocarray|asprintf|vasprintf|getline|getdelim|open_memstream|wcsdup)\s*\(|\brealpath\s*\([^)]*NULL\)`)

// TestAllocSitesNamed: every allocation of the hosted runtime is a site
// of the test build's refusal (#2103, deox_core.h, DX_ASITES). The
// names malloc and the rest, dx_malloc and the rest, and strdup are
// macros that make each call one; a call of the C library's own,
// (malloc)(...), is one only inside DX_LIBC_SITE, and an allocator the
// macros do not cover is refused here, so that no new call escapes the
// sweep (cmd/deox, TestAllocSites). What a library call allocates inside
// (fopen, opendir, dlopen, getaddrinfo) is no site: it comes back as the
// call's error, not a refusal. A task stack is mapped, not allocated:
// its map, dx_os_stack_map, is a site in DX_LIBC_SITE too (#2103).
func TestAllocSitesNamed(t *testing.T) {
	checked := 0
	for _, f := range []string{"runtime/deox.h", "runtime/deox_core.h", "runtime/deox.c", "runtime/deox_core.c", "runtime/deox_os_posix.c", "runtime/deox_parse.c", "runtime/deox_float.c", "runtime/deox_repl.c", "runtime/deox_fuzz.c"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, l := range strings.Split(string(src), "\n") {
			code := strings.TrimSpace(l)
			if strings.HasPrefix(code, "*") || strings.HasPrefix(code, "//") || strings.HasPrefix(code, "/*") {
				continue
			}
			if allocCall.MatchString(code) {
				checked++
			}
			if !allocEscape.MatchString(code) {
				continue
			}
			if strings.Contains(code, "DX_LIBC_SITE(") {
				continue
			}
			t.Errorf("%s:%d: an allocation the test build's refusal does not see: wrap the C library's in DX_LIBC_SITE, or use malloc and the rest\n\t%s", f, i+1, code)
		}
	}
	if checked < 100 {
		t.Errorf("only %d allocations found: the scan no longer reads the runtime", checked)
	}
}
