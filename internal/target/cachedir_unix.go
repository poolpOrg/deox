//go:build unix

package target

import (
	"os"
	"syscall"
)

// cacheRefused says why the directory at dir is not trusted as a
// cache, "" when it is: it must be this user's own (CacheNotOwn) and
// writable by no one else (cacheTrust).
func cacheRefused(dir string) string {
	why, st := cacheOwn(dir)
	if why != "" || st == nil {
		return why
	}
	return cacheTrust(dir, ownerOf(st), st.Mode(), os.Getuid())
}

// CacheNotOwn says why dir is not this user's own directory, "" when it
// is or is not there: a link another user owns, a link to nothing, not
// a directory, or a directory another user owns. Its mode is not
// looked at: deox clean empties a cache of the user's own that the rule
// refuses for its mode alone, and nothing else (#2215).
func CacheNotOwn(dir string) string {
	why, _ := cacheOwn(dir)
	return why
}

// cacheOwn is CacheNotOwn, with what dir resolves to when it is the
// user's own.
func cacheOwn(dir string) (string, os.FileInfo) {
	lst, err := os.Lstat(dir)
	if err != nil {
		// Not there and not made: what uses it says why.
		return "", nil
	}
	isLink := lst.Mode()&os.ModeSymlink != 0
	st, err := os.Stat(dir)
	var owner uint32
	if st != nil {
		owner = ownerOf(st)
	}
	return cacheOwnership(isLink, ownerOf(lst), err == nil, err == nil && st.IsDir(), owner, os.Getuid()), st
}

func ownerOf(fi os.FileInfo) uint32 {
	if sys, ok := fi.Sys().(*syscall.Stat_t); ok {
		return sys.Uid
	}
	return 0
}
