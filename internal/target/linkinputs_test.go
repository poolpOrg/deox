package target

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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
		got, _ := LinkInputs(args, []string{sys}, goos)
		return got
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
	if _, complete := LinkInputs([]string{"-L" + b, "-lx", "-lnone"}, []string{sys}, "linux"); complete {
		t.Errorf("a -l not found leaves the inputs complete: its executable would be kept")
	}
	if _, complete := LinkInputs([]string{"-L" + b, "-lx"}, []string{sys}, "linux"); !complete {
		t.Errorf("every -l found, the inputs are not complete")
	}
	// -Xlinker -Bstatic as -Wl,-Bstatic; an object named by its path.
	has(in([]string{"-L" + b, "-Xlinker", "-Bstatic", "-lx"}, "linux"), "-lx "+filepath.Join(b, "libx.a")+" 1 ")
	obj := touch("own.o", "o")
	has(in([]string{obj}, "linux"), "file "+obj+" 1 ")
	// What the driver passes to the linker as it is (gpu's review): a
	// directory as -Wl,-L,dir, -Wl,-Ldir, -Xlinker -L -Xlinker dir and
	// --library-path=, and a -l inside a -Wl, list, its toggles in order.
	for _, args := range [][]string{
		{"-Wl,-L," + b, "-static", "-lx"},
		{"-Wl,-L" + b, "-static", "-lx"},
		{"-Xlinker", "-L", "-Xlinker", b, "-static", "-lx"},
		{"-Wl,--library-path=" + b, "-static", "-lx"},
	} {
		got, complete := LinkInputs(args, []string{sys}, "linux")
		if !complete || !strings.Contains(got, "-lx "+filepath.Join(b, "libx.a")+" 1 ") {
			t.Errorf("LinkInputs(%q) = %q (complete %v), want b's libx.a", args, got, complete)
		}
	}
	got = in([]string{"-L" + b, "-Wl,-Bstatic,-lx,-Bdynamic", "-lx"}, "linux")
	has(got, "-lx "+filepath.Join(b, "libx.a")+" 1 ")
	has(got, "-lx "+filepath.Join(b, "libx.so")+"\x00")
	// A response file, the driver's or the linker's, may hold a -l the
	// search never sees: not modelled, so not complete (gpu's review).
	rsp := touch("ld.rsp", "-lx\n")
	for _, args := range [][]string{{"@" + rsp}, {"-Wl,@" + rsp}} {
		if _, complete := LinkInputs(args, []string{sys}, "linux"); complete {
			t.Errorf("LinkInputs(%q) is complete, though the response file is not read", args)
		}
	}
	// A shared library by its path; a Windows object.
	has(in([]string{filepath.Join(b, "libw.so.1")}, "linux"), "file "+filepath.Join(b, "libw.so.1")+"\x00")
	wobj := touch("own.obj", "o")
	has(in([]string{wobj}, "windows"), "file "+wobj+" 1 ")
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

// TestLinkInputsLinkerScript: a shared library that is a GNU ld script,
// as glibc's libc.so and libm.so are, is held with what it names: an
// archive it names (libc_nonshared.a) rewritten in place changes the
// inputs, and a -l it names is found along the link's directories
// (rename's review of #2480).
func TestLinkInputsLinkerScript(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	nonshared := write("libq_nonshared.a", "a")
	write("libq.so.1", "\x7fELF")
	write("libr.so", "\x7fELF")
	write("libq.so", "/* GNU ld script */\nOUTPUT_FORMAT(elf64-x86-64)\nGROUP ( "+filepath.Join(dir, "libq.so.1")+" "+nonshared+" AS_NEEDED ( -lr ) )\n")
	args := []string{"-L" + dir, "-lq"}
	before, complete := LinkInputs(args, nil, "linux")
	if !complete || !strings.Contains(before, nonshared+" 1 ") || !strings.Contains(before, filepath.Join(dir, "libr.so")) || !strings.Contains(before, filepath.Join(dir, "libq.so.1")) {
		t.Fatalf("a linker script's members are not held: %q", before)
	}
	st, _ := os.Stat(nonshared)
	write("libq_nonshared.a", "b")
	os.Chtimes(nonshared, st.ModTime(), st.ModTime())
	if _, ok := changeTime(st); ok {
		if after, _ := LinkInputs(args, nil, "linux"); after == before {
			t.Errorf("an archive a linker script names, rewritten in place, keeps the inputs: %q", after)
		}
	}
}

