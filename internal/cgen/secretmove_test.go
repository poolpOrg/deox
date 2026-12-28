package cgen

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// secretMoveSource moves a resource that holds 480 bytes of @secret
// words, aes.Keys' size, eight ways: into drop, into a function, into
// a struct, through an Option, through a channel, by a return, into
// and out of a List, and as an `or`'s fallback, a move in a branch. After each move it asks how many of the key's
// words are left where the value was (left, at the address note took
// before the move), after the last owner's drop how many are left in
// the live frames of the stack (scan), and main asks again once stage
// has returned and the scrub has run. seed, note, left and scan are
// generic, so that both backends emit them in C, where the test puts
// its own bodies in.
const secretMoveSource = `
pub fn seed[T: numeric](x: T) -> T {
    return x
}

pub fn scan[T: numeric](x: T) -> T {
    return x
}

pub fn left[T: numeric](x: T) -> T {
    return x
}

fn note[T](c: mut T) -> int {
    return 0
}

struct Keys {
    @secret k: [60]u64
}

struct Cipher {
    keys: Keys
    id: int
}

fn (c: own Cipher) drop() {
    if c.id < 0 { println("never") }
}

struct Holder {
    c: Cipher
    x: int
}

@noinline fn fill(c: mut Cipher, b: u64) {
    for i in 0..60 { c.keys.k[i] = b | (i as u64) }
}

@noinline fn consume(c: Cipher) -> u64 {
    let at = left(c.keys.k[1] & ~(0xff as u64))
    drop(c)
    return at
}

@noinline fn pass(c: Cipher) -> Cipher {
    return c
}

@noinline fn wrong(c: Cipher, b: u64) -> int {
    let mut bad = 0
    for i in 0..60 { if (c.keys.k[i] ^ b) != (i as u64) { bad += 1 } }
    return bad
}

@noinline fn stage(mode: int, b: u64) {
    let mut c = Cipher{ keys: Keys{ k: [60]u64{} }, id: 1 }
    fill(&c, b)
    discard note(&c)
    let mut src: u64 = 0
    let mut bad = 0
    match mode {
        0 => {
            drop(c)
            src = left(b)
        }
        1 => {
            let at = consume(c)
            src = at
        }
        2 => {
            let h = Holder{ c: c, x: 2 }
            src = left(b)
            bad = wrong(h.c, b)
            drop(h)
        }
        3 => {
            let o: Option[Cipher] = Some(c)
            src = left(b)
            let d = o or panic("none")
            bad = wrong(d, b)
            drop(d)
        }
        4 => {
            let ch = chan Cipher(1)
            ch <- c
            src = left(b)
            let d = <-ch or panic("closed")
            bad = wrong(d, b)
            drop(d)
        }
        5 => {
            let d = pass(c)
            src = left(b)
            bad = wrong(d, b)
            drop(d)
        }
        6 => {
            let mut l: List[Cipher] = []
            l.push(c)
            src = left(b)
            let d = l.pop() or panic("empty")
            bad = wrong(d, b)
            drop(d)
            drop(l)
        }
        7 => {
            let none: Option[Cipher] = None
            let d = none or c
            src = left(b)
            bad = wrong(d, b)
            drop(d)
        }
        _ => {
            let mut h = Holder{ c: c, x: 2 }
            h.c = Cipher{ keys: Keys{ k: [60]u64{} }, id: 2 }
            src = left(b)
            drop(h)
        }
    }
    let after = scan(b)
    println(f"mode {mode} source {src} wrong {bad} live {after / 1000000}")
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    for k in 0..9 {
        let bm = b ^ ((k as u64 + 1) << 12)
        stage(k, bm)
        println(f"mode {k} returned {scan(bm) / 1000000} {scan(bm) / 1000 % 1000} {scan(bm) % 1000}")
    }
}
`

