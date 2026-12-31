package target

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// depCacheEnv is a cache, a directory of headers and an object dir.
func depCacheEnv(t *testing.T) (cache, hdrs, objs string) {
	t.Helper()
	root := t.TempDir()
	cache, hdrs = filepath.Join(root, "cache"), filepath.Join(root, "hdrs")
	objs = filepath.Join(cache, "obj")
	for _, d := range []string{hdrs, objs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return cache, hdrs, objs
}

// compiled stands for a compile of key1: an object holding text and the
// depfile -MD writes, naming files.
func compiled(t *testing.T, objs, text string, files ...string) (tmp, depfile string) {
	t.Helper()
	f, err := os.CreateTemp(objs, "tmp-*.o")
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(text)
	f.Close()
	depfile = f.Name() + ".d"
	rule := "obj.o: " + strings.Join(files, " \\\n  ") + "\n"
	if err := os.WriteFile(depfile, []byte(rule), 0o644); err != nil {
		t.Fatal(err)
	}
	return f.Name(), depfile
}

// edit writes text to path and gives it back the time it had.
func edit(t *testing.T, path, text string) {
	t.Helper()
	var keep time.Time
	if st, err := os.Stat(path); err == nil {
		keep = st.ModTime()
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if !keep.IsZero() {
		os.Chtimes(path, keep, keep)
	}
}

// TestDepCacheEditedFile: an object is found again while its files hold
// what they held, and not once one is edited, size and time kept; the
// object of the edit is placed beside it, and the first is found again
// when the edit is undone (#2426).
func TestDepCacheEditedFile(t *testing.T) {
	cache, hdrs, objs := depCacheEnv(t)
	x := filepath.Join(hdrs, "x.h")
	edit(t, x, "int v = 1;\n")
	d := NewDepCache(cache, "")
	if got := d.Object(objs, "key", ".o"); got != "" {
		t.Fatalf("an empty cache gave %s", got)
	}
	tmp, dep := compiled(t, objs, "one", x)
	first, err := d.Place(objs, "key", ".o", tmp, dep, "")
	if err != nil || filepath.Dir(first) != objs {
		t.Fatalf("Place = %s, %v", first, err)
	}
	if got := NewDepCache(cache, "").Object(objs, "key", ".o"); got != first {
		t.Errorf("the next build found %q, want %s", got, first)
	}
	edit(t, x, "int v = 2;\n")
	if got := NewDepCache(cache, "").Object(objs, "key", ".o"); got != "" {
		t.Errorf("with x.h edited, its size and time kept, the build found the object of the header before: %s", got)
	}
	d2 := NewDepCache(cache, "")
	tmp, dep = compiled(t, objs, "two", x)
	second, err := d2.Place(objs, "key", ".o", tmp, dep, "")
	if err != nil || second == first {
		t.Fatalf("the edit's object: %s, %v (first %s)", second, err, first)
	}
	if b, _ := os.ReadFile(first); string(b) != "one" {
		t.Errorf("the first object was changed: %q", b)
	}
	edit(t, x, "int v = 1;\n")
	if got := NewDepCache(cache, "").Object(objs, "key", ".o"); got != first {
		t.Errorf("with the edit undone, the build found %q, want the first object %s", got, first)
	}
}

// TestDepCacheMissingFile: a recorded file that is gone, or cannot be
// read, makes its set a miss, not an error; a set that was never recorded
// (a depfile that does not read) leaves the object uncached.
func TestDepCacheMissingFile(t *testing.T) {
	cache, hdrs, objs := depCacheEnv(t)
	x := filepath.Join(hdrs, "x.h")
	edit(t, x, "int v;\n")
	tmp, dep := compiled(t, objs, "one", x)
	if _, err := NewDepCache(cache, "").Place(objs, "key", ".o", tmp, dep, ""); err != nil {
		t.Fatal(err)
	}
	os.Remove(x)
	if got := NewDepCache(cache, "").Object(objs, "key", ".o"); got != "" {
		t.Errorf("with x.h gone, the build found %s", got)
	}
	tmp, _ = compiled(t, objs, "two", x)
	got, err := NewDepCache(cache, "").Place(objs, "key", ".o", tmp, filepath.Join(objs, "no.d"), "")
	if err != nil || got != tmp {
		t.Errorf("with no depfile, Place = %s, %v; want the object left where it was, %s", got, err, tmp)
	}
}

// TestDepCacheManifest: a torn manifest, or one of another kind, is a
// miss; a manifest keeps ManifestSets sets, the newest, and drops the
// oldest; the build's own directory is in no set.
func TestDepCacheManifest(t *testing.T) {
	cache, hdrs, objs := depCacheEnv(t)
	x := filepath.Join(hdrs, "x.h")
	own := filepath.Join(hdrs, "own")
	os.MkdirAll(own, 0o755)
	u := filepath.Join(own, "u0.c")
	edit(t, u, "unit\n")
	var objects []string
	for v := 0; v <= ManifestSets; v++ {
		edit(t, x, fmt.Sprintf("int v = %d;\n", v))
		tmp, dep := compiled(t, objs, fmt.Sprint(v), u, x)
		obj, err := NewDepCache(cache, own).Place(objs, "key", ".o", tmp, dep, "")
		if err != nil {
			t.Fatal(err)
		}
		objects = append(objects, obj)
	}
	man, _ := os.ReadFile(filepath.Join(cache, "deps", "key"))
	if strings.Contains(string(man), u) {
		t.Errorf("the build's own directory is in a set:\n%s", man)
	}
	if n := strings.Count(string(man), "\n") - 2; n != ManifestSets {
		t.Errorf("the manifest holds %d sets, want %d:\n%s", n, ManifestSets, man)
	}
	edit(t, x, "int v = 0;\n")
	if got := NewDepCache(cache, own).Object(objs, "key", ".o"); got != "" {
		t.Errorf("the oldest set, dropped, still gave %s", got)
	}
	edit(t, x, fmt.Sprintf("int v = %d;\n", ManifestSets))
	if got := NewDepCache(cache, own).Object(objs, "key", ".o"); got != objects[ManifestSets] {
		t.Errorf("the newest set gave %q, want %s", got, objects[ManifestSets])
	}
	for name, text := range map[string]string{"torn": string(man[:len(man)/2]), "foreign": "something else\n"} {
		os.WriteFile(filepath.Join(cache, "deps", "key"), []byte(text), 0o644)
		if got := NewDepCache(cache, own).Object(objs, "key", ".o"); got != "" {
			t.Errorf("a %s manifest gave %s", name, got)
		}
	}
}

// TestDepCacheConcurrentRecords: builds that record sets of one key at
// once may lose one another's sets, never a manifest whole or an object:
// every set the manifest keeps finds its own object, and a set it lost
// is a miss.
func TestDepCacheConcurrentRecords(t *testing.T) {
	cache, hdrs, objs := depCacheEnv(t)
	var wg sync.WaitGroup
	for v := 0; v < 6; v++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h := filepath.Join(hdrs, fmt.Sprintf("h%d.h", v))
			edit(t, h, fmt.Sprintf("int v%d;\n", v))
			for r := 0; r < 20; r++ {
				tmp, dep := compiled(t, objs, fmt.Sprintf("%d", v), h)
				if _, err := NewDepCache(cache, "").Place(objs, "key", ".o", tmp, dep, ""); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	sets := NewDepCache(cache, "").sets("key")
	if len(sets) == 0 {
		t.Fatal("no manifest whole after the builds")
	}
	for _, s := range sets {
		obj := filepath.Join(objs, "key-"+s.digest+".o")
		b, err := os.ReadFile(obj)
		want := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(s.files[0]), "h"), ".h")
		if err != nil || string(b) != want {
			t.Errorf("the set of %v found %q (%v), want its own object's %q", s.files, b, err, want)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(cache, "deps", "*.tmp")); len(left) > 0 {
		t.Errorf("left in deps/: %v", left)
	}
}

// TestDepFilesRule: a rule as gcc and clang write it, escapes and
// continuations, relative names read where the compile ran.
func TestDepFilesRule(t *testing.T) {
	d := NewDepCache(t.TempDir(), "/b/own")
	rule := "out.o: /b/own/u0.c /a/x.h \\\n rel.h /a/with\\ space.h /a/hash\\#.h /a/dollar$$.h \\\n /a/x.h\n"
	got := strings.Join(d.depFiles([]byte(rule), "/w"), "|")
	want := "/a/dollar$.h|/a/hash#.h|/a/with space.h|/a/x.h|/w/rel.h"
	if got != want {
		t.Errorf("depFiles = %s, want %s", got, want)
	}
}
