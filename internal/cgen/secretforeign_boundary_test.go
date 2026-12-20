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
// into an @export taking the struct by value; and back: a secret
// returned to C by an @export and by a C callback, and to deox by an
// extern "c" (#1811). A Secret of a number crosses declassified, both
// ways, as #1793 makes it: the scalar stages pass the public value C is
// given or gives, and classify it again on the deox side. Each stage reports what
// its key left: in the live frames at its end, in the dead stack, and
// elsewhere (the foreign and callback stacks); main asks again once the
// stage has returned.
const foreignBoundaryStages = `
@c struct CK {
    @secret k: [60]u64
}

extern "c" fn c_keys(k: CK) -> u64
extern "c" fn c_ptr(k: *CK) -> u64
extern "c" fn c_scalar(k: u64) -> u64
extern "c" fn c_drive(b: u64) -> u64
extern "c" fn c_ret(b: u64) -> u64
extern "c" fn c_cb(f: extern "c" fn(u64) -> CK, b: u64) -> u64
extern "c" fn c_give(b: u64) -> CK
extern "c" fn c_sret(b: u64) -> u64
extern "c" fn c_give_s(b: u64) -> u64
extern "c" fn c_cb_take(f: extern "c" fn(CK) -> u64, b: u64) -> u64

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

@export("sb_boundary_ret") fn x_ret(b: u64) -> CK => ck(b)

fn cb_keys(b: u64) -> CK => ck(b)

fn cb_take(k: CK) -> u64 => x_keys(k)

// A secret of a number crosses to C only declassified (#1793): what C
// is given is public from there.
@export("sb_boundary_sret") fn x_sret(b: u64) -> u64 => declassify((b | 5) as Secret[u64])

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
        unsafe { bad += c_scalar(declassify(s)) as int }
    }
    return (bad, scan(b))
}

@noinline fn export_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    unsafe { bad = c_drive(b) as int }
    return (bad, scan(b))
}

@noinline fn callback_arg_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    unsafe { bad = c_cb_take(cb_take, b) as int }
    return (bad, scan(b))
}

@noinline fn export_ret_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    unsafe { bad = c_ret(b) as int }
    return (bad, scan(b))
}

@noinline fn callback_ret_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    unsafe { bad = c_cb(cb_keys, b) as int }
    return (bad, scan(b))
}

@noinline fn wrong_words(k: CK, b: u64) -> int {
    let mut n: u64 = ((k.k[0] ^ b) != 0) as u64
    for i in 1..60 { n += ((k.k[i] ^ (k.k[0] | (i as u64))) != 0) as u64 }
    return n as int
}

@noinline fn extern_ret_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let mut k = CK{ k: [60]u64{} }
        unsafe { k = c_give(b) }
        bad = wrong_words(k, b)
    }
    return (bad, scan(b))
}

@noinline fn export_scalar_ret_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    unsafe { bad = c_sret(b) as int }
    return (bad, scan(b))
}

@noinline fn extern_scalar_ret_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let mut s = 0 as Secret[u64]
        // What C gives is public until the program classifies it.
        unsafe { s = c_give_s(b) as Secret[u64] }
        bad = (declassify(s) != (b | 5)) as int
    }
    return (bad, scan(b))
}

extern "c" fn c_words(k: [60]Secret[u64]) -> u64
extern "c" fn c_slice(k: []Secret[u64]) -> u64
extern "c" fn c_array_drive(b: u64) -> u64
extern "c" fn c_slice_drive(b: u64) -> u64

@export("sb_boundary_array") fn x_array(k: [60]Secret[u64]) -> u64 {
    let mut bad: u64 = 0
    for i in 1..60 { bad += (declassify(k[i] ^ (k[0] | (i as u64))) != 0) as u64 }
    return bad
}

@export("sb_boundary_slice") fn x_slice(k: []Secret[u64]) -> u64 {
    let mut bad: u64 = 0
    for i in 1..k.len() { bad += (declassify(k[i] ^ (k[0] | (i as u64))) != 0) as u64 }
    return bad
}

// Populate in a separate frame, as ck does for the struct stages.
// A scalar assignment temporary is scrubbed with its frame, not at
// lexical scope exit; it must not be mistaken for an ABI array copy.
@noinline fn words(b: u64) -> [60]Secret[u64] {
    let mut k = [60]Secret[u64]{}
    for i in 0..60 { k[i] = b | (i as u64) }
    return k
}

@noinline fn array_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let k = words(b)
        unsafe { bad = c_words(k) as int }
    }
    return (bad, scan(b))
}

@noinline fn slice_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let k = words(b)
        unsafe { bad = c_slice(k[..]) as int }
    }
    return (bad, scan(b))
}

@noinline fn export_array_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    unsafe { bad = c_array_drive(b) as int }
    return (bad, scan(b))
}

@noinline fn export_slice_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    unsafe { bad = c_slice_drive(b) as int }
    return (bad, scan(b))
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    let mut z = ck(0)
    discard note(&z)
    discard left(0 as u64)
    let names = ["by_value", "by_pointer", "scalar", "export", "export_ret", "callback_ret", "extern_ret", "export_scalar_ret", "extern_scalar_ret", "callback_arg", "array", "slice", "export_array", "export_slice"]
    for k in 0..14 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let (bad, live) = match k {
            0 => by_value_stage(bk)
            1 => by_pointer_stage(bk)
            2 => scalar_stage(bk)
            3 => export_stage(bk)
            4 => export_ret_stage(bk)
            5 => callback_ret_stage(bk)
            6 => extern_ret_stage(bk)
            7 => export_scalar_ret_stage(bk)
            8 => extern_scalar_ret_stage(bk)
            9 => callback_arg_stage(bk)
            10 => array_stage(bk)
            11 => slice_stage(bk)
            12 => export_array_stage(bk)
            _ => export_slice_stage(bk)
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
dx_u64 c_cb_take(dxt_fn_CK_to_u64_fp f, dx_u64 b) {
    dxt_CK k; dx_u64 *w = (dx_u64 *)&k;
    for (int i = 0; i < 60; i++) w[i] = b | (dx_u64)i;
    dx_u64 r = f(k);
    sb_boundary_wipe(&k, sizeof k);
    return r;
}
static dx_u64 sb_boundary_check(const dxt_CK *k, dx_u64 b) {
	const dx_u64 *w = (const dx_u64 *)k; dx_u64 n = w[0] != b;
	for (int i = 1; i < 60; i++) n += (w[i] ^ (w[0] | (dx_u64)i)) != 0;
	return n;
}
/* The last copy of a secret returned by value is the callee's own, the
 * C ABI's: the wrapper holds it until it returns, in its frame under
 * the C caller's, where nothing of the wrapper's can wipe it after the
 * return. It is the C caller's to wipe, with what C copies itself
 * (#1811): this caller zeroes the KiB under its frame. */
__attribute__((noinline)) static void sb_zero_below(void) { volatile unsigned char z[1024]; for (int i = 0; i < 1024; i++) z[i] = 0; }
dx_u64 c_ret(dx_u64 b) {
	dxt_CK k = sb_boundary_ret(b);
	sb_zero_below();
	dx_u64 n = sb_boundary_check(&k, b);
	sb_boundary_wipe(&k, sizeof k);
	return n;
}
dxt_CK c_give(dx_u64 b) {
	dxt_CK k; dx_u64 *w = (dx_u64 *)&k;
	for (int i = 0; i < 60; i++) w[i] = b | (dx_u64)i;
	return k;
}
dx_u64 c_sret(dx_u64 b) { volatile dx_u64 x = sb_boundary_sret(b); dx_u64 n = x != (b | 5); x = 0; return n; }
dx_u64 c_give_s(dx_u64 b) { return b | 5; }
dx_u64 c_cb(dxt_fn_u64_to_CK_fp f, dx_u64 b) {
	dxt_CK k = f(b);
	sb_zero_below();
	dx_u64 n = sb_boundary_check(&k, b);
	sb_boundary_wipe(&k, sizeof k);
	return n;
}

dx_u64 c_words(dxt_arr60_u64 k) {
    dx_u64 bad = 0;
    for (int i = 1; i < 60; i++) bad += (k.a[i] ^ (k.a[0] | (dx_u64)i)) != 0;
    sb_boundary_wipe(&k, sizeof k);
    return bad;
}
dx_u64 c_slice(dxt_slice_Secret_u64 k) {
    dx_u64 bad = k.len != 60;
    for (int i = 1; i < 60; i++) bad += (k.ptr[i] ^ (k.ptr[0] | (dx_u64)i)) != 0;
    return bad;
}
dx_u64 c_array_drive(dx_u64 b) {
    dxt_arr60_u64 k;
    for (int i = 0; i < 60; i++) k.a[i] = b | (dx_u64)i;
    dx_u64 bad = sb_boundary_array(k);
    sb_boundary_wipe(&k, sizeof k);
    return bad;
}
dx_u64 c_slice_drive(dx_u64 b) {
    dxt_arr60_u64 k;
    for (int i = 0; i < 60; i++) k.a[i] = b | (dx_u64)i;
    dx_u64 bad = sb_boundary_slice((dxt_slice_Secret_u64){k.a, 60});
    sb_boundary_wipe(&k, sizeof k);
    return bad;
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
// only. The scalar stages are logged: what crosses there is
// declassified (#1793), public by the program's word, so its words
// outside the deox frames are not a leak, and a Secret of a number is
// not wiped copy by copy, its frame is (docs/secrets.md); they assert
// that the value arrives right. Both backends at -O0
// and -O2, under the C compiler the run has. Linux and macOS, as
// TestStackScrub.
func TestSecretForeignBoundary(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the scan needs Linux or macOS (TestStackScrub)")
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
			// What crosses there is declassified (#1793), and a Secret
			// of a number is not wiped copy by copy (docs/secrets.md):
			// logged.
			if m[1] == "scalar" || strings.HasSuffix(m[1], "scalar_ret") {
				continue
			}
			if m[3] != "0" || m[5] != "0" {
				t.Errorf("%s: %s: at the stage's end, %s of the key's words in the live frames and %s elsewhere", t.Name(), m[1], m[3], m[5])
			}
			if m[6] != "0" || m[8] != "0" || (o2 && m[7] != "0") {
				t.Errorf("%s: %s: once returned, %s of the key's words in the live frames, %s in the dead stack and %s elsewhere", t.Name(), m[1], m[6], m[7], m[8])
			}
		}
		if seen != 14 {
			t.Fatalf("%d lines of 14:\n%s", seen, out)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileCAt(t, secretScanFlags(level), secretMoveProbe(t, c)+foreignBoundaryC), level == "-O2")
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
			check(t, compileLLVMAt(t, level, secretScanFlags(), secretMoveProbe(t, c)+foreignBoundaryC, ll), level == "-O2")
		})
	}
}

// TestSecretForeignVariadicResult holds a secret a variadic extern "c"
// returns to deox, whose call is built per call site
// (genVariadicCall), to leaving nothing on the deox side, as extern_ret
// does a fixed one (#1811), on both backends.
func TestSecretForeignVariadicResult(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the scan needs Linux or macOS (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	const src = `
@c struct CK {
    @secret k: [60]u64
}

