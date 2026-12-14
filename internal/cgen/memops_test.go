package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

const memopsSrc = `import "atomic"
import "volatile"

@noinline fn twice(p: *mut u32) {
    unsafe {
        volatile.write(p, 1)
        volatile.write(p, 2)
    }
}

@noinline fn poll(p: *u8) -> u8 {
    unsafe {
        let a = volatile.read(p)
        let b = volatile.read(p)
        return a | b
    }
}

fn main() {
    let mut r: u32 = 0
    let mut s: u8 = 0
    let mut n: i64 = 0
    let mut h: u16 = 0
    unsafe {
        twice(&r)
        let x = poll(&s)
        atomic.store(&n, 1, atomic.Order.Release)
        let a = atomic.load(&n, atomic.Order.Acquire)
        let b = atomic.load(&h, atomic.Order.Relaxed)
        let c = atomic.swap(&n, 2, atomic.Order.SeqCst)
        let d = atomic.fetch_add(&n, 3, atomic.Order.AcqRel)
        let e = atomic.compare_swap(&n, 5, 6, atomic.Order.Release)
        let f = atomic.compare_swap(&n, 6, 7, atomic.Order.AcqRel)
        println(f"{x} {a} {b} {c} {d} {e} {f}")
    }
    atomic.fence(atomic.Order.Acquire)
    atomic.fence(atomic.Order.SeqCst)
}
`

// TestMemOpsCode reads what both backends make of volatile and atomic
// (docs/freestanding.md, step 4): a volatile access through a volatile
// pointer of the pointee's width, and each atomic with the order
// written at its call, a compare_swap's failure order the one that
// only reads. Where clang can build for x86-64 and arm64, two volatile
// stores to one place stay two stores at -O2, and two loads two loads,
// one of them perhaps an operand of the instruction that uses it.
func TestMemOpsCode(t *testing.T) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "memops.dx", []byte(memopsSrc))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"*(volatile dx_u32 *)(p_p) = ((dx_u32)1LL);",
		"*(volatile dx_u32 *)(p_p) = ((dx_u32)2LL);",
		"(*(const volatile dx_u8 *)(p_p))",
		"__atomic_store_n((dx_i64 *)(&n_",
		", __ATOMIC_RELEASE);",
		"__atomic_load_n((const dx_i64 *)(&n_",
		", __ATOMIC_ACQUIRE)",
		"__atomic_load_n((const dx_u16 *)(&h_",
		", __ATOMIC_RELAXED)",
		"__atomic_exchange_n((dx_i64 *)(&n_",
		"__atomic_fetch_add((dx_i64 *)(&n_",
		", __ATOMIC_ACQ_REL)",
		"0, __ATOMIC_RELEASE, __ATOMIC_RELAXED)",
		"0, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)",
		"__atomic_thread_fence(__ATOMIC_ACQUIRE);",
		"__atomic_thread_fence(__ATOMIC_SEQ_CST);",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("the C has no %q", want)
		}
	}
	if t.Failed() {
		t.Logf("C:\n%s", c)
	}

	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, re := range []string{
		`store volatile i32 1, ptr %\S+, align 4`,
		`store volatile i32 2, ptr %\S+, align 4`,
		`= load volatile i8, ptr %\S+, align 1`,
		`store atomic i64 1, ptr %\S+ release, align 8`,
		`= load atomic i64, ptr %\S+ acquire, align 8`,
		`= load atomic i16, ptr %\S+ monotonic, align 2`,
		`= atomicrmw xchg ptr %\S+, i64 2 seq_cst, align 8`,
		`= atomicrmw add ptr %\S+, i64 3 acq_rel, align 8`,
		`= cmpxchg ptr %\S+, i64 5, i64 6 release monotonic, align 8`,
		`= cmpxchg ptr %\S+, i64 6, i64 7 acq_rel acquire, align 8`,
		`fence acquire`,
		`fence seq_cst`,
	} {
		if !regexp.MustCompile(re).MatchString(ll) {
			t.Errorf("the IR has nothing like %s", re)
		}
	}
	if t.Failed() {
		t.Logf("IR:\n%s", ll)
	}

	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("no clang to build the IR")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "memops.ll")
	if err := os.WriteFile(in, []byte(ll), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, arch := range []struct {
		triple, store, load string
	}{
		{"x86_64-linux-gnu", `^\s+movl\s+\$[12], \(%rdi\)`, `^\s+\w+\s+\(%rdi\), %\w+`},
		{"aarch64-linux-gnu", `^\s+str\s+w\d+, \[x0\]`, `^\s+ldrb\s+w\d+, \[x0\]`},
	} {
		out, err := exec.Command(clang, "--target="+arch.triple, "-O2", "-S", "-Wno-override-module", "-o", "-", in).CombinedOutput()
		if err != nil {
			t.Logf("clang cannot build for %s: %v\n%s", arch.triple, err, out)
			continue
		}
		for _, f := range []struct{ name, re string }{{"twice", arch.store}, {"poll", arch.load}} {
			body := asmFunc(string(out), "ll_dxe_main_f_"+f.name)
			if n := len(regexp.MustCompile(`(?m)`+f.re).FindAllString(body, -1)); n != 2 {
				t.Errorf("%s: %s has %d volatile accesses, want 2:\n%s", arch.triple, f.name, n, body)
			}
		}
	}
}

// asmFunc is the text of one function in clang's assembly, from its
// label to the next .size or .cfi_endproc.
func asmFunc(asm, name string) string {
	i := strings.Index(asm, "\n"+name+":")
	if i < 0 {
		return ""
	}
	rest := asm[i+1:]
	if j := strings.Index(rest, ".cfi_endproc"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}
