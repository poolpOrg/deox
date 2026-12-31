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
//
// Its files are edited just before each compile stands in, which a real
// build's slack would count as during it (changeSlack): every file here
// counts as still, but where a test sets the slack itself.
func depCacheEnv(t *testing.T) (cache, hdrs, objs string) {
	t.Helper()
	saved := changeSlack
	changeSlack = -time.Hour
	t.Cleanup(func() { changeSlack = saved })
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
	begun := d.Begin()
	tmp, dep := compiled(t, objs, "one", x)
	first, err := d.Place(objs, "key", ".o", tmp, dep, "", begun)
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
	begun = d2.Begin()
	tmp, dep = compiled(t, objs, "two", x)
	second, err := d2.Place(objs, "key", ".o", tmp, dep, "", begun)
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
	d := NewDepCache(cache, "")
	begun := d.Begin()
	tmp, dep := compiled(t, objs, "one", x)
	if _, err := d.Place(objs, "key", ".o", tmp, dep, "", begun); err != nil {
		t.Fatal(err)
	}
	os.Remove(x)
	if got := NewDepCache(cache, "").Object(objs, "key", ".o"); got != "" {
		t.Errorf("with x.h gone, the build found %s", got)
	}
	tmp, _ = compiled(t, objs, "two", x)
	d = NewDepCache(cache, "")
	got, err := d.Place(objs, "key", ".o", tmp, filepath.Join(objs, "no.d"), "", d.Begin())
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
		d := NewDepCache(cache, own)
		begun := d.Begin()
		tmp, dep := compiled(t, objs, fmt.Sprint(v), u, x)
		obj, err := d.Place(objs, "key", ".o", tmp, dep, "", begun)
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
				d := NewDepCache(cache, "")
				begun := d.Begin()
				tmp, dep := compiled(t, objs, fmt.Sprintf("%d", v), h)
				if _, err := d.Place(objs, "key", ".o", tmp, dep, "", begun); err != nil {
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

// TestDepCacheEditDuringCompile: an object is not cached when a file it
// was compiled from changed while the compile ran (asm's review of
// #2426): a file the flags name, by its bytes against Begin's; another
// of the list, by its change time where the system keeps one, an edit
// that sets its time of last write back as well. The next build, the
// file as it is, finds no object, never the one compiled before the
// edit.
func TestDepCacheEditDuringCompile(t *testing.T) {
	cache, hdrs, objs := depCacheEnv(t)
	// A slack of the test's own, past the system clock's tick, so that
	// the files edited before it stand still by its time.
	changeSlack = 50 * time.Millisecond
	named := filepath.Join(hdrs, "named.h")
	reached := filepath.Join(hdrs, "reached.h")
	edit(t, named, "int n = 1;\n")
	edit(t, reached, "int r = 1;\n")
	time.Sleep(3 * changeSlack)
	for _, c := range []struct {
		name, file, text string
		withCtime        bool
	}{
		{"named", named, "int n = 2;\n", false},
		{"reached", reached, "int r = 2;\n", true},
	} {
		// A named file is held by its bytes alone: as on a system with no
		// change time, where its time set back would hide the edit.
		changeTimeOf = changeTime
		if !c.withCtime {
			changeTimeOf = func(os.FileInfo) (time.Time, bool) { return time.Time{}, false }
		}
		if c.withCtime {
			if st, err := os.Stat(c.file); err != nil {
				t.Fatal(err)
			} else if _, ok := changeTime(st); !ok {
				t.Logf("%s: this system keeps no change time; an edit that sets the time back goes unseen here", c.name)
				continue
			}
		}
		d := NewDepCache(cache, "", named)
		begun := d.Begin()
		tmp, dep := compiled(t, objs, "compiled before "+c.name+"'s edit", named, reached)
		edit(t, c.file, c.text) // during the compile, its time set back
		got, err := d.Place(objs, "key-"+c.name, ".o", tmp, dep, "", begun)
		if err != nil {
			t.Fatal(err)
		}
		if got != tmp {
			t.Errorf("%s edited during the compile: the object was cached as %s", c.name, got)
		}
		if hit := NewDepCache(cache, "", named).Object(objs, "key-"+c.name, ".o"); hit != "" {
			t.Errorf("%s edited during the compile: the next build found %s", c.name, hit)
		}
	}
	changeTimeOf = changeTime
	// And held still, it is cached.
	time.Sleep(3 * changeSlack)
	d := NewDepCache(cache, "", named)
	begun := d.Begin()
	tmp, dep := compiled(t, objs, "still", named, reached)
	if got, err := d.Place(objs, "key-still", ".o", tmp, dep, "", begun); err != nil || got == tmp {
		t.Errorf("with every file held still, Place = %s, %v: not cached", got, err)
	}
}

// TestDepCacheShadowing: a header put ahead of the one a compile read,
// earlier along the search directories, is a miss (rename's review of
// #2426): for a header found in one of them, the same name in each
// before it; for one found elsewhere (a system header, <sys/types.h>),
// each of its last names in each of them. A name that was there when
// the set was recorded, which the compile did not take, is no reason for
// a miss.
func TestDepCacheShadowing(t *testing.T) {
	cache, hdrs, objs := depCacheEnv(t)
	a, b, sys := filepath.Join(hdrs, "a"), filepath.Join(hdrs, "b"), filepath.Join(hdrs, "usr", "include")
	for _, d := range []string{a, b, filepath.Join(sys, "sys"), filepath.Join(a, "sys")} {
		os.MkdirAll(d, 0o755)
	}
	x := filepath.Join(b, "x.h")
	types := filepath.Join(sys, "sys", "types.h")
	edit(t, x, "int x;\n")
	edit(t, types, "int t;\n")
	// There before: a/types.h, which <sys/types.h> is not.
	edit(t, filepath.Join(a, "types.h"), "int not_it;\n")
	place := func(key string) string {
		d := NewDepCache(cache, "").Dirs(a, b)
		begun := d.Begin()
		tmp, dep := compiled(t, objs, key, x, types)
		obj, err := d.Place(objs, key, ".o", tmp, dep, "", begun)
		if err != nil || obj == tmp {
			t.Fatalf("%s: Place = %s, %v", key, obj, err)
		}
		return obj
	}
	find := func(key string) string { return NewDepCache(cache, "").Dirs(a, b).Object(objs, key, ".o") }
	first := place("key")
	if got := find("key"); got != first {
		t.Fatalf("with nothing put ahead, the build found %q, want %s", got, first)
	}
	shadow := filepath.Join(a, "x.h")
	edit(t, shadow, "int x_ahead;\n")
	if got := find("key"); got != "" {
		t.Errorf("with a/x.h put ahead of b/x.h, the build found %s", got)
	}
	os.Remove(shadow)
	if got := find("key"); got != first {
		t.Errorf("with a/x.h gone again, the build found %q, want %s", got, first)
	}
	sysShadow := filepath.Join(a, "sys", "types.h")
	edit(t, sysShadow, "int t_ahead;\n")
	if got := find("key"); got != "" {
		t.Errorf("with a/sys/types.h put ahead of the system's, the build found %s", got)
	}
}

// TestDepCacheShadowingBesideIncluder: a quoted include looks beside its
// includer before the search directories, so a header found along them
// is shadowed by the same name put beside another header of the set
// (rename's review: c/z.h includes "y.h", found in an earlier -I b; a
// c/y.h added is a miss).
func TestDepCacheShadowingBesideIncluder(t *testing.T) {
	cache, hdrs, objs := depCacheEnv(t)
	b, c := filepath.Join(hdrs, "b"), filepath.Join(hdrs, "c")
	os.MkdirAll(b, 0o755)
	os.MkdirAll(c, 0o755)
	y, z := filepath.Join(b, "y.h"), filepath.Join(c, "z.h")
	edit(t, y, "int y;\n")
	edit(t, z, "#include \"y.h\"\n")
	d := NewDepCache(cache, "").Dirs(b, c)
	begun := d.Begin()
	tmp, dep := compiled(t, objs, "one", y, z)
	first, err := d.Place(objs, "key", ".o", tmp, dep, "", begun)
	if err != nil || first == tmp {
		t.Fatalf("Place = %s, %v", first, err)
	}
	edit(t, filepath.Join(c, "y.h"), "int y_beside;\n")
	if got := NewDepCache(cache, "").Dirs(b, c).Object(objs, "key", ".o"); got != "" {
		t.Errorf("with c/y.h put beside c/z.h, which includes \"y.h\", the build found %s", got)
	}
}

// TestDepCacheIncludeEnv: a set recorded under one value of the
// compiler's include variables (IncludeEnv) is a miss under another, the
// files found the same; with none set, the digest is as it was (#2426).
func TestDepCacheIncludeEnv(t *testing.T) {
	cache, hdrs, objs := depCacheEnv(t)
	x := filepath.Join(hdrs, "x.h")
	edit(t, x, "int v = 1;\n")
	place := func(text string) string {
		t.Helper()
		d := NewDepCache(cache, "")
		begun := d.Begin()
		tmp, dep := compiled(t, objs, text, x)
		obj, err := d.Place(objs, "key", ".o", tmp, dep, "", begun)
		if err != nil || obj == tmp {
			t.Fatalf("Place = %s, %v", obj, err)
		}
		return obj
	}
	for _, v := range IncludeEnv {
		t.Setenv(v, "")
	}
	plain := place("plain")
	t.Setenv("CPATH", "/a")
	if got := NewDepCache(cache, "").Object(objs, "key", ".o"); got != "" {
		t.Errorf("with CPATH set, the build found the object of a build without it: %s", got)
	}
	withA := place("with a")
	t.Setenv("CPATH", "/b")
	if got := NewDepCache(cache, "").Object(objs, "key", ".o"); got != "" {
		t.Errorf("with CPATH=/b, the build found the object of CPATH=/a: %s", got)
	}
	t.Setenv("CPATH", "/a")
	if got := NewDepCache(cache, "").Object(objs, "key", ".o"); got != withA {
		t.Errorf("with CPATH=/a again, the build found %q, want %s", got, withA)
	}
	t.Setenv("CPATH", "")
	t.Setenv("C_INCLUDE_PATH", "/a")
	if got := NewDepCache(cache, "").Object(objs, "key", ".o"); got != "" {
		t.Errorf("C_INCLUDE_PATH=/a found the object of CPATH=/a: %s", got)
	}
	t.Setenv("C_INCLUDE_PATH", "")
	if got := NewDepCache(cache, "").Object(objs, "key", ".o"); got != plain {
		t.Errorf("with no variable set again, the build found %q, want %s", got, plain)
	}
}
