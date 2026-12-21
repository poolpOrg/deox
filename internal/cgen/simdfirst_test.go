package cgen

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// simdFirstSrc calls load_first and store_first on a slice the C of
// simdFirstEdge builds: tail and put as any function has them, tail512
// and put512 in a function with AVX-512, where they are masked moves
// (docs/simd-masked.md), called only where the CPU has it, as
// cpu.avx512() would say (edge_avx512: a program cannot import
// internal/cpu). whole is a load of all 64 lanes, which the
// harness gives a slice that lies about its length, to plant an
// over-read that ASan must see.
const simdFirstSrc = `extern "c" fn edge_run(avx512: bool) -> int
extern "c" fn edge_avx512() -> bool

fn tail(xs: []u8, n: int) -> Simd[u8, 64] => Simd[u8, 64].load_first(xs, xs.len() - n, n)
fn put(v: Simd[u8, 64], ys: mut []u8, n: int) { v.store_first(&ys, ys.len() - n, n) }
fn whole(xs: []u8) -> Simd[u8, 64] => Simd[u8, 64].load(xs, 0)
@cpu("avx512") fn tail512(xs: []u8, n: int) -> Simd[u8, 64] => Simd[u8, 64].load_first(xs, xs.len() - n, n)
@cpu("avx512") fn put512(v: Simd[u8, 64], ys: mut []u8, n: int) { v.store_first(&ys, ys.len() - n, n) }
@cpu("avx512") fn words512(xs: []u32, n: int) -> Simd[u32, 4] => Simd[u32, 4].load_first(xs, xs.len() - n, n)

fn main() {
    // Each called once from deox, so that each is compiled.
    let mut xs: List[u8] = List.filled(64, 1 as u8)
    let ws: List[u32] = List.filled(4, 1 as u32)
    put(tail(xs[..], 3), &xs[..], 3)
    discard whole(xs[..])
    // The @cpu("avx512") functions only where the CPU has it: elsewhere a
    // call of one panics (DX_CPU_NEED), and the runner says so, rather
    // than passing in silence. The harness runs them on the same answer.
    let mut avx512 = false
    unsafe { avx512 = edge_avx512() }
    if avx512 {
        put512(tail512(xs[..], 3), &xs[..], 3)
        discard words512(ws[..], 2)
    } else {
        println("no avx512: the masked moves are not run")
    }
    let mut r = 0
    unsafe { r = edge_run(avx512) }
    println(f"{r} wrong")
}
`

// simdFirstSrcArm64 is simdFirstSrc for arm64, which has no AVX-512:
// the checker refuses @cpu("avx512") there, so the masked forms are
// left out and only the baseline load_first and store_first are run.
const simdFirstSrcArm64 = `extern "c" fn edge_run(avx512: bool) -> int

fn tail(xs: []u8, n: int) -> Simd[u8, 64] => Simd[u8, 64].load_first(xs, xs.len() - n, n)
fn put(v: Simd[u8, 64], ys: mut []u8, n: int) { v.store_first(&ys, ys.len() - n, n) }
fn whole(xs: []u8) -> Simd[u8, 64] => Simd[u8, 64].load(xs, 0)

fn main() {
    // Each called once from deox, so that each is compiled.
    let mut xs: List[u8] = List.filled(64, 1 as u8)
    put(tail(xs[..], 3), &xs[..], 3)
    discard whole(xs[..])
    let mut r = 0
    unsafe { r = edge_run(false) }
    println(f"{r} wrong")
}
`

