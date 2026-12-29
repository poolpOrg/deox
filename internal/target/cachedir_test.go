package target

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestCacheDir: the cache directory's rule, with $DEOX_CACHE unset and
// $HOME set, as on a Mac where the system's cache directory
// (~/Library/Caches) is another place.
func TestCacheDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DEOX_CACHE", "/elsewhere/cache")
	if d := CacheDir(); d != "/elsewhere/cache" {
		t.Errorf("with $DEOX_CACHE, the cache is %s", d)
	}
	t.Setenv("DEOX_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "xdg"))
	if d, want := CacheDir(), filepath.Join(home, "xdg", "deox"); d != want {
		t.Errorf("with $XDG_CACHE_HOME, the cache is %s, want %s", d, want)
	}
	t.Setenv("XDG_CACHE_HOME", "")
	if runtime.GOOS != "windows" {
		if d, want := CacheDir(), filepath.Join(home, ".cache", "deox"); d != want {
			t.Errorf("with neither, the cache is %s, want %s", d, want)
		}
	}
}

// TestOneCacheRule: the place of deox's caches is read in one function,
// CacheDir, and nowhere else in the commands and libraries: a cache
// that read $DEOX_CACHE and fell back to os.UserCacheDir on its own
// (the test runner's runtimes, the xcrun shim's answers) went to
// ~/Library/Caches/deox on a Mac, where neither `deox env` nor `deox
// clean` looks (#2213). The fetched modules' place, checker.CacheRoot,
// goes through ModuleCacheRoot since #2215. The check is by text, in cmd/ and
// internal/'s Go outside tests: a read through os.LookupEnv or a named
// constant, or in tools/, would pass it.
func TestOneCacheRule(t *testing.T) {
	allowed := map[string]bool{
		filepath.Join("internal", "target", "cachedir.go"): true,
	}
	root := filepath.Join("..", "..")
	var found []string
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			if allowed[rel] {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 1<<20), 1<<24)
			for n := 1; sc.Scan(); n++ {
				line := sc.Text()
				if strings.Contains(line, `Getenv("DEOX_CACHE")`) || strings.Contains(line, "os.UserCacheDir()") {
					found = append(found, rel+":"+strconv.Itoa(n))
				}
			}
			return sc.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range found {
		t.Errorf("%s reads the cache's place itself: use target.CacheDir", at)
	}
}

// TestShimAnswersInTheCache: the xcrun shim's answers are kept under
// CacheDir with $DEOX_CACHE unset, where `deox clean` removes them.
func TestShimAnswersInTheCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DEOX_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", "")
	f := shimCacheFile("k")
	if want := filepath.Join(CacheDir(), "shim"); filepath.Dir(f) != want {
		t.Errorf("the shim's answers are kept in %s, want %s", filepath.Dir(f), want)
	}
}

// TestCacheTrust: a cache directory is trusted when this user owns it
// and no one else can write into it, its group no more than the
// others, whatever that group is: a primary group need not be the
// user's alone (#2215). The reason names the fix.
func TestCacheTrust(t *testing.T) {
	const me, other = 1000, 1001
	for _, c := range []struct {
		owner uint32
		mode  os.FileMode
		why   string // a part of the reason, "" when trusted
	}{
		{me, 0o755, ""},
		{me, 0o700, ""},
		{me, 0o750, ""},
		{me, 0o775, "its group can write"},
		{me, 0o770, "its group can write"},
		{me, 0o777, "every user can write"},
		{me, 0o1777, "every user can write"},
		{other, 0o700, "owned by uid 1001"},
	} {
		why := cacheTrust("/c", c.owner, c.mode, me)
		if (why == "") != (c.why == "") || !strings.Contains(why, c.why) {
			t.Errorf("owner %d, mode %o: %q, want %q", c.owner, c.mode, why, c.why)
		}
		if c.why != "" && c.owner == me && !strings.Contains(why, "chmod go-w /c") {
			t.Errorf("mode %o: the reason does not give the fix: %q", c.mode, why)
		}
	}
}

