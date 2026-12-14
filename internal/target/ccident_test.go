package target

import (
	"os"
	"path/filepath"
	"runtime"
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
