package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	"dx_malloc": true, "dx_calloc": true, "dx_realloc": true, "dx_free": true, "dx_panic_cstr": true, "dx_current_roots": true, "dx_rt_wipe": true, "dx_cpu_probe": true, "dx_scrub_floor": true, "dx_scrub_slot": true,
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
// the compiler itself calls. Each compiler builds it once more with
// DX_NO_INT128 and __int128 made a name nothing declares, as a 32-bit
// target's compiler would (docs/targets.md, step 5).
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
	type build struct {
		cc, target string
		no128      bool
	}
	var builds []build
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err == nil {
			builds = append(builds, build{cc, "", false}, build{cc, "", true})
		}
	}
	if _, err := exec.LookPath("clang"); err == nil {
		builds = append(builds, build{"clang", "aarch64-unknown-none", false}, build{"clang", "x86_64-unknown-none", false})
	}
	if len(builds) == 0 {
		t.Skip("no C compiler")
	}
	for _, b := range builds {
		name := b.cc
		if b.target != "" {
			name += "/" + b.target
		}
		if b.no128 {
			name += "/no-int128"
		}
		t.Run(name, func(t *testing.T) {
			var args []string
			if b.no128 {
				args = append(args, no128Flags...)
			}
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
				// A Mach-O object, the host's on macOS, names every C
				// symbol with a leading underscore, and Apple's clang
				// lowers a memset of zeros to bzero.
				if runtime.GOOS == "darwin" && b.target == "" {
					sym = strings.TrimPrefix(sym, "_")
					if sym == "bzero" {
						continue
					}
				}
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

// listWipeHarness is a program over the core alone, with an allocator
// of its own behind the core's hooks that knows the size of every
// buffer and, when one is freed, counts the bytes still set in it. It
// grows a list of eight-byte elements, every byte set, from nothing to
// 1000 elements with dx_list_grow_wipe, as a List[Secret[u64]] grows,
// and prints how many buffers were freed, how many bytes in them were
// not zero, and whether the elements survived.
const listWipeHarness = `#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "deox_core.h"
#undef malloc
#undef calloc
#undef realloc
#undef free

static struct { void *p; size_t n; } live[64];
static int freed, set;

static void track(void *p, size_t n) {
	for (int i = 0; i < 64; i++) if (live[i].p == NULL) { live[i].p = p; live[i].n = n; return; }
	abort();
}
void *dx_malloc(size_t n) { void *p = malloc(n); track(p, n); return p; }
void *dx_calloc(size_t c, size_t n) { void *p = calloc(c, n); track(p, c * n); return p; }
void *dx_realloc(void *old, size_t n) { (void)old; (void)n; abort(); }
void dx_free(void *p) {
	if (p == NULL) return;
	for (int i = 0; i < 64; i++) {
		if (live[i].p != p) continue;
		const unsigned char *b = p;
		/* The header, before the items, holds a count and no secret. */
		for (size_t j = DX_LIST_HDR; j < live[i].n; j++) set += b[j] != 0;
		freed++;
		live[i].p = NULL;
		free(p);
		return;
	}
	abort();
}
void dx_rt_wipe(void *p, dx_size n) { memset(p, 0, n); }
uint64_t dx_cpu_probe(void) { return 0; }
uintptr_t dx_scrub_floor(uintptr_t sp) { (void)sp; return 0; }
uintptr_t *dx_scrub_slot(void) { static uintptr_t low; return &low; }
void dx_panic_cstr(const char *msg) { fprintf(stderr, "%s\n", msg); exit(2); }
dx_roots *dx_current_roots(void) { static dx_roots r; return &r; }

int main(void) {
	dx_list_raw l = { NULL, 0, 0 };
	for (uint64_t i = 0; i < 1000; i++) {
		if (l.len == l.cap) dx_list_grow_wipe(&l, sizeof(uint64_t));
		((uint64_t *)l.items)[l.len++] = ~i;
	}
	int ok = 1;
	for (uint64_t i = 0; i < 1000; i++) ok &= ((uint64_t *)l.items)[i] == ~i;
	printf("%d %d %d\n", freed, set, ok);
	return 0;
}
`

// TestListGrowWipes holds dx_list_grow_wipe, the growth of a List that
// holds secrets (docs/secrets.md, step 4), to its promise: each buffer
// it leaves is zero, its whole capacity, before it is freed, and the
// elements are all in the new one. A list of 1000 grows from 8 by
// doubling seven times, so seven buffers are freed.
func TestListGrowWipes(t *testing.T) {
	needCC(t)
	t.Parallel()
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
	main := filepath.Join(dir, "main.c")
	if err := os.WriteFile(main, []byte(listWipeHarness), 0o644); err != nil {
		t.Fatal(err)
	}
	obj, bin := filepath.Join(dir, "core.o"), filepath.Join(dir, "grow")
	for _, args := range [][]string{
		{"-std=gnu11", "-O1", "-c", "-x", "c", "-include", filepath.Join(dir, "deox_core.h"), filepath.Join(dir, "deox_core.c"), "-o", obj},
		{"-std=gnu11", "-O1", "-I", dir, "-o", bin, main, obj},
	} {
		if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
			t.Fatalf("cc: %v\n%s", err, out)
		}
	}
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "7 0 1" {
		t.Errorf("got (buffers freed, bytes left set, elements kept) %q, want \"7 0 1\"", got)
	}
}
