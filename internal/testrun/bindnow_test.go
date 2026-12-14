package testrun

import (
	"debug/elf"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestBindNow checks, on Linux, that the binaries deox test links bind
// every symbol at start-up, as deox build's do (target.LDFlags): the
// test binary, which the benchmarks run in too, under both backends
// and both build modes, and the fuzzing binary. Bound lazily, the
// dynamic linker's resolver saves the vector registers about 4 KB under
// the first call into each libc function, a secret's words among them,
// past the scrub's reach (#1510).
func TestBindNow(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a package's tests five times")
	}
	if runtime.GOOS != "linux" {
		t.Skip("reads ELF executables of this machine")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	pkg := t.TempDir()
	const src = "@test fn passes() {\n    assert(1 + 1 == 2)\n}\n\n@fuzz fn never_panics(data: string) {\n    let _ = data.len()\n}\n"
	if err := os.WriteFile(filepath.Join(pkg, "bind_test.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	// The C compiler, through a script that keeps a copy of each
	// executable it links: the runner removes its own when it is done.
	keep := t.TempDir()
	cc := filepath.Join(t.TempDir(), "cc")
	script := "#!/bin/sh\n" + shellQuote(hostCC()) + ` "$@" || exit
prev=
for a; do
	if [ "$prev" = -o ]; then
		case "$a" in
		*.o) ;;
		*) cp "$a" "$KEEP/$(basename "$a").$$" ;;
		esac
	fi
	prev=$a
done
`
	if err := os.WriteFile(cc, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KEEP", keep)
	t.Setenv("DEOX_TCC", "")
	check := func(t *testing.T, prefix string) {
		t.Helper()
		bins, _ := filepath.Glob(filepath.Join(keep, prefix+".*"))
		if len(bins) == 0 {
			t.Fatalf("no %s binary was linked", prefix)
		}
		for _, bin := range bins {
			if !bindsNow(t, bin) {
				t.Errorf("%s binds lazily: no BIND_NOW in its dynamic section", filepath.Base(bin))
			}
			os.Remove(bin)
		}
	}
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"fast", "release"} {
			t.Run(backend+"/"+mode, func(t *testing.T) {
				var out strings.Builder
				res, err := Run(Options{StdRoot: std, CC: cc, Timeout: 5 * time.Minute, Mode: mode, Backend: backend}, pkg, &out)
				if err != nil {
					t.Fatalf("%v\n%s", err, out.String())
				}
				if res.Failed != 0 || res.Passed == 0 {
					t.Fatalf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
				}
				check(t, "test")
			})
		}
	}
	t.Run("fuzz", func(t *testing.T) {
		var out strings.Builder
		if _, err := Run(Options{StdRoot: std, CC: cc, Timeout: 5 * time.Minute, Fuzz: "never_panics", FuzzTime: time.Second, FuzzCache: t.TempDir()}, pkg, &out); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		check(t, "fuzz")
	})
}

// bindsNow reports whether the ELF executable at path has its symbols
// bound at start-up: DF_BIND_NOW in DT_FLAGS or DF_1_NOW in DT_FLAGS_1.
// A static executable, with no dynamic section, has nothing to bind.
func bindsNow(t *testing.T, path string) bool {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Section(".dynamic") == nil {
		return true
	}
	if v, err := f.DynValue(elf.DT_FLAGS); err == nil && len(v) > 0 && v[0]&uint64(elf.DF_BIND_NOW) != 0 {
		return true
	}
	if v, err := f.DynValue(elf.DT_FLAGS_1); err == nil && len(v) > 0 && v[0]&uint64(elf.DF_1_NOW) != 0 {
		return true
	}
	return false
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
