package target

import "os"

// PlaceCached puts tmp, a file written whole, into the cache at dst,
// where no entry replaces another: when dst is already there, it stays,
// and tmp is removed. Two builds that both missed an entry both compile
// it, and with -g their objects differ, by the build directories they
// name. A rename of the second over the first changed the file under a
// reader of it: ar opens a member, then takes its size from the name,
// and a shorter second object cut the first one's copy short, in an
// archive ar said it had written (#2415: "file too short" at the host's
// link). A hard link puts tmp in place only where nothing is. On a file
// system without hard links the entry is renamed into place, as it was
// before; an empty entry, which no compiler writes, is replaced too.
// On Windows the removal of tmp after the link fails while another
// process holds the entry open without sharing its deletion: the file
// is left beside the entry, unused, and the entry is as it should be.
// What the cache rewrites on purpose, the records read whole and the
// xcrun path found again, is renamed into place, not placed here.
func PlaceCached(tmp, dst string) error {
	err := linkFile(tmp, dst)
	if err == nil {
		os.Remove(tmp)
		return nil
	}
	if os.IsExist(err) {
		if st, serr := os.Stat(dst); serr == nil && st.Size() > 0 {
			os.Remove(tmp)
			return nil
		}
	}
	return os.Rename(tmp, dst)
}

// linkFile is os.Link, and a test's stand-in for a file system without
// hard links.
var linkFile = os.Link
