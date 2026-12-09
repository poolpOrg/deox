package deox

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestStdRootConcurrent: with an empty cache, callers that unpack the
// standard library at the same time each get the whole tree, and
// nothing but it is left in the cache. `deox check DIR/...` checks its
// packages side by side and each asks for the library: they unpacked
// into one directory named by the process, and one renamed it into
// place while another was still writing to it.
func TestStdRootConcurrent(t *testing.T) {
	cache := t.TempDir()
	const n = 8
	roots := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// unpackStd, not StdRoot, which would let one caller in:
			// this is what two processes do.
			roots[i], errs[i] = unpackStd(cache)
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		if roots[i] != roots[0] {
			t.Fatalf("caller %d unpacked into %s, caller 0 into %s", i, roots[i], roots[0])
		}
	}
	if _, err := os.Stat(filepath.Join(roots[0], "prelude", "prelude.dx")); err != nil {
		t.Errorf("the unpacked library has no prelude: %v", err)
	}
	left, err := os.ReadDir(filepath.Join(cache, "std"))
	if err != nil || len(left) != 1 {
		t.Errorf("the cache holds %d entries beside the library, not the library alone: %v %v", len(left)-1, left, err)
	}
	// Within a process, StdRoot answers every caller with that tree.
	got := make([]string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = StdRoot(cache)
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil || got[i] != roots[0] {
			t.Errorf("StdRoot, caller %d: %q %v, want %q", i, got[i], errs[i], roots[0])
		}
	}
}

// TestStdJSCoversEveryFile: StdJS, the JavaScript embedded alone for
// cmd/deox-play, holds every `_wasi.js` file of the standard library,
// byte for byte. Its embed pattern names one directory level, since a
// pattern that matches nothing is a build error; a file one level
// deeper would be refused by the playground as a program's own, and
// this test fails first, asking for the pattern of that level.
func TestStdJSCoversEveryFile(t *testing.T) {
	want := map[string][]byte{}
	err := filepath.WalkDir("std", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, "_wasi.js") {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			want[filepath.ToSlash(strings.TrimPrefix(p, "std"+string(filepath.Separator)))] = data
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := StdJSSource()
	for p, data := range want {
		if !bytes.Equal(got[p], data) {
			t.Errorf("StdJS has no %s as std has it: add its directory level to stdjs.go's embed pattern", p)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("StdJS has %s, which std has not", p)
		}
	}
	if len(want) == 0 {
		t.Error("no _wasi.js file in std: the test reads the wrong directory")
	}
}