// secretMoveC: note keeps where the value was; left counts the key's
// words there (the 480 bytes of Keys, at the start of a Cipher); scan
// counts them in every writable mapping, read through /proc/self/mem
// on Linux or Mach VM on macOS,
// as live frames, dead stack and the rest: millions, thousands and
// units of its result. The live frames are those of scan's caller and
// above: from scan's CFA, its caller's stack pointer at the call, which
// scan's C body passes. The frames of scan and sm_scan, under it, are
// the scan's own: a slot of scan's frame it never writes held a word a
// returned callee left at that depth (TestSecretFlows' iface stage at
// llvm -O0 under clang 23, key word 55), which a boundary at sm_scan's
// frame counted as live. It counts as dead stack now, which it is.
// Under LLVM the stage reaches scan through an IR bridge
// (dxb_2_dxf_scan.u64), whose frame lies above that CFA and still
// counts as live: TestSecretResultSlot's rows at llvm -O0 under clang
// 23 log one word each there, not asserted. A
// key's words are the base with an index of 1 to 59 in the low byte;
// the base itself, a plain u64 the program holds, is not counted.
const secretMoveC = `
#include <stdio.h>
#include <fcntl.h>
#include <unistd.h>
#if defined(__APPLE__)
#include <mach/mach.h>
#include <mach/mach_vm.h>
#include <pthread.h>
#endif
static volatile const void *sm_src;
/* Under LLVM, the CFA of the C bridge the IR calls scan through, which
 * the probe has it set: the stage's stack pointer at that call. 0 under
 * the C backend, which calls scan directly. */
static uintptr_t sm_bridge_cfa;
static char sm_maps[65536];
static uint64_t sm_buf[8192];
static uint64_t sm_snap[2048];
static uint64_t sm_fail(const char *why) {
	fprintf(stderr, "secret scan: %s\n", why);
	abort();
}
static int sm_key(uint64_t w, uint64_t base) {
	return (w & ~(uint64_t)0xff) == base && (w & 0xff) != 0;
}
__attribute__((noinline)) static uint64_t sm_left(uint64_t base) {
	uint64_t n = 0;
	for (int i = 0; i < 60; i++) n += sm_key(((volatile const uint64_t *)sm_src)[i], base);
	return n;
}
__attribute__((noinline)) static uint64_t sm_scan(uint64_t base, uintptr_t live) {
	uintptr_t snap_hi = DX_SP(), snap_lo = snap_hi - sizeof sm_snap;
	{
		volatile const uint64_t *w = (volatile const uint64_t *)snap_lo;
		for (int i = 0; i < 2048; i++) sm_snap[i] = w[i];
	}
	uint64_t above = 0, below = 0, there = 0;
	uintptr_t sp = (uintptr_t)__builtin_frame_address(0);
#if defined(__APPLE__)
	// Snapshot the shallow dead frames before pthread or Mach calls can
	// overwrite them. The thread bounds distinguish its stack from other
	// writable mappings, which are counted separately just as on Linux.
	uintptr_t stack_hi = (uintptr_t)pthread_get_stackaddr_np(pthread_self());
	uintptr_t stack_lo = stack_hi - pthread_get_stacksize_np(pthread_self());
	// deox tasks run on pooled stacks, outside the pthread stack.
	// For those, use the mapping containing SP, as the Linux probe does.
	int pthread_stack = sp >= stack_lo && sp < stack_hi;
	mach_vm_address_t lo = 0;
	for (;;) {
		mach_vm_size_t size = 0;
		vm_region_basic_info_data_64_t info;
		mach_msg_type_number_t count = VM_REGION_BASIC_INFO_COUNT_64;
		mach_port_t object = MACH_PORT_NULL;
		kern_return_t kr = mach_vm_region(mach_task_self(), &lo, &size,
			VM_REGION_BASIC_INFO_64, (vm_region_info_t)&info, &count, &object);
		if (object != MACH_PORT_NULL) mach_port_deallocate(mach_task_self(), object);
		if (kr == KERN_INVALID_ADDRESS) break;
		if (kr != KERN_SUCCESS || size == 0 || lo + size < lo) return sm_fail("cannot read memory mappings");
		mach_vm_address_t hi = lo + size;
		if ((info.protection & (VM_PROT_READ | VM_PROT_WRITE)) == (VM_PROT_READ | VM_PROT_WRITE)
			&& (uintptr_t)sm_buf - lo >= size) {
			for (mach_vm_address_t p = lo; p < hi; p += sizeof sm_buf) {
				mach_vm_size_t want = hi - p < sizeof sm_buf ? hi - p : sizeof sm_buf, got = 0;
				kr = mach_vm_read_overwrite(mach_task_self(), p, want, (mach_vm_address_t)sm_buf, &got);
				if (kr != KERN_SUCCESS) continue;
				for (mach_vm_size_t i = 0; i + 8 <= got; i += 8) {
					uintptr_t a = p + i;
					uint64_t v = a >= snap_lo && a < snap_hi ? sm_snap[(a - snap_lo) / 8] : sm_buf[i / 8];
					if (!sm_key(v, base)) continue;
					int stack = pthread_stack ? a >= stack_lo && a < stack_hi : sp >= lo && sp < hi;
					if (!stack) there++;
					else if (a >= live) above++;
					else below++;
				}
			}
		}
		lo = hi;
	}
#else
	int fd = open("/proc/self/maps", O_RDONLY);
	if (fd < 0) return sm_fail("cannot open memory mappings");
	ssize_t n = 0, r;
	while ((r = read(fd, sm_maps + n, sizeof sm_maps - 1 - n)) > 0) n += r;
	close(fd);
	sm_maps[n] = 0;
	int mem = open("/proc/self/mem", O_RDONLY);
	if (mem < 0) return sm_fail("cannot read memory mappings");
	for (char *line = sm_maps; *line; ) {
		char *nl = strchr(line, '\n');
		if (nl) *nl = 0;
		unsigned long lo, hi;
		char perms[8];
		if (sscanf(line, "%lx-%lx %7s", &lo, &hi, perms) == 3 && perms[0] == 'r' && perms[1] == 'w' && !strstr(line, "[vvar") && !strstr(line, "[vsyscall") && (uintptr_t)sm_buf - lo >= hi - lo) {
			int stack = sp >= lo && sp < hi;
			for (unsigned long p = lo; p < hi; p += sizeof sm_buf) {
				size_t want = hi - p < sizeof sm_buf ? hi - p : sizeof sm_buf;
				ssize_t got = pread(mem, sm_buf, want, (off_t)p);
				for (ssize_t i = 0; i + 8 <= got; i += 8) {
					unsigned long a = p + (unsigned long)i;
					uint64_t v = a >= snap_lo && a < snap_hi ? sm_snap[(a - snap_lo) / 8] : sm_buf[i / 8];
					if (!sm_key(v, base)) continue;
					if (!stack) there++;
					else if (a >= live) above++;
					else below++;
				}
			}
		}
		if (!nl) break;
		line = nl + 1;
	}
	close(mem);
#endif
	return above * 1000000 + below * 1000 + there;
}
`

