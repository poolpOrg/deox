package cgen

import (
	"github.com/poolpOrg/deox/internal/target"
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
// compiler emits calls to on its own, the mem* functions. Not the
// helpers of 128-bit division (__udivti3 and the others, compiler-rt's
// or libgcc's), at -O0 as well as optimized: a freestanding host that
// links neither, as the boot kernels do, could not link a -g build of
// a core that called them (#2468).
var coreUndefined = map[string]bool{
	// The hooks.
	"dx_malloc": true, "dx_calloc": true, "dx_realloc": true, "dx_free": true, "dx_panic_cstr": true, "dx_current_roots": true, "dx_rt_wipe": true, "dx_cpu_probe": true, "dx_scrub_floor": true, "dx_scrub_slot": true, "dx_pad_push": true, "dx_pad_pop": true,
	// The compiler's.
	"memcpy": true, "memmove": true, "memset": true, "memcmp": true, "memchr": true, "strlen": true,
}

// TestCoreIsFreestanding compiles the core of the runtime, deox_core.h
// and deox_core.c, alone, with -ffreestanding and no include path but
// the compiler's own: it must need nothing of a C library, so that a
// freestanding build can be made of it (docs/freestanding.md). Every C
// compiler this machine has is tried, and clang for arm64 as well, and
// what the object leaves undefined must be the core's hooks and what
// the compiler itself calls. Each compiler builds it once more with
// DX_NO_INT128 and __int128 made a name nothing declares, as a 32-bit
// target's compiler would (docs/targets.md, step 5). Every build has the
// machine flags a none target of its architecture gets
// (target.FreestandingFlags): on arm64, -mno-outline-atomics, without
// which gcc and clang on an arm64 Linux machine call libgcc's outline
// atomics (#1930). clang for arm64 Linux with -moutline-atomics, as
// such a machine's compilers default to, shows the flag wins wherever
// the test runs; the same build without it must call the helpers, or
// the case no longer tests anything.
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
		// outline: -moutline-atomics before the none target's flags.
		outline bool
		// opt: -O1, or -O0, as a -g build compiles (#2468), or -Os, which
		// keeps a 128-bit division a call (gpu's review of #2483).
		opt string
	}
	var builds []build
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err == nil {
			builds = append(builds, build{cc, "", false, false, ""}, build{cc, "", true, false, ""})
		}
	}
	if _, err := exec.LookPath("clang"); err == nil {
		builds = append(builds, build{"clang", "aarch64-unknown-none", false, false, ""}, build{"clang", "x86_64-unknown-none", false, false, ""},
			build{"clang", "aarch64-linux-gnu", false, true, ""})
	}
	if len(builds) == 0 {
		t.Skip("no C compiler")
	}
	// Each again at -O0 and at -Os: a constant divisor is a
	// multiplication only when the compiler optimizes for speed, and a
	// -g build does not optimize (#2468), nor does $DEOX_CFLAGS's -Os
	// for speed (gpu's review of #2483).
	for _, b := range builds[:len(builds):len(builds)] {
		if !b.outline {
			for _, opt := range []string{"-O0", "-Os"} {
				b.opt = opt
				builds = append(builds, b)
			}
		}
	}
	for _, b := range builds {
		if b.opt == "" {
			b.opt = "-O1"
		}
		name := b.cc
		if b.target != "" {
			name += "/" + b.target
		}
		if b.no128 {
			name += "/no-int128"
		}
		if b.outline {
			name += "/outline-atomics"
		}
		if b.opt != "-O1" {
			name += "/" + strings.TrimPrefix(b.opt, "-")
		}
		arch := runtime.GOARCH
		switch {
		case strings.HasPrefix(b.target, "aarch64-"):
			arch = "arm64"
		case strings.HasPrefix(b.target, "x86_64-"):
			arch = "amd64"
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
			if b.outline {
				args = append(args, "-moutline-atomics")
			}
			// Without the none target's machine flags, which come after,
			// as they do in a build.
			bare := append([]string{}, args...)
			args = append(args, target.Target{OS: "none", Arch: arch}.ArchFlags()...)
			obj := filepath.Join(dir, strings.NewReplacer("/", "_").Replace(name)+".o")
			common := []string{"-std=gnu11", b.opt, "-ffreestanding", "-fno-stack-protector", "-nostdinc",
				"-isystem", strings.TrimSpace(string(inc)), "-Wall", "-Wno-unused-function", "-Werror",
				"-c", "-x", "c", "-include", filepath.Join(dir, "deox_core.h"), filepath.Join(dir, "deox_core.c")}
			args = append(append(args, common...), "-o", obj)
			if out, err := exec.Command(b.cc, args...).CombinedOutput(); err != nil {
				t.Fatalf("the core does not compile freestanding: %v\n%s", err, out)
			}
			nm := "nm"
			if b.cc == "clang" {
				if p, err := exec.LookPath("llvm-nm"); err == nil {
					nm = p
				}
			}
			if b.outline {
				control := obj + ".bare.o"
				if out, err := exec.Command(b.cc, append(append(bare, common...), "-o", control)...).CombinedOutput(); err != nil {
					t.Fatalf("the core does not compile with -moutline-atomics alone: %v\n%s", err, out)
				}
				out, err := exec.Command(nm, "-u", control).Output()
				if err != nil {
					t.Skipf("no nm to read the object with: %v", err)
				}
				if !strings.Contains(string(out), "__aarch64_") {
					t.Errorf("with -moutline-atomics and without the none target's flags, the core calls no __aarch64_ helper: this case no longer shows that the flags keep them out\n%s", out)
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
		/* The header, before the items, holds a count and no secret;
		 * in a buffer of DX_LIST_ALIGN_MIN bytes or more it sits past a
		 * pad that puts the items on a DX_LIST_ALIGN boundary, and the
		 * pad never held an item. */
		size_t pad = 0;
		if (live[i].n >= DX_LIST_HDR + DX_LIST_ALIGN_MIN + DX_LIST_SLACK) pad = -(uintptr_t)(b + DX_LIST_HDR) & (DX_LIST_ALIGN - 1);
		for (size_t j = pad + DX_LIST_HDR; j < live[i].n; j++) set += b[j] != 0;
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
void dx_pad_push(dx_pad *p) { (void)p; }
void dx_pad_pop(void) {}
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
		if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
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

// listAlignHarness is a program over the core alone whose allocator
// hands out blocks at each 16-byte offset from a cache line in turn, as
// the C library's malloc does by luck, and whose realloc always moves
// the block to the next offset. Lists of elements of 1, 4, 8 and 24
// bytes grow from nothing to 5000 elements with dx_list_grow, through
// realloc, and with dx_list_grow_wipe; a list is made zeroed and
// filled with dx_list_alloc. It prints the buffers whose items, of
// DX_LIST_ALIGN_MIN bytes or more, were off a DX_LIST_ALIGN boundary,
// the small ones whose block was malloc'd longer than header and items,
// the elements lost, the flags lost in a growth, and the blocks still
// live at the end; the allocator aborts on a free or realloc of a
// pointer it did not give.
const listAlignHarness = `#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "deox_core.h"
#undef malloc
#undef calloc
#undef realloc
#undef free

#define SLOTS 64
static struct { char *p; void *base; size_t n; } live[SLOTS];
static unsigned turn;
static int nlive;

static void *give(size_t n) {
	char *base = aligned_alloc(64, (n + 64 + 63) / 64 * 64);
	char *p = base + 16 * (turn++ % 4);
	for (int i = 0; i < SLOTS; i++) if (live[i].p == NULL) { live[i].p = p; live[i].base = base; live[i].n = n; nlive++; return p; }
	abort();
}
static int find(void *p) {
	for (int i = 0; i < SLOTS; i++) if (live[i].p == p) return i;
	abort();
}
static void take(int i) { free(live[i].base); live[i].p = NULL; nlive--; }
void *dx_malloc(size_t n) { char *p = give(n); memset(p, 0xa5, n); return p; }
void *dx_calloc(size_t c, size_t n) { char *p = give(c * n); memset(p, 0, c * n); return p; }
void *dx_realloc(void *old, size_t n) {
	if (old == NULL) return dx_malloc(n);
	int i = find(old);
	char *p = give(n);
	memset(p, 0xa5, n);
	memcpy(p, old, live[i].n < n ? live[i].n : n);
	take(i);
	return p;
}
void dx_free(void *p) { if (p != NULL) take(find(p)); }
size_t size_of(void *p) { return live[find(p)].n; }
void dx_rt_wipe(void *p, dx_size n) { memset(p, 0, n); }
uint64_t dx_cpu_probe(void) { return 0; }
uintptr_t dx_scrub_floor(uintptr_t sp) { (void)sp; return 0; }
uintptr_t *dx_scrub_slot(void) { static uintptr_t low; return &low; }
void dx_pad_push(dx_pad *p) { (void)p; }
void dx_pad_pop(void) {}
void dx_panic_cstr(const char *msg) { fprintf(stderr, "%s\n", msg); exit(2); }
dx_roots *dx_current_roots(void) { static dx_roots r; return &r; }

static int off, fat, lost, flags;

static void check(dx_list_raw *l, size_t elem) {
	size_t bytes = l->cap * elem;
	if (bytes >= DX_LIST_ALIGN_MIN && (uintptr_t)l->items % DX_LIST_ALIGN != 0) off++;
	char *b = dx_list_block(dx_list_hdr(l->items));
	if (bytes < DX_LIST_ALIGN_MIN && (size_of(b) != DX_LIST_HDR + bytes || (char *)l->items != b + DX_LIST_HDR)) fat++;
}

static void grow(size_t elem, int wipe) {
	dx_list_raw l = { NULL, 0, 0 };
	for (size_t i = 0; i < 5000; i++) {
		if (l.len == l.cap) {
			if (l.items != NULL) dx_list_hdr(l.items)->flags |= DX_GROW;
			if (wipe) dx_list_grow_wipe(&l, elem); else dx_list_grow(&l, elem);
			if (!(dx_list_hdr(l.items)->flags & DX_GROW) && l.cap > 8) flags++;
			check(&l, elem);
		}
		memset((char *)l.items + l.len * elem, (int)(i * 7 + 1), elem);
		l.len++;
	}
	for (size_t i = 0; i < l.len; i++)
		for (size_t j = 0; j < elem; j++) lost += ((unsigned char *)l.items)[i * elem + j] != (unsigned char)(i * 7 + 1);
	dx_list_free(l.items);
}

int main(void) {
	size_t elems[] = { 1, 4, 8, 24 };
	for (int w = 0; w < 2; w++)
		for (int e = 0; e < 4; e++)
			for (int k = 0; k < 4; k++) grow(elems[e], w); /* each start offset */
	for (int k = 0; k < 8; k++) {
		size_t n = 30 + k * 7;
		dx_list_raw l = { dx_list_alloc(n, 8, true), 0, n };
		check(&l, 8);
		for (size_t i = 0; i < n * 8; i++) lost += ((unsigned char *)l.items)[i] != 0;
		dx_list_free(l.items);
	}
	printf("%d %d %d %d %d\n", off, fat, lost, flags, nlive);
	return 0;
}
`

// TestListAlignment holds a list's buffer to DX_LIST_ALIGN (deox_core.h):
// from DX_LIST_ALIGN_MIN bytes of items up they start on a 64-byte
// boundary at every offset malloc may give, through dx_list_alloc,
// zeroed or not, dx_list_grow's realloc, which moves them when the
// block's pad changes, and dx_list_grow_wipe; below it the block is
// header and items alone, at its start. Every element survives each
// growth, a growth keeps the header's other flags, and every free
// reaches the pointer malloc gave.
func TestListAlignment(t *testing.T) {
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
	if err := os.WriteFile(main, []byte(listAlignHarness), 0o644); err != nil {
		t.Fatal(err)
	}
	obj, bin := filepath.Join(dir, "core.o"), filepath.Join(dir, "align")
	for _, args := range [][]string{
		{"-std=gnu11", "-O1", "-c", "-x", "c", "-include", filepath.Join(dir, "deox_core.h"), filepath.Join(dir, "deox_core.c"), "-o", obj},
		{"-std=gnu11", "-O1", "-I", dir, "-o", bin, main, obj},
	} {
		if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
			t.Fatalf("cc: %v\n%s", err, out)
		}
	}
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "0 0 0 0 0" {
		t.Errorf("got (buffers off the boundary, small buffers padded, bytes lost, flags lost, blocks live) %q, want \"0 0 0 0 0\"", got)
	}
}
