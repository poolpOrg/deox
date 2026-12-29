//go:build unix

package target

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCacheMadeWithoutFollowing: a link planted at an absent cache
// root's name, after deox found it absent and before or after deox
// makes it, never gets what it leads to set to 0700: the root is made
// with a call that fails on a name that is there, and its mode is set
// through the directory opened without following a link (#2221). In a
// shared temporary directory, another user's link at the no-home name
// would have had a directory of this user's chmod'ed.
func TestCacheMadeWithoutFollowing(t *testing.T) {
	forgetCacheWarnings()
	defer forgetCacheWarnings()
	cacheWarn = new(strings.Builder)
	defer func() { cacheWarn = os.Stderr }()
	defer func() { cacheWindow = func(string, string) {} }()
	t.Setenv("XDG_CACHE_HOME", "")
	for _, at := range []string{"absent", "made"} {
		victim := t.TempDir()
		if err := os.Chmod(victim, 0o755); err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(t.TempDir(), "deox-cache")
		cacheWindow = func(stage, dir string) {
			if stage != at || dir != root {
				return
			}
			if at == "made" {
				// Moved aside, as another user can in a directory
				// they can write into, and a link put in its place.
				if err := os.Rename(dir, dir+".moved"); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(victim, dir); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("DEOX_CACHE", root)
		OwnCacheDir()
		st, err := os.Stat(victim)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o755 {
			t.Errorf("%s: a link planted at the root's name had what it leads to set to %o", at, st.Mode().Perm())
		}
	}
	// Unraced, the root is made 0700 whatever the umask.
	cacheWindow = func(string, string) {}
	root := filepath.Join(t.TempDir(), "deox-cache")
	t.Setenv("DEOX_CACHE", root)
	if d := OwnCacheDir(); d != root {
		t.Fatalf("OwnCacheDir is %q, want %q", d, root)
	}
	if st, err := os.Lstat(root); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		t.Errorf("the root made: %v, %v", st.Mode(), err)
	}
}
