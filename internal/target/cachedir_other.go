//go:build !unix

package target

// cacheRefused trusts every directory off unix: Windows's
// %LocalAppData% and temporary directory are the user's own, and its
// owner and mode are not Unix's.
func cacheRefused(dir string) string { return "" }

// CleanRefusal lets deox clean empty every place off unix.
func CleanRefusal(dir string) string { return "" }
