//go:build !unix

package target

// cacheRefused trusts every directory off unix: Windows's
// %LocalAppData% and temporary directory are the user's own, and its
// owner and mode are not Unix's.
func cacheRefused(dir string) string { return "" }

// cleanOwnRefusal lets deox clean empty every place off unix, as far
// as its owner goes: what it holds is still asked (cleanTagRefusal).
func cleanOwnRefusal(dir string) string { return "" }
