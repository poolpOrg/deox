package cgen

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// dropInPlaceSource drops chacha20.Cipher, poly1305.Mac and
// hpke.Context, the types #1221 gave a wiping drop, from a local, a
// struct's field, an enum's payload and a List's slot, then reads the
// bytes where each lay through the test's hooks (dropInPlaceHooks). A
// drop method has its receiver by value: what its body wipes is a copy
// in its own frame. The storage itself is zeroed by the drop's caller
// once the drop has run (SPEC §4.6), so every check finds zeros.
const dropInPlaceSource = `import "crypto/chacha20"
import "crypto/hpke"
import "crypto/poly1305"
import "ffi"

// Whether the bytes of the value at addr are all zero; payload says
// that addr is an Option holding one.
extern "c" fn dxtest_zero_chacha(addr: u64, payload: ffi.c_int) -> ffi.c_int
extern "c" fn dxtest_zero_poly(addr: u64, payload: ffi.c_int) -> ffi.c_int
extern "c" fn dxtest_zero_hpke(addr: u64, payload: ffi.c_int) -> ffi.c_int

struct HoldC { c: Option[chacha20.Cipher] }
struct HoldP { m: Option[poly1305.Mac] }
struct HoldH { x: Option[hpke.Context] }

fn key() -> string => "0123456789abcdef0123456789abcdef"
fn cipher() -> chacha20.Cipher => chacha20.new(key(), "012345678901", 1) or panic("chacha20")
fn mac() -> poly1305.Mac => poly1305.new(key()) or panic("poly1305")
fn context() -> hpke.Context {
    let s = hpke.Suite{ kem: hpke.Kem.X25519, kdf: hpke.Kdf.Sha256, aead: hpke.Aead.ChaCha20Poly1305 }
    let (_, pk) = hpke.generate(hpke.Kem.X25519) or panic("generate")
    let (_, ctx) = hpke.sender(s, pk, "info", hpke.base()) or panic("sender")
    return ctx
}

fn yes(r: ffi.c_int) -> string => if r == 1 { "zero" } else { "KEPT" }

fn chacha_() -> string {
    let mut out = [string][]
    let mut at = 0
    {
        let mut c = cipher()
        unsafe { at = ffi.address(&c) }
    }
    unsafe { out.push("local " + yes(dxtest_zero_chacha(at as u64, 0))) }
    let mut h = HoldC{ c: Some(cipher()) }
    unsafe { at = ffi.address(&h.c) }
    h.c = None
    unsafe { out.push("field " + yes(dxtest_zero_chacha(at as u64, 1))) }
    let mut o: Option[chacha20.Cipher] = Some(cipher())
    unsafe { at = ffi.address(&o) }
    o = None
    unsafe { out.push("payload " + yes(dxtest_zero_chacha(at as u64, 1))) }
    let mut l = [chacha20.Cipher][]
    l.push(cipher())
    unsafe { at = ffi.address(&l[0]) }
    l.clear()
    unsafe { out.push("slot " + yes(dxtest_zero_chacha(at as u64, 0))) }
    return strings_join(out)
}

fn poly_() -> string {
    let mut out = [string][]
    let mut at = 0
    {
        let mut m = mac()
        unsafe { at = ffi.address(&m) }
    }
    unsafe { out.push("local " + yes(dxtest_zero_poly(at as u64, 0))) }
    let mut h = HoldP{ m: Some(mac()) }
    unsafe { at = ffi.address(&h.m) }
    h.m = None
    unsafe { out.push("field " + yes(dxtest_zero_poly(at as u64, 1))) }
    let mut o: Option[poly1305.Mac] = Some(mac())
    unsafe { at = ffi.address(&o) }
    o = None
    unsafe { out.push("payload " + yes(dxtest_zero_poly(at as u64, 1))) }
    let mut l = [poly1305.Mac][]
    l.push(mac())
    unsafe { at = ffi.address(&l[0]) }
    l.clear()
    unsafe { out.push("slot " + yes(dxtest_zero_poly(at as u64, 0))) }
    return strings_join(out)
}

fn hpke_() -> string {
    let mut out = [string][]
    let mut at = 0
    {
        let mut x = context()
        unsafe { at = ffi.address(&x) }
    }
    unsafe { out.push("local " + yes(dxtest_zero_hpke(at as u64, 0))) }
    let mut h = HoldH{ x: Some(context()) }
    unsafe { at = ffi.address(&h.x) }
    h.x = None
    unsafe { out.push("field " + yes(dxtest_zero_hpke(at as u64, 1))) }
    let mut o: Option[hpke.Context] = Some(context())
    unsafe { at = ffi.address(&o) }
    o = None
    unsafe { out.push("payload " + yes(dxtest_zero_hpke(at as u64, 1))) }
    let mut l = [hpke.Context][]
    l.push(context())
    unsafe { at = ffi.address(&l[0]) }
    l.clear()
    unsafe { out.push("slot " + yes(dxtest_zero_hpke(at as u64, 0))) }
    return strings_join(out)
}

fn strings_join(l: List[string]) -> string {
    let mut s = ""
    for i in 0..l.len() {
        if i > 0 { s += ", " }
        s += l[i]
    }
    return s
}

fn main() {
    println(f"chacha20.Cipher: {chacha_()}")
    println(f"poly1305.Mac: {poly_()}")
    println(f"hpke.Context: {hpke_()}")
}
`

// dropInPlaceHooks are the test's C: each reads the bytes of a value of
// its type where it lay, or of an Option's payload, and says whether
// all are zero. The types are the program's own, from the unit it is
// appended to.
const dropInPlaceHooks = `
static int dxtest_allzero(const unsigned char *p, unsigned long n) {
	for (unsigned long i = 0; i < n; i++) if (p[i] != 0) return 0;
	return 1;
}
#define DXTEST_HOOK(fn, T, O) \
int fn(uint64_t a, int payload) { \
	const unsigned char *p = (const unsigned char *)(uintptr_t)a; \
	if (payload) p += sizeof(O) - sizeof(T); \
	return dxtest_allzero(p, sizeof(T)); \
}
DXTEST_HOOK(dxtest_zero_chacha, dxt_crypto_chacha20_Cipher, dxt_Option_crypto_chacha20_Cipher)
DXTEST_HOOK(dxtest_zero_poly, dxt_crypto_poly1305_Mac, dxt_Option_crypto_poly1305_Mac)
DXTEST_HOOK(dxtest_zero_hpke, dxt_crypto_hpke_Context, dxt_Option_crypto_hpke_Context)
`

// TestDropWipesInPlace runs dropInPlaceSource under both backends and
// finds every storage zeroed after the drop.
func TestDropWipesInPlace(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "inplace.dx", []byte(dropInPlaceSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	const all = "local zero, field zero, payload zero, slot zero"
	want := "chacha20.Cipher: " + all + "\npoly1305.Mac: " + all + "\nhpke.Context: " + all + "\n"
	run := func(t *testing.T, bin string) {
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileC(t, c+dropInPlaceHooks, Links(info)...))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(bc, "dxt_crypto_hpke_Context") {
			t.Fatalf("the C unit of the LLVM build does not define the types the hooks read")
		}
		run(t, compileLLVM(t, bc+dropInPlaceHooks, ll, Links(info)...))
	})
}
