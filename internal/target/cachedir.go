package target

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
)

// CacheDir is deox's cache directory, the one `deox env DEOX_CACHE`
// names and `deox clean` empties: OwnCacheDir, else, when that refused
// or found none, a directory made for this process alone, which
// RemoveProcessCache removes; "" only when not even that can be made.
// Every cache of deox's is under it (#2213).
func CacheDir() string {
	if d := OwnCacheDir(); d != "" {
		return d
	}
	return processCache()
}

// OwnCacheDir is the cache directory of the user deox runs as:
// $DEOX_CACHE, else $XDG_CACHE_HOME/deox, else ~/.cache/deox, or
// %LocalAppData%\deox on Windows; with none of those, deox-cache-UID
// in the temporary directory, made 0700 (#2215). A directory that is
// not there is made. One that is there is trusted only when this user
// owns it and no one else can write into it (cacheTrust); one that is
// not is said once on stderr, naming it and why, and "" is returned:
// nothing is cached in it, since another user could have put there
// what a build then links, runs or believes.
//
// Only the directory itself is looked at. A parent another user can
// rename, or what is inside a directory that passed, is trusted as it
// is: the check keeps another user from planting the cache, not this
// user's own files from being changed.
func OwnCacheDir() string {
	return checkedCache(cacheCandidate(true))
}

// ModuleCacheRoot is where fetched modules live (checker.CacheRoot):
// OwnCacheDir's rule, but ~/.cache/deox on Windows too, where modules
// have always been, and the process's own directory when that rule
// refuses or finds none: a module is fetched again then, rather than
// read from a directory another user could have filled.
func ModuleCacheRoot() string {
	if d := checkedCache(cacheCandidate(false)); d != "" {
		return d
	}
	return processCache()
}

// cacheCandidate is where the cache is looked for, and the mode a new
// one is made with; local says that Windows keeps it in %LocalAppData%.
func cacheCandidate(local bool) (string, os.FileMode) {
	if c := os.Getenv("DEOX_CACHE"); c != "" {
		return c, 0o755
	}
	if x := os.Getenv("XDG_CACHE_HOME"); x != "" {
		return filepath.Join(x, "deox"), 0o755
	}
	if local && runtime.GOOS == "windows" {
		// %LocalAppData%, where Windows keeps what can be made again.
		if dir, err := os.UserCacheDir(); err == nil {
			return filepath.Join(dir, "deox"), 0o755
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".cache", "deox"), 0o755
	}
	// No place of the user's own: one in the temporary directory, by the
	// user's number, which no one else can enter.
	name := "deox-cache"
	if uid := os.Getuid(); uid >= 0 {
		name += "-" + strconv.Itoa(uid)
	}
	return filepath.Join(os.TempDir(), name), 0o700
}

var (
	cacheMu     sync.Mutex
	cacheWarned = map[string]bool{}
	processDir  string
	processMade bool
)

// cacheWarn is where a refused cache directory is said.
var cacheWarn io.Writer = os.Stderr

// checkedCache is dir when it can be trusted, made with mode perm when
// it is not there, and "" when it is refused (said once per process).
// A directory that cannot be made is returned as it is: what uses it
// fails then, as it always did.
func checkedCache(dir string, perm os.FileMode) string {
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		if err := os.MkdirAll(dir, perm); err != nil {
			return dir
		}
	}
	why := cacheRefused(dir)
	if why == "" {
		return dir
	}
	cacheMu.Lock()
	said := cacheWarned[dir]
	cacheWarned[dir] = true
	cacheMu.Unlock()
	if !said {
		fmt.Fprintf(cacheWarn, "deox: not caching in %s: %s; set DEOX_CACHE to a directory of your own\n", dir, why)
	}
	return ""
}

// forgetCacheWarnings forgets which refused directories were said,
// as a new process starts without them.
func forgetCacheWarnings() {
	cacheMu.Lock()
	clear(cacheWarned)
	cacheMu.Unlock()
}

// processCache is a directory made for this process alone, in the
// temporary directory, the same for the whole process: where a build
// caches what it makes when no cache of the user's own can be trusted.
func processCache() string {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if !processMade {
		processMade = true
		if d, err := os.MkdirTemp("", "deox-nocache-"); err == nil {
			processDir = d
		}
	}
	return processDir
}

// RemoveProcessCache removes the directory processCache made, if it
// made one: the driver calls it before it exits.
func RemoveProcessCache() {
	cacheMu.Lock()
	d := processDir
	processDir, processMade = "", false
	cacheMu.Unlock()
	if d != "" {
		os.RemoveAll(d)
	}
}

// cacheTrust says why a directory owned by owner, of group group and
// mode, is not trusted by the user uid whose group is gid; "" when it
// is: this user owns it, and no one else can write into it. Its group
// may write when that group is the user's primary group: a private
// group of the user alone on most systems, which a umask of 002 gives
// write to. Where the primary group is shared (gid 100, "users"), a
// group-writable cache is trusted all the same; the umask there is
// usually 022, which gives the group none.
func cacheTrust(owner, group uint32, mode os.FileMode, uid, gid int) string {
	switch {
	case int(owner) != uid:
		return fmt.Sprintf("it is owned by uid %d, not this user (uid %d)", owner, uid)
	case mode&0o002 != 0:
		return "every user can write into it"
	case mode&0o020 != 0 && int(group) != gid:
		return fmt.Sprintf("its group (gid %d) can write into it", group)
	}
	return ""
}
