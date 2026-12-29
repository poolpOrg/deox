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
// in the temporary directory (#2215). A directory that is not there is
// made 0700, whatever the umask. One that is there is trusted only when
// this user owns it and no one else, its group included, can write
// into it (cacheTrust); one that is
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

// CachePlace is where deox's cache is looked for, checked or not:
// what `deox env DEOX_CACHE` names and `deox clean` empties, so that a
// refused directory is the one they name, not the run's own (#2215).
func CachePlace() string {
	d, _ := cacheCandidate(true)
	return d
}

// ModuleCachePlace is where the module cache's root is looked for,
// checked or not: what `deox clean -modcache` checks with CleanRefusal
// before it empties mod in it, as CachePlace is for the build cache
// (#2221). It is CachePlace but on Windows.
func ModuleCachePlace() string {
	d, _ := cacheCandidate(false)
	return d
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
		return c, 0o700
	}
	if x := os.Getenv("XDG_CACHE_HOME"); x != "" {
		return filepath.Join(x, "deox"), 0o700
	}
	if local && runtime.GOOS == "windows" {
		// %LocalAppData%, where Windows keeps what can be made again.
		if dir, err := os.UserCacheDir(); err == nil {
			return filepath.Join(dir, "deox"), 0o700
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".cache", "deox"), 0o700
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
		// The mode it is made with is its own, not what the umask leaves
		// of it (#2215): 0700.
		os.Chmod(dir, perm)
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
		fmt.Fprintf(cacheWarn, "deox: not caching in %s: %s\n", dir, why)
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

// cacheOwnership says why a cache place is not this user's own, ""
// when it is: isLink and linkOwner are the place's own (Lstat), and
// resolved, isDir and owner what it leads to (Stat). A link is followed
// when this user owns it: one another user owns could be pointed
// elsewhere at any time, into this user's files, and one to nothing
// would have the cache made where its owner chose.
func cacheOwnership(isLink bool, linkOwner uint32, resolved, isDir bool, owner uint32, uid int) string {
	const elsewhere = "; set DEOX_CACHE to a directory of your own"
	switch {
	case isLink && int(linkOwner) != uid:
		return fmt.Sprintf("it is a link owned by uid %d, not this user (uid %d)%s", linkOwner, uid, elsewhere)
	case !resolved:
		return "it is a link to nothing" + elsewhere
	case !isDir:
		return "it is not a directory" + elsewhere
	case int(owner) != uid:
		return fmt.Sprintf("it is owned by uid %d, not this user (uid %d)%s", owner, uid, elsewhere)
	}
	return ""
}

// cacheTrust says why the directory dir, owned by owner and of mode
// mode, is not trusted by the user uid, "" when it is: this user owns
// it, and no one else can write into it, its group no more than the
// others, whatever that group is (#2215). The reason ends with what
// fixes it.
func cacheTrust(dir string, owner uint32, mode os.FileMode, uid int) string {
	switch {
	case int(owner) != uid:
		return fmt.Sprintf("it is owned by uid %d, not this user (uid %d); set DEOX_CACHE to a directory of your own", owner, uid)
	case mode&0o022 != 0:
		who := "every user"
		if mode&0o002 == 0 {
			who = "its group"
		}
		return fmt.Sprintf("%s can write into it, and could change what is in it until now; `chmod go-w %s` makes it the user's alone again (or set DEOX_CACHE to a directory of your own)", who, dir)
	}
	return ""
}

// cleanRefusal says why deox clean leaves its place, "" when it may
// empty it: only a real directory this user owns, whatever its mode. A
// link is left, even one of the user's own: emptying through a link
// removes what it leads to, which at the no-home name another user
// could have chosen (#2215).
func cleanRefusal(isLink, isDir bool, owner uint32, uid int) string {
	switch {
	case isLink:
		return "it is a link; clean what it leads to with DEOX_CACHE set to that directory"
	case !isDir:
		return "it is not a directory"
	case int(owner) != uid:
		return fmt.Sprintf("it is owned by uid %d, not this user (uid %d)", owner, uid)
	}
	return ""
}