// simdFirstEdge is the C that runs the calls: every n from 0 to 64
// against the end of a page whose next page is PROT_NONE, so that a
// byte read or written past i + n faults, and against the end of a
// malloc'd block, where ASan sees one. With EDGE_PLANT set it reads
// past the block's end with a whole-vector load instead.
const simdFirstEdge = `
#include <sys/mman.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
typedef dxt_Simd_u8_64 (*edge_ld)(dxt_slice_u8, dx_int);
typedef void (*edge_st)(dxt_Simd_u8_64, dxt_slice_u8 *, dx_int);
static dx_int edge_check(edge_ld ld, edge_st st, unsigned char *end) {
	dx_int wrong = 0;
	for (int n = 0; n <= 64; n++) {
		unsigned char *p = end - n;
		for (int k = 0; k < n; k++) p[k] = (unsigned char)(k + 1);
		dxt_slice_u8 s = { .ptr = p, .len = n };
		dxt_Simd_u8_64 v = ld(s, n);
		unsigned char got[64];
		memcpy(got, &v.a, 64);
		for (int k = 0; k < 64; k++) wrong += got[k] != (k < n ? k + 1 : 0);
		memset(p, 0xEE, n);
		st(v, &s, n);
		for (int k = 0; k < n; k++) wrong += p[k] != k + 1;
	}
	return wrong;
}
#if defined(__x86_64__)
/* What cpu.avx512() answers: the runtime's word of features, which
 * DEOX_CPU masks. */
bool edge_avx512(void) { return DX_CPU_KERNELS && (dx_cpu_word() & DX_CPU_AVX512) != 0; }
#endif
dx_int edge_run(bool avx512) {
	long ps = sysconf(_SC_PAGESIZE);
	unsigned char *base = mmap(NULL, 2 * ps, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
	if (base == MAP_FAILED || mprotect(base + ps, ps, PROT_NONE) != 0) return -1;
	/* EDGE_PLANT_PAGE reads the first byte past the page instead: the
	 * fault the page test rests on, which the run must be seen to take. */
	if (getenv("EDGE_PLANT_PAGE")) return *(volatile unsigned char *)(base + ps);
	unsigned char *heap = malloc(64);
	if (getenv("EDGE_PLANT")) {
		dxt_slice_u8 lie = { .ptr = heap + 61, .len = 64 };
		static volatile dxt_Simd_u8_64 sink;
		sink = dxe_main_f_whole(lie);
		return sink.a[0];
	}
	dx_int wrong = edge_check(dxe_main_f_tail, dxe_main_f_put, base + ps) + edge_check(dxe_main_f_tail, dxe_main_f_put, heap + 64);
#if defined(__x86_64__)
	if (avx512) {
		wrong += edge_check(dxe_main_f_tail512, dxe_main_f_put512, base + ps) + edge_check(dxe_main_f_tail512, dxe_main_f_put512, heap + 64);
		unsigned int *w = (unsigned int *)(base + ps) - 3;
		w[0] = 7; w[1] = 8; w[2] = 9;
		for (int n = 0; n <= 3; n++) {
			dxt_slice_u32 s = { .ptr = w + 3 - n, .len = n };
			dxt_Simd_u32_4 v = dxe_main_f_words512(s, n);
			for (int k = 0; k < 4; k++) wrong += v.a[k] != (k < n ? w[3 - n + k] : 0);
		}
	}
#endif
	free(heap);
	return wrong;
}
`

// noAVX512 is the line simdFirstSrc prints where the CPU has no
// AVX-512, before its count.
const noAVX512 = "no avx512: the masked moves are not run\n"

func hostAVX512(t *testing.T) bool {
	t.Helper()
	info, err := os.ReadFile("/proc/cpuinfo")
	return err == nil && strings.Contains(string(info), " avx512bw") && strings.Contains(string(info), " avx512vl")
}

// TestSimdFirstEdge checks that load_first and store_first touch the n
// elements and nothing past them (docs/simd-masked.md, tests 3, 4 and
// 6): against a PROT_NONE page under gcc and clang, and ASan under gcc
// and clang, which reports nothing for them and does
// report the whole-vector load planted at the same spot, so the test
// can see an over-read. On a host with AVX-512 the @cpu functions run
// too, and their object has the masked move, vmovdqu8 under a k
// register, zeroing for the load. The LLVM backend's functions are the
// IR's, which the harness cannot call: its IR is read instead, a copy
// of exactly n lanes and no masked intrinsic; ok/simdfirst.dx runs
// every n under it. On arm64, which has no masked move, the program is
// simdFirstSrcArm64: the page test, the ASan run with its planted
// over-read and the IR are the same, the masked forms and their
// disassembly amd64's alone. Each run also reads, planted, the first
// byte past the page, and must fault: the page test can see an over-read.
func TestSimdFirstEdge(t *testing.T) {
	needCC(t)
	src := simdFirstSrc
	switch {
	case runtime.GOOS != "linux":
		t.Skip("the harness is Linux's")
	case runtime.GOARCH == "arm64":
		src = simdFirstSrcArm64
	case runtime.GOARCH != "amd64":
		t.Skip("the harness is amd64's and arm64's")
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: runtime.GOARCH}}, "edge_"+runtime.GOARCH+".dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	// The harness runs inside an extern "c" call, on the system stack
	// (dx_foreign_call), and calls the deox functions from there. Their
	// prologue check takes a frame in the lowest 64 KB of any stride of
	// the task stacks' size for the end of a task's stack, which on the
	// system stack is a matter of where the frame falls: a stack
	// overflow under CI's clang. The check is off in this unit.
	const header = "#include \"deox.h\"\n"
	if !strings.Contains(c, header) {
		t.Fatalf("the C does not include deox.h as %q", header)
	}
	c = strings.Replace(c, header, header+"#undef DX_STACK_CHECK\n#define DX_STACK_CHECK() ((void)0)\n", 1)
	avx := runtime.GOARCH == "amd64" && hostAVX512(t)
	run := func(t *testing.T, bin string, env ...string) (string, error) {
		cmd := exec.Command(bin)
		cmd.Env = append(append(os.Environ(), "ASAN_OPTIONS=detect_leaks=0"), env...)
		out, err := cmd.CombinedOutput()
		// Where the CPU has no AVX-512 the program says it ran only the
		// baseline forms: logged, so that the skip shows.
		text, skipped := strings.CutPrefix(string(out), noAVX512)
		if skipped {
			t.Logf("%s", strings.TrimSpace(noAVX512))
		}
		// The program decides alone: on a host with AVX-512, and no mask
		// asked for, a "no" is the detection broken.
		if skipped && avx && os.Getenv("DEOX_CPU") == "" {
			t.Errorf("the CPU has AVX-512 but the program ran without it")
		}
		return text, err
	}
	var compilers []string
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err == nil {
			compilers = append(compilers, cc)
		}
	}
	for _, cc := range compilers {
		for _, asan := range []bool{false, true} {
			name := cc
			var flags []string
			if asan {
				name += "/asan"
				flags = []string{"-fsanitize=address", "-fno-omit-frame-pointer"}
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				bin := compileCWith(t, cc, flags, c+simdFirstEdge)
				out, err := run(t, bin)
				if err != nil || out != "0 wrong\n" {
					t.Fatalf("run: %v\n%s", err, out)
				}
				if !asan {
					if out, err := run(t, bin, "EDGE_PLANT_PAGE=1"); err == nil {
						t.Errorf("the planted read past the page did not fault: %q", out)
					} else if !faulted(err) {
						t.Errorf("the planted read past the page ended, but not by a fault: %v %q", err, out)
					}
				}
				if asan {
					out, err := run(t, bin, "EDGE_PLANT=1")
					if err == nil || !strings.Contains(out, "heap-buffer-overflow") {
						t.Errorf("the planted over-read is not reported: %v %q", err, out)
					}
					return
				}
				if !avx {
					return
				}
				dis, err := exec.Command("objdump", "-d", "--no-show-raw-insn", bin).CombinedOutput()
				if err != nil {
					t.Skipf("objdump: %v", err)
				}
				for _, fn := range []string{"dxe_main_f_tail512", "dxe_main_f_put512"} {
					body := disasmOf(string(dis), fn)
					want := regexpMasked(fn == "dxe_main_f_tail512")
					if !want.MatchString(body) {
						t.Errorf("%s has no masked vmovdqu8:\n%s", fn, body)
					}
				}
			})
		}
	}
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		_, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(ll, "llvm.masked.") {
			t.Errorf("the IR has a masked intrinsic, which LLVM expands a lane at a time where the target has no masked move")
		}
		// Its functions are the IR's, which the C harness cannot call:
		// each copies exactly n lanes' bytes, the count times the lane.
		if !regexp.MustCompile(`mul nuw i64 %\S+, 1\n\s+call void @llvm.memcpy`).MatchString(ll) {
			t.Errorf("the IR copies no n bytes:\n%s", ll)
		}
	})
}

