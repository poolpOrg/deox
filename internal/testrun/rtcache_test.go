package testrun

import (
	"os"
	"path/filepath"
	"runtime"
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
// $DEOX_CACHE, $XDG_CACHE_HOME or home), runtimes are not kept, and an
// object is not linked from the temporary directory, which every user
// of the machine can write into.
func TestRuntimeCacheNotShared(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the home directory on Windows is not $HOME")
	}
	t.Setenv("HOME", "")
	t.Setenv("DEOX_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", "")
	if _, err := os.UserHomeDir(); err == nil {
		t.Skip("a home directory without $HOME")
	}
	if d := runtimeCacheDir(); d != "" {
		t.Errorf("with no cache of the user's own, runtimes are kept in %s, want nowhere", d)
	}
}
