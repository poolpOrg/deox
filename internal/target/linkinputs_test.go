package target

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLinkInputs: LinkInputs finds each -l as its system's linker does
// (#2475): along -L in order, then $LIBRARY_PATH, then the compiler's
// directories; in a directory a shared library before a static one, and
// the static one alone under -static or after -Wl,-Bstatic until
// -Wl,-Bdynamic; -l:FILE by its name; darwin's and windows' names; an
// archive by its size and times and a shared library by its path; an
// archive named by its path; and a library not found named so.
func TestLinkInputs(t *testing.T) {
	root := t.TempDir()
	touch := func(rel, text string) string {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b, sys, lp := filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "sys"), filepath.Join(root, "lp")
	touch("b/libx.a", "x")
	touch("b/libx.so", "x")
	touch("sys/liby.a", "y")
	touch("lp/libz.a", "z")
	touch("b/libw.so.1", "w")
	touch("a/libd.tbd", "d")
	touch("a/libd.a", "d")
	touch("a/libp.dll.a", "p")
	touch("a/libp.a", "p")
	file := touch("own.a", "o")
	t.Setenv("LIBRARY_PATH", lp)
	in := func(args []string, goos string) string {
		return LinkInputs(args, []string{sys}, goos)
	}
	has := func(got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Errorf("LinkInputs gave %q, which lacks %q", got, want)
		}
	}
	// A shared library first, by its path alone.
	has(in([]string{"-L", a, "-L" + b, "-lx"}, "linux"), "-lx "+filepath.Join(b, "libx.so")+"\x00")
	// -static, and -Bstatic until -Bdynamic: the archive, by its times.
	got := in([]string{"-L" + b, "-static", "-lx"}, "linux")
	has(got, "-lx "+filepath.Join(b, "libx.a")+" 1 ")
	got = in([]string{"-L" + b, "-Wl,-Bstatic", "-lx", "-Wl,-Bdynamic", "-lx"}, "linux")
	has(got, "-lx "+filepath.Join(b, "libx.a")+" 1 ")
	has(got, "-lx "+filepath.Join(b, "libx.so")+"\x00")
	// The compiler's directories after -L, $LIBRARY_PATH's before them.
	has(in([]string{"-ly", "-lz"}, "linux"), "-ly "+filepath.Join(sys, "liby.a"))
	has(in([]string{"-lz"}, "linux"), "-lz "+filepath.Join(lp, "libz.a"))
	// -l:FILE by its name; a library not found; an archive by its path.
	has(in([]string{"-L" + b, "-l:libw.so.1"}, "linux"), "-l:libw.so.1 "+filepath.Join(b, "libw.so.1"))
	has(in([]string{"-lnone"}, "linux"), "-lnone not found")
	has(in([]string{file}, "linux"), "file "+file+" 1 ")
	// darwin's .tbd before .a in a directory; windows' import library.
	has(in([]string{"-L" + a, "-ld"}, "darwin"), "-ld "+filepath.Join(a, "libd.tbd"))
	has(in([]string{"-L" + a, "-lp"}, "windows"), "-lp "+filepath.Join(a, "libp.dll.a")+" 1 ")
	has(in([]string{"-L" + a, "-Wl,-Bstatic", "-lp"}, "windows"), "-lp "+filepath.Join(a, "libp.a")+" 1 ")
	// Put ahead along -L, a library is another: the key changes.
	before := in([]string{"-L" + a, "-L" + b, "-static", "-lx"}, "linux")
	touch("a/libx.a", "X")
	if after := in([]string{"-L" + a, "-L" + b, "-static", "-lx"}, "linux"); after == before || !strings.Contains(after, filepath.Join(a, "libx.a")) {
		t.Errorf("an archive put ahead along -L gives %q, before %q", after, before)
	}
	// Rewritten in place, its size and time kept: its change time moves.
	x := filepath.Join(a, "libx.a")
	st, _ := os.Stat(x)
	before = in([]string{"-L" + a, "-static", "-lx"}, "linux")
	touch("a/libx.a", "Y")
	os.Chtimes(x, st.ModTime(), st.ModTime())
	if _, ok := changeTime(st); ok {
		if after := in([]string{"-L" + a, "-static", "-lx"}, "linux"); after == before {
			t.Errorf("an archive rewritten in place, its size and time kept, keeps its identity %q", after)
		}
	}
}

// TestSearchDirs reads -print-search-dirs' libraries line.
func TestSearchDirs(t *testing.T) {
	sep := string(filepath.ListSeparator)
	out := "install: /usr/lib/gcc/x/16/\nprograms: =/usr/bin\nlibraries: =/usr/lib/gcc/x/16/" + sep + "/usr/lib/gcc/x/16/../../../../lib/" + sep + "/lib\n"
	got := SearchDirs(out)
	want := []string{"/usr/lib/gcc/x/16", "/usr/lib", "/lib"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("SearchDirs = %q, want %q", got, want)
	}
}