// faulted reports whether err is a program's end by a memory fault,
// SIGSEGV or SIGBUS: what a read past a PROT_NONE page must do, and not
// another failure (a missing library, an exit before the read).
func faulted(err error) bool {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return false
	}
	ws, ok := ee.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled() && (ws.Signal() == syscall.SIGSEGV || ws.Signal() == syscall.SIGBUS)
}

// disasmOf is the disassembly of fn in objdump's output.
func disasmOf(dis, fn string) string {
	at := strings.Index(dis, "<"+fn+">:\n")
	if at < 0 {
		return ""
	}
	body := dis[at:]
	if end := strings.Index(body, "\n\n"); end >= 0 {
		body = body[:end]
	}
	return body
}

// regexpMasked is AT&T's vmovdqu8 under a k register: from memory and
// zeroing for a load, to memory for a store.
func regexpMasked(load bool) *regexp.Regexp {
	if load {
		return regexp.MustCompile(`vmovdqu8\s+\S*\(\S+\),%[xyz]mm\d+\{%k[1-7]\}\{z\}`)
	}
	return regexp.MustCompile(`vmovdqu8\s+%[xyz]mm\d+,\S*\(\S+\)\{%k[1-7]\}`)
}

// TestSimdFirstProven checks the shapes the checker proves for
// load_first and store_first (Info.LanesInBounds): n written
// xs.len() - i, a fact that would hold for N lanes, and constants on a
// fixed array; and one it does not, an n of its own.
func TestSimdFirstProven(t *testing.T) {
	src := `fn f(xs: []u8, ys: mut []u8, k: int) {
    for i in 0..xs.len() {
        discard Simd[u8, 16].load_first(xs, i, xs.len() - i)
    }
    let mut j = 0
    while j + 16 <= ys.len() {
        Simd[u8, 16].splat(1).store_first(&ys, j, k)
        j += 16
    }
    let a = [8]u8{}
    discard Simd[u8, 4].load_first(a, 6, 2)
    discard Simd[u8, 4].load_first(xs, 0, k)
}

fn main() {
    let a: List[u8] = List.filled(40, 0 as u8)
    let mut b: List[u8] = List.filled(40, 0 as u8)
    f(a[..], &b[..], 3)
}
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "proven.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	var proven []int
	for call := range info.LanesInBounds {
		proven = append(proven, call.At.Line)
	}
	sort.Ints(proven)
	if fmt.Sprint(proven) != "[3 7 11]" {
		t.Errorf("proven on lines %v, want [3 7 11]", proven)
	}
}