// TestAbsLinkArgs: a relative -L directory and a file named by its path
// are made absolute against the directory the link runs in; the rest
// stays as written.
func TestAbsLinkArgs(t *testing.T) {
	got := AbsLinkArgs([]string{"-L", "lib", "-Llib2", "-L/abs", "own.a", "-lx", "-o", "out", "=sys"}, "/w")
	want := []string{"-L", "/w/lib", "-L/w/lib2", "-L/abs", "/w/own.a", "-lx", "-o", "out", "=sys"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("AbsLinkArgs = %q, want %q", got, want)
	}
}

// TestLinkerSearchDirs reads GNU ld's SEARCH_DIRs, a sysroot's "="
// prefix, and ld64's -v list.
func TestLinkerSearchDirs(t *testing.T) {
	gnu := `SEARCH_DIR("=/usr/x86_64-pc-linux-gnu/lib64"); SEARCH_DIR("/usr/local/lib");`
	if got := strings.Join(LinkerSearchDirs(gnu, "/sr"), " "); got != "/sr/usr/x86_64-pc-linux-gnu/lib64 /usr/local/lib" {
		t.Errorf("GNU ld: %q", got)
	}
	if got := strings.Join(LinkerSearchDirs(gnu, ""), " "); got != "/usr/x86_64-pc-linux-gnu/lib64 /usr/local/lib" {
		t.Errorf("GNU ld, no sysroot: %q", got)
	}
	ld64 := "@(#)PROGRAM:ld\nLibrary search paths:\n\t/usr/local/lib\n\t/sdk/usr/lib\nFramework search paths:\n\t/sdk/System/Library/Frameworks/\n"
	if got := strings.Join(LinkerSearchDirs(ld64, ""), " "); got != "/usr/local/lib /sdk/usr/lib" {
		t.Errorf("ld64: %q", got)
	}
}

// TestLinkInputsAgreesWithTheLinker holds the model to the linker it
// models, on the machine's own (each CI runner's: GNU ld, lld, ld64):
// a link of an archive along two -L directories, the system's math
// library and its threads, run with the linker's own trace (-Wl,-t),
// must have read every file LinkInputs found, or what a linker script
// it found names. A search rule that differs from the linker's is a red
// row here, where in a build it would key the wrong file (the leader's
// review of #2480).
func TestLinkInputsAgreesWithTheLinker(t *testing.T) {
	cc := HostCCEnv(OnPath)
	if _, err := exec.LookPath(cc); err != nil {
		t.Skipf("no %s", cc)
	}
	if _, err := exec.LookPath("ar"); err != nil {
		t.Skipf("no %s", "ar")
	}
	dir := t.TempDir()
	lib0, lib1 := filepath.Join(dir, "lib0"), filepath.Join(dir, "lib1")
	for _, d := range []string{lib0, lib1} {
		os.MkdirAll(d, 0o755)
	}
	run := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
	}
	os.WriteFile(filepath.Join(dir, "own.c"), []byte("int deox_own(void) { return 1; }\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "m.c"), []byte("int deox_own(void);\nint main(void) { return deox_own() - 1; }\n"), 0o644)
	run(cc, "-c", "-o", filepath.Join(dir, "own.o"), filepath.Join(dir, "own.c"))
	run("ar", "rcs", filepath.Join(lib1, "libdeoxown.a"), filepath.Join(dir, "own.o"))
	args := []string{"-L" + lib0, "-L" + lib1, "-ldeoxown", "-lm"}
	if goos := Host().Resolve().OS; goos != "darwin" && goos != "windows" {
		args = append(args, "-lpthread")
	}
	goos := Host().Resolve().OS
	sys, _ := LinkSearchDirs([]string{cc}, nil, goos)
	found := resolveLinks(args, sys, goos)
	cmd := exec.Command(cc, append(append([]string{"-o", filepath.Join(dir, "a.out"), filepath.Join(dir, "m.c")}, args...), "-Wl,-t")...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the link: %v\n%s", err, out)
	}
	read := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.TrimSpace(line)
		// "lib.a(member.o)" and lld's "lib.a(member.o)"; ld64 "[n] path".
		if i := strings.LastIndex(f, "("); i > 0 && strings.HasSuffix(f, ")") {
			f = f[:i]
		}
		if i := strings.Index(f, "] "); strings.HasPrefix(f, "[") && i > 0 {
			f = f[i+2:]
		}
		if f == "" {
			continue
		}
		read[canon(f)] = true
	}
	for _, in := range found {
		if in.path == "" {
			t.Errorf("%s: the link took it and LinkInputs found none (sys %q)", in.flag, sys)
			continue
		}
		if read[canon(in.path)] {
			continue
		}
		// A linker script: lld names what it read through it, not the
		// script, and a member under AS_NEEDED is read only when needed.
		ok := false
		members, _ := scriptMembers(in.path, linkDirs(args, sys), goos)
		for _, m := range members {
			ok = ok || read[canon(m)]
		}
		if !ok {
			t.Errorf("%s: LinkInputs found %s, which the linker did not read; it read:\n%s", in.flag, in.path, out)
		}
	}
}