// TestCacheWithNoHome: with no $DEOX_CACHE, $XDG_CACHE_HOME or home,
// the cache is a directory of this user's own in the temporary
// directory, made 0700, and not the one name every user shares
// (#2215). One another user made first, or that anyone can write into,
// is refused, said once, and nothing is cached in it: CacheDir is then
// a directory of this process alone.
func TestCacheWithNoHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("owner and mode are Unix's")
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("HOME", "")
	t.Setenv("DEOX_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", "")
	if _, err := os.UserHomeDir(); err == nil {
		t.Skip("a home directory without $HOME")
	}
	var warned strings.Builder
	saved := cacheWarn
	t.Cleanup(func() { cacheWarn = saved; forgetCacheWarnings() })
	cacheWarn = &warned
	forgetCacheWarnings()

	own := filepath.Join(tmp, "deox-cache-"+strconv.Itoa(os.Getuid()))
	if d := OwnCacheDir(); d != own {
		t.Fatalf("with no home, the cache is %q, want %s", d, own)
	}
	st, err := os.Stat(own)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o700 {
		t.Errorf("the per-user cache was made %o, want 700", st.Mode().Perm())
	}
	if CacheDir() != own || ModuleCacheRoot() != own {
		t.Errorf("CacheDir %s and ModuleCacheRoot %s, want %s for both", CacheDir(), ModuleCacheRoot(), own)
	}
	if warned.Len() != 0 {
		t.Errorf("a cache made where there was none was warned of: %s", warned.String())
	}

	// Anyone can write into it now, as when another user made it first.
	if err := os.Chmod(own, 0o777); err != nil {
		t.Fatal(err)
	}
	if d := OwnCacheDir(); d != "" {
		t.Errorf("a cache anyone can write into is kept in: %s", d)
	}
	process := CacheDir()
	if process == own || process == "" || !strings.HasPrefix(process, tmp) {
		t.Errorf("with the per-user cache refused, CacheDir is %q, want a directory of this process's in %s", process, tmp)
	}
	if again := CacheDir(); again != process {
		t.Errorf("the process's cache moved: %s, then %s", process, again)
	}
	if d := ModuleCacheRoot(); d != process {
		t.Errorf("the modules go to %s, want the process's cache %s", d, process)
	}
	if shimCacheFile("k") != "" {
		t.Errorf("the shim's answers are kept with the per-user cache refused")
	}
	if n := strings.Count(warned.String(), "not caching in "+own+":"); n != 1 {
		t.Errorf("the refused cache was named %d times, want once:\n%s", n, warned.String())
	}
	RemoveProcessCache()
	if _, err := os.Stat(process); !os.IsNotExist(err) {
		t.Errorf("the process's cache is still there after RemoveProcessCache: %v", err)
	}
}

// TestCacheLinks: a link to a directory of the user's own is that
// directory; a link to nothing is refused, since the cache would be
// made where the link's owner chose.
func TestCacheLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("owner and mode are Unix's")
	}
	var warned strings.Builder
	saved := cacheWarn
	t.Cleanup(func() { cacheWarn = saved; forgetCacheWarnings() })
	cacheWarn = &warned
	forgetCacheWarnings()
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEOX_CACHE", link)
	if d := OwnCacheDir(); d != link {
		t.Errorf("a link to a directory of the user's own is refused: %q, %s", d, warned.String())
	}
	dangling := filepath.Join(base, "dangling")
	if err := os.Symlink(filepath.Join(base, "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEOX_CACHE", dangling)
	if d := OwnCacheDir(); d != "" {
		t.Errorf("a link to nothing is kept as the cache: %s", d)
	}
	if _, err := os.Stat(filepath.Join(base, "nowhere")); err == nil {
		t.Errorf("the cache was made where a link to nothing pointed")
	}
}

