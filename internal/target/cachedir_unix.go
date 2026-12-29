//go:build unix

package target

import (
	"os"
	"path/filepath"
	"syscall"
)

// cacheRefused says why the directory at dir is not trusted as a
// cache, "" when it is: it must be this user's own (cacheOwn) and
// writable by no one else (cacheTrust).
func cacheRefused(dir string) string {
	why, st := cacheOwn(dir)
	if why != "" || st == nil {
		return why
	}
	return cacheTrust(dir, ownerOf(st), st.Mode(), os.Getuid())
}

// cleanOwnRefusal says why deox clean leaves dir for what it is, ""
// when it may empty it or it is not there: dir must be a real
// directory this user owns, not a link, whatever its mode
// (cleanRefusal). A cache of the user's own refused for its mode alone
// is emptied as any (#2215).
func cleanOwnRefusal(dir string) string {
	lst, err := os.Lstat(dir)
	if err != nil {
		return ""
	}
	return cleanRefusal(lst.Mode()&os.ModeSymlink != 0, lst.IsDir(), ownerOf(lst), os.Getuid())
}

// cacheOwn says why dir is not this user's own as a cache
// (cacheOwnership), "" when it is or is not there, with what it
// resolves to.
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

// makeCacheDir makes the cache root dir with mode perm, its parents as
// MkdirAll does, without following a link put at its name meanwhile
// (#2221): the root with a call that fails on a name that is there, and
// its mode, which the umask cut, set through the directory opened
// without following a link. A name taken meanwhile is left to
// cacheRefused, which says whose it is; a root swapped for a link
// after it was made is not chmod'ed, and judged the same way. An error
// is returned only when the root could not be made.
func makeCacheDir(dir string, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dir), perm); err != nil {
		return err
	}
	if err := os.Mkdir(dir, perm); err != nil {
		if os.IsExist(err) {
			return nil
		}
		return err
	}
	cacheWindow("made", dir)
	// From here on, whatever fails, the root was made: what is at its
	// name now is cacheRefused's to judge. A directory another user put
	// there meanwhile cannot be chmod'ed by this user, and is refused
	// as theirs, not trusted for the error (#2238).
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.IsDir() {
		f.Chmod(perm)
	}
	return nil
}
