package target

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// plant makes the files named, each holding "mine", under dir.
func plant(t *testing.T, dir string, files ...string) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// tagged says whether dir holds a cache directory tag deox wrote.
func tagged(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, CacheTag))
	return err == nil && strings.HasPrefix(string(b), cacheTagSignature)
}

// TestCacheTagWritten: a cache root deox makes or trusts is tagged
// (CACHEDIR.TAG) when it is empty or holds only what deox makes, an old
// cache from before the tag included; one holding anything else (a
// project, a home) is not, and a refused one never is (#2221).
func TestCacheTagWritten(t *testing.T) {
	forgetCacheWarnings()
	defer forgetCacheWarnings()
	cacheWarn = new(strings.Builder)
	defer func() { cacheWarn = os.Stderr }()
	t.Setenv("XDG_CACHE_HOME", "")

	fresh := filepath.Join(t.TempDir(), "fresh")
	old := t.TempDir()
	plant(t, old, "obj/a.o", "bin/x", "mod/m@v/f", "fuzz/c", "std/k/prelude/p.dx")
	empty := t.TempDir()
	project := t.TempDir()
	plant(t, project, "bin/tool", "run/notes", "src/a.dx")
	for _, c := range []struct {
		name, dir string
		tag       bool
	}{
		{"made", fresh, true},
		{"an old cache", old, true},
		{"empty", empty, true},
		{"a project", project, false},
	} {
		t.Setenv("DEOX_CACHE", c.dir)
		if got := OwnCacheDir(); got != c.dir {
			t.Errorf("%s: OwnCacheDir is %q, want %q", c.name, got, c.dir)
		}
		if tagged(c.dir) != c.tag {
			t.Errorf("%s: tagged %v, want %v", c.name, !c.tag, c.tag)
		}
	}
	for _, f := range []string{"bin/tool", "run/notes", "src/a.dx"} {
		if _, err := os.Stat(filepath.Join(project, f)); err != nil {
			t.Errorf("a project's %s: %v", f, err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	shared := t.TempDir()
	if err := os.Chmod(shared, 0o770); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEOX_CACHE", shared)
	if got := OwnCacheDir(); got != "" {
		t.Errorf("a group-writable root is trusted: %q", got)
	}
	if tagged(shared) {
		t.Errorf("a refused root was tagged")
	}
}

// TestCleanTagRefusal: deox clean empties a tagged root and one that
// holds only what deox makes, which AdoptCache then tags, and refuses
// one that holds anything else, naming it; asking writes no tag.
func TestCleanTagRefusal(t *testing.T) {
	tag, old, project, bad := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	plant(t, tag, "src/a.dx")
	if err := writeCacheTag(tag); err != nil {
		t.Fatal(err)
	}
	plant(t, old, "obj/a.o", "mod/m/f")
	plant(t, project, "bin/tool", "src/a.dx")
	plant(t, bad, CacheTag)
	for _, c := range []struct {
		name, dir, why string
		tag            bool
	}{
		{"tagged", tag, "", true},
		{"an old cache", old, "", true},
		{"a project", project, "src", false},
		{"a tag deox did not write", bad, CacheTag, false},
		{"absent", filepath.Join(old, "nothing"), "", false},
	} {
		why := cleanTagRefusal(c.dir)
		if (why == "") != (c.why == "") || !strings.Contains(why, c.why) {
			t.Errorf("%s: %q, want %q", c.name, why, c.why)
		}
		if c.dir != tag && tagged(c.dir) {
			t.Errorf("%s: asking whether it may be emptied tagged it", c.name)
		}
		AdoptCache(c.dir)
		if c.dir != bad && tagged(c.dir) != c.tag {
			t.Errorf("%s: tagged %v, want %v", c.name, !c.tag, c.tag)
		}
	}
}

// TestCacheEntriesNamed: every name the sources join to a cache root
// is in CacheEntries, the names whose presence alone lets an untagged
// root be adopted: a new directory deox makes in its cache must be
// added there, or an old cache holding it is refused by deox clean.
func TestCacheEntriesNamed(t *testing.T) {
	re := regexp.MustCompile(`Join\((?:cache|cacheDir|cacheDir\(\)|own|(?:target\.)?CacheDir\(\)|(?:target\.)?OwnCacheDir\(\)|(?:checker\.)?CacheRoot\(\)), "([^"]+)"`)
	root := filepath.Join("..", "..")
	seen := map[string]bool{}
	var missing []string
	scan := func(path string) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for n := 1; sc.Scan(); n++ {
			for _, m := range re.FindAllStringSubmatch(sc.Text(), -1) {
				seen[m[1]] = true
				if !slices.Contains(CacheEntries, m[1]) {
					rel, _ := filepath.Rel(root, path)
					missing = append(missing, rel+":"+strconv.Itoa(n)+" "+m[1])
				}
			}
		}
		return sc.Err()
	}
	tops, _ := filepath.Glob(filepath.Join(root, "*.go"))
	for _, p := range tops {
		if !strings.HasSuffix(p, "_test.go") {
			if err := scan(p); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, top := range []string{"cmd/deox", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			return scan(path)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range missing {
		t.Errorf("%s: joined to the cache root, not in CacheEntries", m)
	}
	for _, want := range []string{"obj", "bin", "mod", "std", "shim", "rt-test"} {
		if !seen[want] {
			t.Errorf("the scan found no %q: its pattern no longer matches the sources", want)
		}
	}
}