// canon is a path as one file: cleaned, its links followed.
func canon(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// TestLinkInputsScriptBareMember: a linker script's member written as a
// bare file name is found as ld finds it, beside the script, and held
// by its times; one found nowhere, and a member -lNAME found nowhere,
// leave the inputs incomplete, so the executable is not kept (rename's
// review of #2480).
func TestLinkInputsScriptBareMember(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	nonshared := write("libq_nonshared.a", "a")
	write("libq.so.1", "\x7fELF")
	write("libq.so", "/* GNU ld script */\nOUTPUT_FORMAT(elf64-x86-64)\nGROUP ( libq.so.1 libq_nonshared.a )\n")
	args := []string{"-L" + dir, "-lq"}
	got, complete := LinkInputs(args, nil, "linux")
	if !complete || !strings.Contains(got, nonshared+" 1 ") {
		t.Fatalf("a bare member beside the script is not held: %q (complete %v)", got, complete)
	}
	os.Remove(nonshared)
	if _, complete := LinkInputs(args, nil, "linux"); complete {
		t.Errorf("a bare member found nowhere leaves the inputs complete")
	}
	write("libq_nonshared.a", "a")
	write("libq.so", "/* GNU ld script */\nGROUP ( libq.so.1 AS_NEEDED ( -lnowhere ) )\n")
	if _, complete := LinkInputs(args, nil, "linux"); complete {
		t.Errorf("a member -l found nowhere leaves the inputs complete")
	}
	// Only GROUP, INPUT and AS_NEEDED name members: OUTPUT_FORMAT's three
	// names, ENTRY's symbol, SEARCH_DIR's directory and TARGET's format
	// are none, and the inputs stay complete (rename's review of #2480).
	so1 := filepath.Join(dir, "libq.so.1")
	write("libq.so", "/* GNU ld script */\nOUTPUT_FORMAT(elf32-littlearm, elf32-bigarm, elf32-littlearm)\nOUTPUT_ARCH(arm)\nENTRY(_start)\nSEARCH_DIR(\"=/nowhere/lib\")\nTARGET(binary)\nGROUP ( libq.so.1 )\n")
	got, complete = LinkInputs(args, nil, "linux")
	if !complete {
		t.Fatalf("a script with OUTPUT_FORMAT's three names and ENTRY leaves the inputs incomplete: %q", got)
	}
	if !strings.Contains(got, so1) || strings.Contains(got, "nowhere") || strings.Contains(got, "_start") || strings.Contains(got, "bigarm") {
		t.Errorf("the script's members are not libq.so.1 alone: %q", got)
	}
}

// TestLinkSearchDirsLinkerSaid: on darwin a probe link whose -Wl,-v
// gives no "Library search paths:" block is said to be so (linkerSaid
// false), where the block's directories are read when it is there; on
// an ELF system no form is asked of the linker (the leader's review of
// #2480). The compiler is a stand-in script.
func TestLinkSearchDirsLinkerSaid(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the compiler stand-in is a shell script")
	}
	dir := t.TempDir()
	cc := filepath.Join(dir, "cc")
	script := "#!/bin/sh\ncase \" $* \" in\n*\" -print-search-dirs \"*) printf 'libraries: =/cc/lib\\n' ;;\n*\" -Wl,-v \"*) [ -n \"$SAY\" ] && printf 'Library search paths:\\n\\t/sdk/usr/lib\\nFramework search paths:\\n' >&2 ;;\nesac\nexit 0\n"
	if err := os.WriteFile(cc, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAY", "")
	if dirs, said := LinkSearchDirs([]string{cc}, nil, "darwin"); said {
		t.Errorf("darwin, no block: linkerSaid true, dirs %q", dirs)
	}
	if _, said := LinkSearchDirs([]string{cc}, nil, "linux"); !said {
		t.Errorf("linux: linkerSaid false, where no form is asked of GNU ld or lld")
	}
	t.Setenv("SAY", "1")
	dirs, said := LinkSearchDirs([]string{cc}, nil, "darwin")
	if !said || !slices.Contains(dirs, "/sdk/usr/lib") || !slices.Contains(dirs, "/cc/lib") {
		t.Errorf("darwin, the block: linkerSaid %v, dirs %q, want /cc/lib and /sdk/usr/lib", said, dirs)
	}
}
