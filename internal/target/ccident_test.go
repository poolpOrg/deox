package target

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestRuntimeObjectKeyByCompiler holds the cached runtime's key to which
// compiler `cc` is, not to its name: two programs both called cc, one
// on PATH after the other, as gcc and clang are when cc is switched,
// give two keys; one found twice gives one; and one replaced where it
// lies, as an upgrade replaces it, gives a new one. A key by the name
// alone had a run with clang as cc link gcc's cached object.
func TestRuntimeObjectKeyByCompiler(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake compilers are shell scripts")
	}
	// The process goes on with the real compilers, not the fakes.
	t.Cleanup(ForgetCCIdentities)
	mk := func(version string) string {
		dir := t.TempDir()
		script := "#!/bin/sh\necho '" + version + "'\n"
		if err := os.WriteFile(filepath.Join(dir, "cc"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	gcc, clang := mk("cc (Ubuntu 13.3.0-6ubuntu2~24.04.1) 13.3.0"), mk("Ubuntu clang version 18.1.3 (1ubuntu1)")
	key := func(dir string) string {
		t.Setenv("PATH", dir)
		ForgetCCIdentities() // a new process, as each run is
		return RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt")
	}
	a, b, a2 := key(gcc), key(clang), key(gcc)
	if a == b {
		t.Errorf("gcc and clang, both cc, have one key: %s", a)
	}
	if a != a2 {
		t.Errorf("one compiler has two keys: %s and %s", a, a2)
	}
	// An upgrade: the same path, another file.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(gcc, "cc"), later, later); err != nil {
		t.Fatal(err)
	}
	if a3 := key(gcc); a3 == a {
		t.Errorf("a compiler replaced where it lies keeps its key: %s", a)
	}
	// Within one process, as a long REPL session: the file replaced, and
	// then the link switched, between two calls with nothing forgotten.
	t.Setenv("PATH", gcc)
	ForgetCCIdentities()
	first := RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt")
	if err := os.WriteFile(filepath.Join(gcc, "cc"), []byte("#!/bin/sh\necho 'cc (GCC) 14.2.0, a longer line'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if again := RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt"); again == first {
		t.Errorf("a compiler replaced during the process keeps its key")
	}
	alt := t.TempDir()
	if err := os.Symlink(filepath.Join(gcc, "cc"), filepath.Join(alt, "cc")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", alt)
	ForgetCCIdentities()
	viaGcc := RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt")
	if err := os.Remove(filepath.Join(alt, "cc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(clang, "cc"), filepath.Join(alt, "cc")); err != nil {
		t.Fatal(err)
	}
	if viaClang := RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt"); viaClang == viaGcc {
		t.Errorf("a link switched to another compiler during the process keeps its key, as an alternative switched would")
	}
	// A link to a compiler is that compiler.
	linked := t.TempDir()
	if err := os.Symlink(filepath.Join(clang, "cc"), filepath.Join(linked, "cc")); err != nil {
		t.Fatal(err)
	}
	if l := key(linked); l != b {
		t.Errorf("a link to clang is not clang: %s, want %s", l, b)
	}
	t.Setenv("PATH", gcc)
	if id := CCIdentity("no-such-compiler-here"); id != "no-such-compiler-here" {
		t.Errorf("a compiler not found is %q, want its name", id)
	}
}

// fakeXcrun writes a stand-in for macOS's xcrun shim into dir: `xcrun
// --find TOOL` prints the path in dir/to, which the test changes as
// xcode-select or an Xcode upgrade changes what the shim runs, and any
// other call (`xcrun [--sdk S] TOOL ARGS...`) runs that file with ARGS.
// Each call is logged a line in dir/log.
func fakeXcrun(t *testing.T, dir, to string) {
	t.Helper()
	script := "#!/bin/sh\nPATH=/usr/bin:/bin\necho \"$*\" >> '" + filepath.Join(dir, "log") + "'\n" +
		"if [ \"$1\" = --find ]; then cat '" + filepath.Join(dir, "to") + "'; exit; fi\n" +
		"while [ \"$1\" = --sdk ]; do shift 2; done\nshift\n" +
		"exec \"$(cat '" + filepath.Join(dir, "to") + "')\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "xcrun"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	pointXcrun(t, dir, to)
}

// pointXcrun has the stand-in xcrun in dir run to from now on.
func pointXcrun(t *testing.T, dir, to string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "to"), []byte(to+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// xcrunFinds counts the stand-in's --find calls so far.
func xcrunFinds(t *testing.T, dir string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "log"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "--find ") {
			n++
		}
	}
	return n
}

// TestCCIdentityBehindTheShim: on macOS the compiler deox names is a
// shim, xcrun or /usr/bin/cc, which runs the clang that xcode-select,
// $DEVELOPER_DIR or an upgrade of Xcode chose; the runtime caches'
// keys hold that clang too, not the shim alone, which stays the same
// file whichever clang it runs (#2205). The shim is asked which clang
// once a process, and a compiler that is no shim is never run.
func TestCCIdentityBehindTheShim(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in shim is a shell script")
	}
	t.Cleanup(ForgetCCIdentities)
	tools := t.TempDir()
	clang16, clang17 := filepath.Join(tools, "clang16"), filepath.Join(tools, "clang17")
	for _, c := range []string{clang16, clang17} {
		if err := os.WriteFile(c, []byte("#!/bin/sh\necho "+filepath.Base(c)+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	shim := t.TempDir()
	fakeXcrun(t, shim, clang16)
	t.Setenv("PATH", shim)
	flags := []string{"--sdk", "iphonesimulator", "clang", "--target=arm64-apple-ios17.0-simulator"}
	key := func() string { return RuntimeObjectKey("xcrun", flags, "h", "rt") }

	ForgetCCIdentities()
	first := key()
	for i := 0; i < 5; i++ {
		if again := key(); again != first {
			t.Fatalf("one shim running one clang has two keys")
		}
	}
	if n := xcrunFinds(t, shim); n != 1 {
		t.Errorf("six keys in one process asked the shim %d times, want 1", n)
	}
	// Another Xcode selected: the shim is the same file, its clang is not.
	pointXcrun(t, shim, clang17)
	ForgetCCIdentities() // a new process, as each run is
	if other := key(); other == first {
		t.Errorf("the shim running another clang keeps its key: an object of the old clang would be linked with the new one's")
	}
	// The clang it runs upgraded where it lies, within the process.
	pointXcrun(t, shim, clang16)
	ForgetCCIdentities()
	before := key()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(clang16, later, later); err != nil {
		t.Fatal(err)
	}
	if after := key(); after == before {
		t.Errorf("the clang behind the shim replaced where it lies keeps its key")
	}
	// $DEVELOPER_DIR chooses another Xcode within the process: asked again.
	finds := xcrunFinds(t, shim)
	t.Setenv("DEVELOPER_DIR", "/Applications/Xcode-beta.app/Contents/Developer")
	key()
	if n := xcrunFinds(t, shim); n != finds+1 {
		t.Errorf("a new $DEVELOPER_DIR asked the shim %d times, want 1", n-finds)
	}

	// /usr/bin/cc is a shim too on macOS: a compiler of that name in the
	// shims' directory is asked through the xcrun beside it.
	saved := shimDir
	t.Cleanup(func() { shimDir = saved })
	shimDir = shim
	if err := os.WriteFile(filepath.Join(shim, "cc"), []byte("#!/bin/sh\nexec '"+filepath.Join(shim, "xcrun")+"' cc \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pointXcrun(t, shim, clang16)
	ForgetCCIdentities()
	viaCC16 := RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt")
	pointXcrun(t, shim, clang17)
	ForgetCCIdentities()
	if viaCC17 := RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt"); viaCC17 == viaCC16 {
		t.Errorf("the shims' cc running another clang keeps its key")
	}
	// A link to that shim from elsewhere, as a /usr/local/bin/cc to
	// /usr/bin/clang, is the shim.
	linked := t.TempDir()
	if err := os.Symlink(filepath.Join(shim, "cc"), filepath.Join(linked, "cc")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", linked)
	pointXcrun(t, shim, clang16)
	ForgetCCIdentities()
	viaLink16 := RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt")
	pointXcrun(t, shim, clang17)
	ForgetCCIdentities()
	if viaLink17 := RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt"); viaLink17 == viaLink16 {
		t.Errorf("a link to the shims' cc running another clang keeps its key")
	}
	t.Setenv("PATH", shim)

	// A compiler that is no shim is not run for its key: a cc that logs
	// when it runs, keyed ten times, logs nothing.
	plain := t.TempDir()
	ran := filepath.Join(plain, "ran")
	if err := os.WriteFile(filepath.Join(plain, "cc"), []byte("#!/bin/sh\necho ran >> '"+ran+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	shimDir = ""
	t.Setenv("PATH", plain)
	ForgetCCIdentities()
	for i := 0; i < 10; i++ {
		RuntimeObjectKey("cc", []string{"-O2"}, "h", "rt")
	}
	if _, err := os.Stat(ran); err == nil {
		t.Errorf("a compiler that is no shim was run for its key")
	}
}
