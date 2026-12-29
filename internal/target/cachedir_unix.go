//go:build unix

package target

import (
	"fmt"
	"os"
	"syscall"
)

// cacheRefused says why the directory at dir is not trusted as a
// cache (cacheTrust), "" when it is. A link is followed, when this
// user owns it: a link to a directory of the user's own is that
// directory. One another user owns could be pointed elsewhere at any
// time, and one to nothing would have the cache made where its owner
// chose.
func cacheRefused(dir string) string {
	lst, err := os.Lstat(dir)
	if err != nil {
		// Not there and not made: what uses it says why.
		return ""
	}
	if lst.Mode()&os.ModeSymlink != 0 {
		if sys, ok := lst.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
			return fmt.Sprintf("it is a link owned by uid %d, not this user (uid %d); set DEOX_CACHE to a directory of your own", sys.Uid, os.Getuid())
		}
	}
	st, err := os.Stat(dir)
	if err != nil {
		return "it is a link to nothing; set DEOX_CACHE to a directory of your own"
	}
	if !st.IsDir() {
		return "it is not a directory; set DEOX_CACHE to a directory of your own"
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return cacheTrust(dir, sys.Uid, st.Mode(), os.Getuid())
}
