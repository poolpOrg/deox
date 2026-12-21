package cgen

import (
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// aesGcmEdgeSrc seals and opens through std/crypto/aesgcm what the C of
// aesGcmEdge hands it: strings whose bytes end where a PROT_NONE page
// begins.
const aesGcmEdgeSrc = `import "crypto/aesgcm"

extern "c" fn edge_run() -> int

fn sealer(pt: string) -> string {
    let c = aesgcm.new("0123456789abcdef") or panic("key")
    return c.seal("twelve bytes", pt, "aad") or panic("seal")
}

fn opener(sealed: string) -> string {
    let c = aesgcm.new("0123456789abcdef") or panic("key")
    return c.open("twelve bytes", sealed, "aad") or "refused"
}

fn main() {
    // Each called once from deox, so that each is compiled.
    discard sealer("x")
    discard opener("x")
    let mut r = 0
    unsafe { r = edge_run() }
    println(f"{r} wrong")
}
`

// aesGcmEdge is the C that runs them: for every length from 1 to 1100,
// a plaintext whose last byte is the last of a page whose next page is
// PROT_NONE is sealed, and the message sealed, put the same way, is
// opened. Each against the same call on a copy of the bytes in the
// heap. A load past the end of the data, a whole vector where the tail
// kernel has load_first, faults. The string is a buffer of its own,
// immortal, so that nothing counts it or frees it.
const aesGcmEdge = `
#include <sys/mman.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
static dx_string edge_at(unsigned char *end, const unsigned char *bytes, dx_size n) {
	unsigned char *data = end - n;
	memcpy(data, bytes, n);
	uintptr_t h = ((uintptr_t)data - sizeof(dx_strbuf)) & ~(uintptr_t)63;
	dx_strbuf *b = (dx_strbuf *)h;
	b->hdr.count = 1;
	b->hdr.flags = DX_IMMORTAL;
	b->hdr.xl = 0;
	dx_size off = (dx_size)(data - (unsigned char *)b->data);
	b->len = off + n;
	b->cap = off + n;
	return (dx_string){ b, off, n };
}
static int edge_same(dx_string a, dx_string b) {
	return a.len == b.len && memcmp(a.buf->data + a.off, b.buf->data + b.off, a.len) == 0;
}
dx_int edge_run(void) {
	long ps = sysconf(_SC_PAGESIZE);
	unsigned char *base = mmap(NULL, 2 * ps, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
	if (base == MAP_FAILED || mprotect(base + ps, ps, PROT_NONE) != 0) return -1;
	unsigned char *end = base + ps;
	/* EDGE_PLANT reads the first byte past the page instead: the fault
	 * the test rests on, which the run must be seen to take. */
	if (getenv("EDGE_PLANT")) return *(volatile unsigned char *)end;
	unsigned char pt[1100], sealed[1116];
	dx_int wrong = 0;
	for (int i = 0; i < 1100; i++) pt[i] = (unsigned char)(i * 7 + 3);
	for (dx_size n = 1; n <= 1100; n++) {
		dx_string want = dxe_main_f_sealer(dx_str_from((const char *)pt, n));
		dx_string got = dxe_main_f_sealer(edge_at(end, pt, n));
		wrong += !edge_same(want, got);
		memcpy(sealed, want.buf->data + want.off, want.len);
		dx_string plain = dxe_main_f_opener(edge_at(end, sealed, want.len));
		wrong += plain.len != n || memcmp(plain.buf->data + plain.off, pt, n) != 0;
	}
	return wrong;
}
`

// TestAesGcmTailEdge checks that AES-GCM's kernels read no byte past a
// message's end (#1248, step 5): seal and open of every length from 1
// to 1100 against a PROT_NONE page, under gcc and clang. The LLVM
// backend compiles the kernels, which have @cpu, as C with clang, so
// the clang build is the code the LLVM backend runs. Both at -O2, where
// a compiler could widen a masked load. On a host with
// AVX-512 the tail kernel runs, and its object reads the data with
// load_first: vmovdqu8 under a k register, zeroing, once for each of
// its eight vectors. On arm64 the same seal and open run against the
// page: there the one-pass kernels are not built (aesgcm_hw.gcm says
// so), so it is the tail reads of AES-GCM's other path, with or without
// the AES instructions, that the page holds; the disassembly part is
// amd64's with AVX-512 alone. Each run also reads, planted, the first
// byte past the page, and must fault: the test can see an over-read.
func TestAesGcmTailEdge(t *testing.T) {
	needCC(t)
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("the harness is linux/amd64's and linux/arm64's")
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: runtime.GOARCH}}, "aesgcm_edge.dx", []byte(aesGcmEdgeSrc))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	// As TestSimdFirstEdge: the harness runs on the system stack, where
	// the prologue's check of a task stack's end does not apply.
	const header = "#include \"deox.h\"\n"
	if !strings.Contains(c, header) {
		t.Fatalf("the C does not include deox.h as %q", header)
	}
	c = strings.Replace(c, header, header+"#undef DX_STACK_CHECK\n#define DX_STACK_CHECK() ((void)0)\n", 1)
	avx := runtime.GOARCH == "amd64" && hostAVX512(t)
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err != nil {
			continue
		}
		t.Run(cc, func(t *testing.T) {
			t.Parallel()
			bin := compileCWith(t, cc, []string{"-O2"}, c+aesGcmEdge)
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil || string(out) != "0 wrong\n" {
				t.Fatalf("run: %v\n%s", err, out)
			}
			plant := exec.Command(bin)
			plant.Env = append(os.Environ(), "EDGE_PLANT=1")
			if out, err := plant.CombinedOutput(); err == nil {
				t.Errorf("the planted read past the page did not fault: %q", out)
			} else if !faulted(err) {
				t.Errorf("the planted read past the page ended, but not by a fault: %v %q", err, out)
			}
			if !avx {
				return
			}
			dis, err := exec.Command("objdump", "-d", "--no-show-raw-insn", bin).CombinedOutput()
			if err != nil {
				t.Skipf("objdump: %v", err)
			}
			// tail512 holds a secret (Held, #1520), so its code is the
			// scrub's body, NAME_sb, behind an entry under its name.
			body := disasmOf(string(dis), "dxe_crypto_internal_aesgcm_hw_f_tail512_sb")
			if body == "" {
				body = disasmOf(string(dis), "dxe_crypto_internal_aesgcm_hw_f_tail512")
			}
			if body == "" {
				t.Fatalf("no tail512 in the object")
			}
			masked := regexp.MustCompile(`vmovdqu8 \S*\(%r\w+(,%r\w+,1)?\),%zmm\d+\{%k\d\}\{z\}`).FindAllString(body, -1)
			if len(masked) < 8 {
				t.Errorf("tail512 has %d masked zeroing loads, where each of its eight vectors has one:\n%s", len(masked), strings.Join(masked, "\n"))
			}
		})
	}
}