// secretScanFlags keeps Linux's eager symbol binding without passing its
// ELF-only linker option to the Mach-O linker.
func secretScanFlags(flags ...string) []string {
	if runtime.GOOS == "linux" {
		flags = append(flags, "-Wl,-z,now")
	}
	return flags
}

// secretMoveProbe puts the test's bodies into seed's, scan's, left's
// and note's C functions.
func secretMoveProbe(t *testing.T, c string) string {
	t.Helper()
	for _, f := range []struct{ name, params, body string }{
		{"seed", `dx_u64 p_x`, "volatile uint64_t v = p_x; return v;"},
		{"scan", `dx_u64 p_x`, "uintptr_t live = sm_bridge_cfa ? sm_bridge_cfa : (uintptr_t)__builtin_dwarf_cfa(); sm_bridge_cfa = 0; return sm_scan(p_x, live);"},
		{"left", `dx_u64 p_x`, "return sm_left(p_x);"},
		{"note", `[^)\n]*`, "sm_src = (const void *)p_c; return 0;"},
	} {
		re := regexp.MustCompile(`(?m)^(static [^\n;]*\bdxf_` + f.name + `__[A-Za-z0-9_]*\(` + f.params + `\)) \{\n(?:[^\n]*\n)*?\}\n`)
		if !re.MatchString(c) {
			t.Fatalf("no C function for %s", f.name)
		}
		head := "$1"
		if f.name == "scan" {
			// Its own frame, so that its CFA is its caller's stack
			// pointer at the call: inlined, it would be the caller's.
			head = "__attribute__((noinline)) $1"
		}
		c = re.ReplaceAllString(c, head+" { "+f.body+" }\n")
	}
	// Under LLVM the IR calls scan through a C bridge (llvm.go,
	// bridgeFor), whose frame is the scan's machinery too: it records
	// its CFA, the stage's stack pointer at the call, for scan to count
	// live from (#1771), and keeps a frame of its own for it.
	bridge := regexp.MustCompile(`(?m)^(\S+ dxb_\d+_dxf_scan__[A-Za-z0-9_]*\([^)\n]*\)) \{ (.*) \}$`)
	if strings.Contains(c, "DX_IR_FN ") && !bridge.MatchString(c) {
		// The LLVM backend's C, with no bridge of scan's that the
		// pattern knows: scan would count live from its own CFA, and
		// the bridge's frame as live, without a word of it.
		t.Fatalf("no C bridge of scan's in the LLVM backend's C: the pattern no longer matches bridgeFor's")
	}
	c = bridge.ReplaceAllString(c, "__attribute__((noinline)) $1 { sm_bridge_cfa = (uintptr_t)__builtin_dwarf_cfa(); $2 }")
	at := strings.Index(c, "\nstatic ")
	return c[:at] + "\n" + secretMoveC + c[at:]
}

