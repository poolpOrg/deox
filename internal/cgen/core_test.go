package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// coreUndefined are the symbols the core may leave to whatever it is
// linked with: its hooks, which the hosted half defines, and what a C
// compiler emits calls to on its own, the mem* functions and the
// helpers of 128-bit division.
var coreUndefined = map[string]bool{
	// The hooks.
	"dx_malloc": true, "dx_calloc": true, "dx_realloc": true, "dx_free": true, "dx_panic_cstr": true, "dx_current_roots": true,
	// The compiler's.
	"memcpy": true, "memmove": true, "memset": true, "memcmp": true, "memchr": true, "strlen": true,
	"__udivti3": true, "__umodti3": true, "__divti3": true, "__modti3": true,
}

// TestCoreIsFreestanding compiles the core of the runtime, deox_core.h
// and deox_core.c, alone, with -ffreestanding and no include path but
// the compiler's own: it must need nothing of a C library, so that a
// freestanding build can be made of it (docs/freestanding.md). Every C
// compiler this machine has is tried, and clang for arm64 as well, and
// what the object leaves undefined must be the core's hooks and what
// the compiler itself calls.
func TestCoreIsFreestanding(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"deox_core.h", "deox_core.c"} {
		data, err := runtimeFS.ReadFile("runtime/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	type build struct{ cc, target string }
	var builds []build
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err == nil {
			builds = append(builds, build{cc, ""})
		}
	}
	if _, err := exec.LookPath("clang"); err == nil {
		builds = append(builds, build{"clang", "aarch64-unknown-none"}, build{"clang", "x86_64-unknown-none"})
	}
	if len(builds) == 0 {
		t.Skip("no C compiler")
	}
	for _, b := range builds {
		name := b.cc
		if b.target != "" {
			name += "/" + b.target
		}
		t.Run(name, func(t *testing.T) {
			var args []string
			if b.target != "" {
				args = append(args, "--target="+b.target)
				// A clang built without that backend cannot be asked.
				probe := exec.Command(b.cc, "--target="+b.target, "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")
				probe.Stdin = strings.NewReader("int x;\n")
				if probe.Run() != nil {
					t.Skipf("%s cannot build for %s", b.cc, b.target)
				}
			}
			inc, err := exec.Command(b.cc, append(append([]string{}, args...), "-print-file-name=include")...).Output()
			if err != nil {
				t.Fatalf("%s has no include directory of its own: %v", b.cc, err)
			}
			obj := filepath.Join(dir, strings.NewReplacer("/", "_").Replace(name)+".o")
			args = append(args, "-std=gnu11", "-O1", "-ffreestanding", "-fno-stack-protector", "-nostdinc",
				"-isystem", strings.TrimSpace(string(inc)), "-Wall", "-Wno-unused-function", "-Werror",
				"-c", "-x", "c", "-include", filepath.Join(dir, "deox_core.h"), filepath.Join(dir, "deox_core.c"), "-o", obj)
			if out, err := exec.Command(b.cc, args...).CombinedOutput(); err != nil {
				t.Fatalf("the core does not compile freestanding: %v\n%s", err, out)
			}
			nm := "nm"
			if b.cc == "clang" {
				if p, err := exec.LookPath("llvm-nm"); err == nil {
					nm = p
				}
			}
			out, err := exec.Command(nm, "-u", obj).Output()
			if err != nil {
				t.Skipf("no nm to read the object with: %v", err)
			}
			var extra []string
			for _, line := range strings.Split(string(out), "\n") {
				f := strings.Fields(line)
				if len(f) == 0 {
					continue
				}
				sym := f[len(f)-1]
				if !coreUndefined[sym] {
					extra = append(extra, sym)
				}
			}
			sort.Strings(extra)
			if len(extra) > 0 {
				t.Errorf("the core calls what is neither a hook nor the compiler's: %s", strings.Join(extra, " "))
			}
		})
	}
}
