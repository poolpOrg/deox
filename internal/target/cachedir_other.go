//go:build !unix

package target

import "os"

// cacheRefused trusts every directory off unix: Windows's
// %LocalAppData% and temporary directory are the user's own, and its
// owner and mode are not Unix's.
func cacheRefused(dir string) string { return "" }

// cleanOwnRefusal lets deox clean empty every place off unix, as far
// as its owner goes: what it holds is still asked (cleanTagRefusal).
func cleanOwnRefusal(dir string) string { return "" }

// makeCacheDir makes the cache root off unix, where a mode is only
// the read-only bit and the places are the user's own.
func makeCacheDir(dir string, perm os.FileMode) error {
	if err := os.MkdirAll(dir, perm); err != nil {
		return err
	}
	cacheWindow("made", dir)
	return os.Chmod(dir, perm)
}