// TestSecretMoveLeavesNothing holds a move of a value that holds
// secrets to its source being wiped (#1509): right after each of the
// nine moves (the last an assignment over a field holding the key,
// whose old value is taken out before its drop, #2080), none of the key's words is left where the value was, on
// both backends at -O0 and -O2, and the value arrived whole; at both
// levels nothing is left anywhere once the holder has returned. What a
// compiler copies on its own is the scrub's, and the test holds only the
// backend whose temporaries are the IR's to it: under LLVM at -O2
// nothing of the key is left in the live frames once the last owner is
// dropped, and under C at -O2 as well: an owned argument that holds a
// secret is passed by address (#1509 step 1), and the temporary a
// compound literal (Some(c), a struct) or a call's result is built in
// is wiped once its value has moved on (step 2). At -O0 every C
// compiler keeps copies of its own until the holder returns, which the
// scrub takes (docs/secrets.md, step 12). Linux and macOS, as TestStackScrub; linked
// with -z now, the default link, since lazy binding leaves words of its
// own (#1510).
func TestSecretMoveLeavesNothing(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the scan needs Linux or macOS (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretmove.dx", []byte(secretMoveSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	line := regexp.MustCompile(`^mode (\d) source (\d+) wrong (\d+) live (\d+)$`)
	back := regexp.MustCompile(`^mode (\d) returned (\d+) (\d+) (\d+)$`)
	names := []string{"drop", "function", "struct", "option", "channel", "return", "list", "or's fallback", "assignment"}
	// framesClean says which modes' live frames must hold none of the
	// key once the last owner is dropped: at -O2, all of them, on both
	// backends.
	all := func(int) bool { return true }
	none := func(int) bool { return false }
	check := func(t *testing.T, bin string, framesClean func(int) bool) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		seen := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if m := line.FindStringSubmatch(l); m != nil {
				mode, _ := strconv.Atoi(m[1])
				src, _ := strconv.Atoi(m[2])
				bad, _ := strconv.Atoi(m[3])
				live, _ := strconv.Atoi(m[4])
				name := names[mode]
				if src != 0 {
					t.Errorf("%s: right after the move, %d of the key's words are left where the value was", name, src)
				}
				if bad != 0 {
					t.Errorf("%s: %d of the key's words arrived wrong", name, bad)
				}
				if framesClean(mode) && live != 0 {
					t.Errorf("%s: after the last owner's drop, %d of the key's words are left in the live frames", name, live)
				}
				seen++
				continue
			}
			if m := back.FindStringSubmatch(l); m != nil {
				if m[2] != "0" || m[3] != "0" || m[4] != "0" {
					t.Errorf("%s: after the holder returned, key words are left: %s live, %s dead, %s elsewhere", names[int(m[1][0]-'0')], m[2], m[3], m[4])
				}
				seen++
				continue
			}
			t.Fatalf("unexpected line %q in:\n%s", l, out)
		}
		if seen != 18 {
			t.Fatalf("%d lines of 18:\n%s", seen, out)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			clean := none
			if level == "-O2" {
				clean = all
			}
			check(t, compileCAt(t, secretScanFlags(level), secretMoveProbe(t, c)), clean)
		})
		t.Run(fmt.Sprintf("llvm%s", level), func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(clangPath()); err != nil {
				t.Skip("no clang")
			}
			c, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			clean := none
			if level == "-O2" {
				clean = all
			}
			check(t, compileLLVMAt(t, level, secretScanFlags(), secretMoveProbe(t, c), ll), clean)
		})
	}
}
