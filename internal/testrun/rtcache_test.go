package testrun

import (
	"path/filepath"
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
