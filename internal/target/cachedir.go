package target

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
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
	// A relative XDG_CACHE_HOME or HOME is passed by, as the XDG
	// specification says of its variables: each would be another cache in
	// each directory a run starts from (#2221). A relative DEOX_CACHE is
	// the user's own choice, named as it is and refused (cacheRelative).
	if x := os.Getenv("XDG_CACHE_HOME"); filepath.IsAbs(x) {
		return filepath.Join(x, "deox"), 0o700
	}
	if local && runtime.GOOS == "windows" {
		// %LocalAppData%, where Windows keeps what can be made again.
		if dir, err := os.UserCacheDir(); err == nil {
			return filepath.Join(dir, "deox"), 0o700
		}
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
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
	why := cacheRelative(dir)
	if why == "" {
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			cacheWindow("absent", dir)
			if err := makeCacheDir(dir, perm); err != nil {
				return dir
			}
		}
		why = cacheRefused(dir)
	}
	if why == "" {
		AdoptCache(dir)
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

// cacheWindow is called where another process could put something at
// a cache root's name while deox makes it: a test plants a link there.
var cacheWindow = func(stage, dir string) {}

// cacheRelative says why a relative cache place is refused, "" for an
// absolute one: it would be another cache in each directory a run
// starts from, and the C compiler, which a build runs elsewhere, wrote
// its objects under it from there (a -g build failed, #2221). Go
// refuses a relative GOCACHE the same way.
func cacheRelative(dir string) string {
	if filepath.IsAbs(dir) {
		return ""
	}
	return "it is not an absolute path; set DEOX_CACHE to one"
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
		for _, base := range processBases() {
			if d, err := os.MkdirTemp(base, "deox-nocache-"); err == nil {
				processDir = d
				break
			}
		}
	}
	return processDir
}

// processBases is where processCache tries to make the run's own
// directory, each absolute: a refused or unusable place never stops a
// build (#2221). The temporary directory, taken from the working
// directory once when it is relative, then /tmp off Windows, then the
// working directory itself.
func processBases() []string {
	var bases []string
	if t, err := filepath.Abs(os.TempDir()); err == nil {
		bases = append(bases, t)
	}
	if runtime.GOOS != "windows" {
		bases = append(bases, "/tmp")
	}
	if wd, err := os.Getwd(); err == nil {
		bases = append(bases, wd)
	}
	return bases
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

// CacheTag is the file deox writes in a cache root it trusts, by the
// Cache Directory Tagging Specification (https://bford.info/cachedir/):
// deox clean empties a root only when it holds one, or could be given
// one, and backup tools pass the directory by (#2221).
const CacheTag = "CACHEDIR.TAG"

const cacheTagSignature = "Signature: 8a477f597d28d172789f06886806bc55"

// CacheEntries is every name deox makes in a cache root, the build
// cache's and the module cache's, and its tests in the user's
// (tree-sitter, the editors tests' parsers outside a git checkout): a
// root with no tag that holds nothing else is a cache deox made before
// it wrote tags, and is adopted. TestCacheEntriesNamed holds the
// sources to it.
var CacheEntries = []string{
	"bin", "cc", "debug", "debugger", "deps", "fuzz", "mod", "obj", "repl",
	"rt", "rt-test", "run", "script", "shim", "std", "tree-sitter",
}

// cacheTagged says whether dir holds the tag (CacheTag), signature
// first.
func cacheTagged(dir string) bool {
	f, err := os.Open(filepath.Join(dir, CacheTag))
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, len(cacheTagSignature))
	_, err = io.ReadFull(f, b)
	return err == nil && string(b) == cacheTagSignature
}

// writeCacheTag writes the tag in dir; it never writes through a name
// that is there, a link included.
func writeCacheTag(dir string) error {
	f, err := os.OpenFile(filepath.Join(dir, CacheTag), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(cacheTagSignature + "\n# This file is a cache directory tag created by deox.\n# For information about cache directory tags, see https://bford.info/cachedir/\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// cacheForeign is what dir holds that deox does not make (CacheEntries),
// with an error when it cannot be read.
func cacheForeign(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var foreign []string
	for _, e := range entries {
		// macOS's Finder leaves a .DS_Store in a directory it shows: not
		// deox's, but no sign the root is anything but a cache.
		if !slices.Contains(CacheEntries, e.Name()) && e.Name() != ".DS_Store" {
			foreign = append(foreign, e.Name())
		}
	}
	return foreign, nil
}

// AdoptCache tags dir when it is trusted (cacheRefused), has no tag, and
// is empty or holds only what deox makes: a new root, or a cache from
// before the tag. A tag never makes a root trusted; it only says deox
// clean may empty it.
func AdoptCache(dir string) {
	if cacheTagged(dir) || cacheRefused(dir) != "" {
		return
	}
	if foreign, err := cacheForeign(dir); err == nil && len(foreign) == 0 {
		writeCacheTag(dir)
	}
}

// CleanRefusal says why deox clean leaves dir, "" when it may empty it
// or it is not there: it must be absolute (cacheRelative), the user's
// own as cleanOwnRefusal says, and tagged, or hold only what deox makes
// (cleanTagRefusal).
func CleanRefusal(dir string) string {
	if why := cacheRelative(dir); why != "" {
		return why
	}
	if why := cleanOwnRefusal(dir); why != "" {
		return why
	}
	return cleanTagRefusal(dir)
}

// cleanTagRefusal says why deox clean leaves dir for what it holds, ""
// when it holds the tag, or nothing deox does not make: a project or a
// home set as DEOX_CACHE holds other things, and its own bin or run is
// not deox's to remove (#2221). What it cannot tell is a directory that
// holds only a bin, a run or other names of deox's own: that is taken
// for a cache.
func cleanTagRefusal(dir string) string {
	if _, err := os.Lstat(dir); err != nil || cacheTagged(dir) {
		return ""
	}
	foreign, err := cacheForeign(dir)
	if err != nil {
		return fmt.Sprintf("its entries cannot be read: %v", err)
	}
	if len(foreign) == 0 {
		return ""
	}
	const after = "; if it is deox's cache, remove those and deox takes it as its own again, else remove what deox made in it by hand"
	if slices.Contains(foreign, CacheTag) {
		// Another tool's tag, or one of deox's cut short.
		return fmt.Sprintf("its %s is not one deox wrote%s", CacheTag, after)
	}
	if len(foreign) > 3 {
		foreign = append(foreign[:3], "…")
	}
	return fmt.Sprintf("it has no %s and holds %s, which deox does not make%s", CacheTag, strings.Join(foreign, ", "), after)
}
