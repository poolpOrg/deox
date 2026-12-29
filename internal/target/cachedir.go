package target

import (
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
	return filepath.Join(os.TempDir(), "deox-cache")
}
