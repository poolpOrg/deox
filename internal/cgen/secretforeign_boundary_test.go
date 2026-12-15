package cgen

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// foreignBoundaryStages lets a key cross the C boundary each way (#1793):
// into C by value (an extern "c" taking a @c struct with a @secret
// field), into C by pointer, as Secret scalars by value, and out of C
// into an @export taking the struct by value. Each stage reports what
// its key left: in the live frames at its end, in the dead stack, and
// elsewhere (the foreign and callback stacks); main asks again once the
// stage has returned.
const foreignBoundaryStages = `
@c struct CK {
    @secret k: [60]u64
}

extern "c" fn c_keys(k: CK) -> u64
extern "c" fn c_ptr(k: *CK) -> u64
extern "c" fn c_scalar(k: Secret[u64]) -> u64
extern "c" fn c_drive(b: u64) -> u64

@noinline fn ck(b: u64) -> CK {
    let mut x = CK{ k: [60]u64{} }
    for i in 0..60 { x.k[i] = b | (i as u64) }
    return x
}

@export("sb_boundary_keys") fn x_keys(k: CK) -> u64 {
    let mut n: u64 = 0
    for i in 1..60 { n += ((k.k[i] ^ (k.k[0] | (i as u64))) != 0) as u64 }
    return n
}

@noinline fn by_value_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let k = ck(b)
        unsafe { bad = c_keys(k) as int }
    }
    return (bad, scan(b))
}

@noinline fn by_pointer_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let mut k = ck(b)
        unsafe { bad = c_ptr(&k) as int }
    }
    return (bad, scan(b))
}

@noinline fn scalar_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    for i in 1..60 {
        let s = (b | (i as u64)) as Secret[u64]
        unsafe { bad += c_scalar(s) as int }
    }
    return (bad, scan(b))
}

@noinline fn export_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    unsafe { bad = c_drive(b) as int }
    return (bad, scan(b))
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    let mut z = ck(0)
    discard note(&z)
    discard left(0 as u64)
    let names = ["by_value", "by_pointer", "scalar", "export"]
    for k in 0..4 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let (bad, live) = match k {
            0 => by_value_stage(bk)
            1 => by_pointer_stage(bk)
            2 => scalar_stage(bk)
            _ => export_stage(bk)
        }
        let r = scan(bk)
        println(f"{names[k]} wrong {bad} at {live / 1000000} {live / 1000 % 1000} {live % 1000} returned {r / 1000000} {r / 1000 % 1000} {r % 1000}")
    }
}
`

// foreignBoundaryC is the C side. Each function wipes the copies it
// makes itself, its by-value parameter and the struct it builds, so
// that what the scan finds is what the generated code left on the deox
// side of the call: the extern helper's carrier, the @export wrapper's,
// a scrubbing entry's parameter.
const foreignBoundaryC = `
static void sb_boundary_wipe(volatile void *p, unsigned long n) { volatile unsigned char *q = p; while (n--) *q++ = 0; }
dx_u64 c_keys(dxt_CK k) {
	const dx_u64 *w = (const dx_u64 *)&k; dx_u64 n = 0;
	for (int i = 1; i < 60; i++) n += (w[i] ^ (w[0] | (dx_u64)i)) != 0;
	sb_boundary_wipe(&k, sizeof k);
	return n;
}
dx_u64 c_ptr(const dxt_CK *k) {
	const dx_u64 *w = (const dx_u64 *)k; dx_u64 n = 0;
	for (int i = 1; i < 60; i++) n += (w[i] ^ (w[0] | (dx_u64)i)) != 0;
	return n;
}
dx_u64 c_scalar(dx_u64 k) { volatile dx_u64 x = k; x = 0; return x; }
dx_u64 c_drive(dx_u64 b) {
	dxt_CK k; dx_u64 *w = (dx_u64 *)&k;
	for (int i = 0; i < 60; i++) w[i] = b | (dx_u64)i;
	dx_u64 r = sb_boundary_keys(k);
	sb_boundary_wipe(&k, sizeof k);
	return r;
}
`

// TestSecretForeignBoundary holds what a key leaves on the deox side of
// a call across the C boundary, each way (#1793): the copies the
// generated code makes there, an extern helper's carrier and its
// parameter, an @export wrapper's and its body's entry's, are wiped
// once the call has returned. By value, by pointer and through an
// @export, nothing is left in the live frames at the stage's end at any
// level, and nothing anywhere once it has returned; at -O0 the C
// compilers leave one word of their own in the dead stack, held at -O2
// only. Secret scalars are logged: a Secret of a number is not wiped
// copy by copy, its frame is (docs/secrets.md). Both backends at -O0
// and -O2, under the C compiler the run has. Linux only, as
// TestStackScrub.
func TestSecretForeignBoundary(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the scan reads /proc/self (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "struct Keys")]
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "boundary.dx", []byte(decls+foreignBoundaryStages))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	line := regexp.MustCompile(`^(\w+) wrong (\d+) at (\d+) (\d+) (\d+) returned (\d+) (\d+) (\d+)$`)
	check := func(t *testing.T, bin string, o2 bool) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		seen := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			m := line.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("unexpected line %q in:\n%s", l, out)
			}
			seen++
			t.Logf("%s: %s: at the stage's end: live %s, dead %s, elsewhere %s; once returned: live %s, dead %s, elsewhere %s", t.Name(), m[1], m[3], m[4], m[5], m[6], m[7], m[8])
			if m[2] != "0" {
				t.Errorf("%s: %s: %s of the key's words arrived wrong", t.Name(), m[1], m[2])
			}
			if m[1] == "scalar" {
				continue
			}
			if m[3] != "0" || m[5] != "0" {
				t.Errorf("%s: %s: at the stage's end, %s of the key's words in the live frames and %s elsewhere", t.Name(), m[1], m[3], m[5])
			}
			if m[6] != "0" || m[8] != "0" || (o2 && m[7] != "0") {
				t.Errorf("%s: %s: once returned, %s of the key's words in the live frames, %s in the dead stack and %s elsewhere", t.Name(), m[1], m[6], m[7], m[8])
			}
		}
		if seen != 4 {
			t.Fatalf("%d lines of 4:\n%s", seen, out)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileCAt(t, []string{level, "-Wl,-z,now"}, secretMoveProbe(t, c)+foreignBoundaryC), level == "-O2")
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
			check(t, compileLLVMAt(t, level, []string{"-Wl,-z,now"}, secretMoveProbe(t, c)+foreignBoundaryC, ll), level == "-O2")
		})
	}
}
