package target

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestCacheDir: the cache directory's rule, with $DEOX_CACHE unset and
// $HOME set, as on a Mac where the system's cache directory
// (~/Library/Caches) is another place.
func TestCacheDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DEOX_CACHE", "/elsewhere/cache")
	if d := CacheDir(); d != "/elsewhere/cache" {
		t.Errorf("with $DEOX_CACHE, the cache is %s", d)
	}
	t.Setenv("DEOX_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "xdg"))
	if d, want := CacheDir(), filepath.Join(home, "xdg", "deox"); d != want {
		t.Errorf("with $XDG_CACHE_HOME, the cache is %s, want %s", d, want)
	}
	t.Setenv("XDG_CACHE_HOME", "")
	if runtime.GOOS != "windows" {
		if d, want := CacheDir(), filepath.Join(home, ".cache", "deox"); d != want {
			t.Errorf("with neither, the cache is %s, want %s", d, want)
		}
		// No home either: CacheDir falls back to the temporary directory,
		// OwnCacheDir to none, and the caches that are linked or trusted
		// keep nothing rather than share that directory.
		t.Setenv("HOME", "")
		if _, err := os.UserHomeDir(); err == nil {
			t.Skip("a home directory without $HOME")
		}
		if d, want := CacheDir(), filepath.Join(os.TempDir(), "deox-cache"); d != want {
			t.Errorf("with no home, the cache is %s, want %s", d, want)
		}
		if d := OwnCacheDir(); d != "" {
			t.Errorf("with no home, the user's own cache is %s, want none", d)
		}
		if f := shimCacheFile("k"); f != "" {
			t.Errorf("with no home, the shim's answers are kept in %s, want nowhere", f)
		}
	}
}

// TestOneCacheRule: the place of deox's caches is read in one function,
// CacheDir, and nowhere else in the commands and libraries: a cache
// that read $DEOX_CACHE and fell back to os.UserCacheDir on its own
// (the test runner's runtimes, the xcrun shim's answers) went to
// ~/Library/Caches/deox on a Mac, where neither `deox env` nor `deox
// clean` looks (#2213). The fetched modules' rule, checker.CacheRoot,
// is its own and is let be. The check is by text, in cmd/ and
// internal/'s Go outside tests: a read through os.LookupEnv or a named
// constant, or in tools/, would pass it.
func TestOneCacheRule(t *testing.T) {
	allowed := map[string]bool{
		filepath.Join("internal", "target", "cachedir.go"): true,
		filepath.Join("internal", "checker", "module.go"):  true,
	}
	root := filepath.Join("..", "..")
	var found []string
	for _, top := range []string{"cmd", "internal"} {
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
			rel, _ := filepath.Rel(root, path)
			if allowed[rel] {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 1<<20), 1<<24)
			for n := 1; sc.Scan(); n++ {
				line := sc.Text()
				if strings.Contains(line, `Getenv("DEOX_CACHE")`) || strings.Contains(line, "os.UserCacheDir()") {
					found = append(found, rel+":"+strconv.Itoa(n))
				}
			}
			return sc.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range found {
		t.Errorf("%s reads the cache's place itself: use target.CacheDir", at)
	}
}

// TestShimAnswersInTheCache: the xcrun shim's answers are kept under
// CacheDir with $DEOX_CACHE unset, where `deox clean` removes them.
func TestShimAnswersInTheCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DEOX_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", "")
	f := shimCacheFile("k")
	if want := filepath.Join(CacheDir(), "shim"); filepath.Dir(f) != want {
		t.Errorf("the shim's answers are kept in %s, want %s", filepath.Dir(f), want)
	}
}
