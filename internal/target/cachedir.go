package target

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// CacheDir is deox's cache directory, the one `deox env DEOX_CACHE`
// names and `deox clean` empties: $DEOX_CACHE, else
// $XDG_CACHE_HOME/deox, else ~/.cache/deox, or %LocalAppData%\deox on
// Windows; a temporary directory when none of those exists. Every
// cache of deox's is under it (#2213), but for the fetched modules,
// which checker.CacheRoot keeps by a rule of its own.
func CacheDir() string {
	if d := OwnCacheDir(); d != "" {
		return d
	}
	return filepath.Join(os.TempDir(), "deox-cache")
}

// OwnCacheDir is CacheDir without its last fallback: "" when none of
// $DEOX_CACHE, $XDG_CACHE_HOME and a home directory can be had. A cache
// whose files are linked into what deox builds, or trusted as what a
// compiler is (the test runner's runtimes, the xcrun shim's answers),
// is kept nowhere then rather than in the temporary directory, which
// every user of the machine can write into.
func OwnCacheDir() string {
	if c := os.Getenv("DEOX_CACHE"); c != "" {
		return c
	}
	if x := os.Getenv("XDG_CACHE_HOME"); x != "" {
		return filepath.Join(x, "deox")
	}
	if runtime.GOOS == "windows" {
		// %LocalAppData%, where Windows keeps what can be made again.
		if dir, err := os.UserCacheDir(); err == nil {
			return filepath.Join(dir, "deox")
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".cache", "deox")
	}
	return ""
}

// Stubs for #2215's tests, filled in by the change that follows them.

// cacheWarn is where a refused cache directory is reported.
var cacheWarn io.Writer = os.Stderr

// cacheTrust says why a directory of these owner, group and mode is
// not trusted by the user uid of group gid, "" when it is.
func cacheTrust(owner, group uint32, mode os.FileMode, uid, gid int) string { return "" }

// ModuleCacheRoot is where fetched modules live (checker.CacheRoot).
func ModuleCacheRoot() string { return "" }

// RemoveProcessCache removes the cache CacheDir made for this process
// alone, if it made one.
func RemoveProcessCache() {}

// forgetCacheWarnings forgets which refused directories were said,
// as a new process starts without them.
func forgetCacheWarnings() {}