// TestCacheRefusedFromTheEnvironment: $DEOX_CACHE and the home cache
// are held to the same rule: one anyone can write into is refused and
// said, once; one that is not there is made, and nothing is said.
func TestCacheRefusedFromTheEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("owner and mode are Unix's")
	}
	t.Setenv("TMPDIR", t.TempDir())
	var warned strings.Builder
	saved := cacheWarn
	t.Cleanup(func() { cacheWarn = saved; forgetCacheWarnings(); RemoveProcessCache() })
	cacheWarn = &warned
	forgetCacheWarnings()

	open := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(open, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEOX_CACHE", open)
	if d := OwnCacheDir(); d != "" {
		t.Errorf("$DEOX_CACHE that anyone can write into is kept in: %s", d)
	}
	OwnCacheDir()
	if n := strings.Count(warned.String(), "not caching in "+open+":"); n != 1 {
		t.Errorf("the refused $DEOX_CACHE was named %d times, want once:\n%s", n, warned.String())
	}

	home := t.TempDir()
	t.Setenv("DEOX_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", home)
	warned.Reset()
	want := filepath.Join(home, ".cache", "deox")
	if d := OwnCacheDir(); d != want {
		t.Errorf("the home cache, not there yet, is %q, want %s", d, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Errorf("the home cache was not made: %v", err)
	}
	if warned.Len() != 0 {
		t.Errorf("a home cache made where there was none was warned of: %s", warned.String())
	}
	if st, err := os.Stat(want); err == nil && st.Mode().Perm() != 0o700 {
		t.Errorf("the home cache was made %o, want 700 whatever the umask", st.Mode().Perm())
	}
	// Writable by its group only, the user's own or not: refused, with
	// the command that fixes it.
	if err := os.Chmod(want, 0o775); err != nil {
		t.Fatal(err)
	}
	if d := OwnCacheDir(); d != "" {
		t.Errorf("a home cache its group can write into is kept in: %s", d)
	}
	if !strings.Contains(warned.String(), "chmod go-w "+want) {
		t.Errorf("the warning does not give the fix:\n%s", warned.String())
	}
	if CachePlace() != want {
		t.Errorf("CachePlace is %s, want the refused %s, which deox env names", CachePlace(), want)
	}
	if err := os.Chmod(want, 0o777); err != nil {
		t.Fatal(err)
	}
	if d := OwnCacheDir(); d != "" {
		t.Errorf("a home cache anyone can write into is kept in: %s", d)
	}
}

// TestCacheOwnership: what deox clean empties must be this user's own,
// whatever its mode: a link another user owns, as at the no-home name
// in the temporary directory pointing into this user's files, is not,
// nor is a link to nothing, a file, or another user's directory (#2215).
func TestCacheOwnership(t *testing.T) {
	const me, other = 1000, 1001
	for _, c := range []struct {
		isLink          bool
		linkOwner       uint32
		resolved, isDir bool
		owner           uint32
		why             string
	}{
		{false, me, true, true, me, ""},
		{true, me, true, true, me, ""},
		{true, other, true, true, me, "a link owned by uid 1001"},
		{true, me, false, false, 0, "a link to nothing"},
		{false, me, true, false, me, "not a directory"},
		{false, other, true, true, other, "owned by uid 1001"},
		{true, me, true, true, other, "owned by uid 1001"},
	} {
		why := cacheOwnership(c.isLink, c.linkOwner, c.resolved, c.isDir, c.owner, me)
		if (why == "") != (c.why == "") || !strings.Contains(why, c.why) {
			t.Errorf("%+v: %q, want %q", c, why, c.why)
		}
	}
}

// TestCleanable: deox clean empties its place only when it is a real
// directory this user owns, refused for its mode or not: not a link,
// even one of the user's own (it could lead anywhere), nor another
// user's directory, nor a file (#2215).
func TestCleanable(t *testing.T) {
	const me, other = 1000, 1001
	for _, c := range []struct {
		isLink, isDir bool
		owner         uint32
		why           string
	}{
		{false, true, me, ""},
		{true, true, me, "a link"},
		{true, false, other, "a link"},
		{false, false, me, "not a directory"},
		{false, true, other, "owned by uid 1001"},
	} {
		why := cleanRefusal(c.isLink, c.isDir, c.owner, me)
		if (why == "") != (c.why == "") || !strings.Contains(why, c.why) {
			t.Errorf("%+v: %q, want %q", c, why, c.why)
		}
	}
}