extern "c" fn c_give_v(b: u64, ...) -> CK

@noinline fn wrong_words(k: CK, b: u64) -> int {
    let mut n: u64 = ((k.k[0] ^ b) != 0) as u64
    for i in 1..60 { n += ((k.k[i] ^ (k.k[0] | (i as u64))) != 0) as u64 }
    return n as int
}

@noinline fn stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let mut k = CK{ k: [60]u64{} }
        unsafe { k = c_give_v(b, 7 as i32) }
        bad = wrong_words(k, b)
    }
    return (bad, scan(b))
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64) ^ (9 << 12)
    let mut z = CK{ k: [60]u64{} }
    discard note(&z)
    discard left(0 as u64)
    let (bad, live) = stage(b)
    let r = scan(b)
    println(f"variadic wrong {bad} at {live / 1000000} {live / 1000 % 1000} {live % 1000} returned {r / 1000000} {r / 1000 % 1000} {r % 1000}")
}
`
	const csrc = `
dxt_CK c_give_v(dx_u64 b, ...) {
	dxt_CK k; dx_u64 *w = (dx_u64 *)&k;
	for (int i = 0; i < 60; i++) w[i] = b | (dx_u64)i;
	return k;
}
`
	decls := secretMoveSource[:strings.Index(secretMoveSource, "struct Keys")]
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "variadic.dx", []byte(decls+src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	line := regexp.MustCompile(`^variadic wrong (\d+) at (\d+) (\d+) (\d+) returned (\d+) (\d+) (\d+)$`)
	for _, backend := range []string{"c", "llvm"} {
		for _, level := range []string{"-O0", "-O2"} {
			t.Run(backend+level, func(t *testing.T) {
				t.Parallel()
				c, err := Generate(info)
				if err != nil {
					t.Fatal(err)
				}
				var bin string
				if backend == "c" {
					bin = compileCAt(t, secretScanFlags(level), secretMoveProbe(t, c)+csrc)
				} else {
					bc, ir, err := GenerateLLVM(info)
					if err != nil {
						t.Fatal(err)
					}
					bin = compileLLVMAt(t, level, secretScanFlags(), secretMoveProbe(t, bc)+csrc, ir)
				}
				out, err := exec.Command(bin).CombinedOutput()
				if err != nil {
					t.Fatalf("run: %v\n%s", err, out)
				}
				m := line.FindStringSubmatch(strings.TrimSpace(string(out)))
				if m == nil {
					t.Fatalf("unexpected output:\n%s", out)
				}
				t.Logf("%s: at the stage's end: live %s, dead %s, elsewhere %s; once returned: live %s, dead %s, elsewhere %s", t.Name(), m[2], m[3], m[4], m[5], m[6], m[7])
				if m[1] != "0" {
					t.Errorf("%s of the key's words arrived wrong", m[1])
				}
				if m[2] != "0" || m[4] != "0" || m[5] != "0" || m[7] != "0" || (level == "-O2" && m[6] != "0") {
					t.Errorf("the key's words left: at the stage's end live %s, elsewhere %s; once returned live %s, dead %s, elsewhere %s", m[2], m[4], m[5], m[6], m[7])
				}
			})
		}
	}
}
