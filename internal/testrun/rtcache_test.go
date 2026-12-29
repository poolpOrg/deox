package testrun

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestRuntimeCacheInTheCache: the test runner's compiled runtimes are
// kept under target.CacheDir with $DEOX_CACHE unset, the directory
// `deox env` names and `deox clean` empties, not the system's cache
// directory, which on a Mac is ~/Library/Caches (#2213).
func TestRuntimeCacheInTheCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DEOX_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", "")
	if got, want := runtimeCacheDir(), filepath.Join(target.CacheDir(), "rt-test"); got != want {
		t.Errorf("the runtimes are kept in %s, want %s", got, want)
	}
}

// TestRuntimeCacheNotShared: with no cache of the user's own (no
// $DEOX_CACHE, $XDG_CACHE_HOME or home), runtimes are kept in a
// directory of this user's alone in the temporary directory; one that
// anyone can write into, as when another user made it first, keeps
// none, and an object planted there is not linked (#2215).
func TestRuntimeCacheNotShared(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("owner and mode are Unix's")
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("HOME", "")
	t.Setenv("DEOX_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", "")
	if _, err := os.UserHomeDir(); err == nil {
		t.Skip("a home directory without $HOME")
	}
	own := filepath.Join(tmp, "deox-cache-"+strconv.Itoa(os.Getuid()))
	if got, want := runtimeCacheDir(), filepath.Join(own, "rt-test"); got != want {
		t.Errorf("with no home, runtimes are kept in %q, want %s", got, want)
	}
	if err := os.Chmod(own, 0o777); err != nil {
		t.Fatal(err)
	}
	if d := runtimeCacheDir(); d != "" {
		t.Errorf("with the per-user cache open to all, runtimes are kept in %s, want nowhere", d)
	}
}