// TestAesGcmWipesAtTheOneReturn keeps true what the 512-bit kernels'
// wipes rest on (#1381): seal512 and open512 copy their round keys out
// of their sync.Frozen box (#608 step 12, part 9), and
// tail512 its round keys and powers, into locals, and wipe them, and tail512's block of
// plaintext on open, just before their one return at the end, not by
// onexit, whose machinery cost 260 to 290 instructions a call. So
// between the first copy and that return there is no other return and
// no `?`, and the wipes stand right before it. open512 has no block:
// it decrypts each turn straight into out (#1459), and a block that
// came back would hold plaintext with nothing to wipe it.
func TestAesGcmWipesAtTheOneReturn(t *testing.T) {
	src, err := os.ReadFile("../../std/crypto/internal/aesgcm_hw/hw_amd64.dx")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	for _, k := range []struct {
		fn, copy, ret string
		wipes         []string
	}{
		{"seal512", "let mut rk = k.get().rk512", "return 512 * turns", []string{"subtle.wipe(&rk)"}},
		{"open512", "let mut rk = k.get().rk512", "return 512 * turns", []string{"subtle.wipe(&rk)"}},
		{"tail512", "let mut ps = pw.get().s512", "return r", []string{"subtle.wipe(&ps)", "subtle.wipe(&pk)", "subtle.wipe(&rk)", "if !seal { subtle.wipe(&blk) }"}},
	} {
		at := strings.Index(text, "fn "+k.fn+"(")
		if at < 0 {
			t.Fatalf("no %s", k.fn)
		}
		body := text[at:]
		body = body[:strings.Index(body, "\n}\n")+1]
		if k.fn == "open512" && regexp.MustCompile(`\[512\]u8\{\}|\.store\(&`).MatchString(body) {
			t.Errorf("open512 stores into an array of its own, a copy of the plaintext on its stack that nothing wipes; it decrypts into out (#1459)")
		}
		from := strings.Index(body, k.copy)
		to := strings.LastIndex(body, "\n    "+k.ret+"\n")
		if from < 0 || to < 0 || to < from {
			t.Fatalf("%s: no %q, or no %q after it at the end", k.fn, k.copy, k.ret)
		}
		between := body[from:to]
		for _, line := range strings.Split(between, "\n") {
			code := line
			if i := strings.Index(code, "//"); i >= 0 {
				code = code[:i]
			}
			if regexp.MustCompile(`\breturn\b`).MatchString(code) || regexp.MustCompile(`\)\?`).MatchString(code) {
				t.Errorf("%s: a way out between the copy of the keys and the return, which would skip their wipe: %s", k.fn, strings.TrimSpace(line))
			}
		}
		var last []string
		for _, line := range strings.Split(strings.TrimRight(between, "\n"), "\n") {
			last = append(last, strings.TrimSpace(line))
		}
		if len(last) < len(k.wipes) || strings.Join(last[len(last)-len(k.wipes):], "\n") != strings.Join(k.wipes, "\n") {
			t.Errorf("%s: the wipes are not right before the return; it ends with:\n%s", k.fn, strings.Join(last[max(0, len(last)-len(k.wipes)):], "\n"))
		}
	}
	// The kernels whose frames hold the powers past the scrub's reach in
	// a release build hold a secret, so that the scrub zeroes their
	// frames, their copies and their spills (#1520): seal512 and
	// open512, and the 256-bit kernels. A probe of the frames holds
	// what that covers (internal/testrun, TestAesGcmFrames).
	for _, fn := range []string{"seal512", "open512", "seal256", "open256"} {
		at := strings.Index(text, "fn "+fn+"(")
		if at < 0 {
			t.Fatalf("no %s", fn)
		}
		body := text[at:]
		body = body[:strings.Index(body, "\n}\n")+1]
		if !strings.Contains(body, "\n    let held = Held{ b: 0 }\n") {
			t.Errorf("%s holds no Held: the scrub would not reach its frame (#1520)", fn)
		}
	}
}
