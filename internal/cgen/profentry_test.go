package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// a64Seq is a run of arm64 instructions, as clang assembles them, and at
// each one whether a sample there finds x29 still (or again) the
// caller's frame pointer, so that the profiler takes the caller from x30
// (dx_a64_frameless_at, runtime/deox.c, #1953).
type a64Seq struct {
	name  string
	words []uint32
	want  []bool
}

var a64Seqs = []a64Seq{
	{"gcc, -mbranch-protection: paciasp; stp pre; mov x29", []uint32{
		0xd503233f, // paciasp
		0xa9bd7bfd, // stp x29, x30, [sp, #-48]!
		0x910003fd, // mov x29, sp
		0xa90153f3, // stp x19, x20, [sp, #16]
		0xf9400ba0, // ldr x0, [x29, #16]
		0x94000000, // bl
	}, []bool{true, true, true, false, false, false}},
	{"gcc, a large frame: bti c; sub sp; stp offset; add x29", []uint32{
		0xd503245f, // bti c
		0xd10183ff, // sub sp, sp, #96
		0xa9047bfd, // stp x29, x30, [sp, #64]
		0x910103fd, // add x29, sp, #64
		0xa90107e0, // stp x0, x1, [sp, #16]
		0x94000000, // bl
	}, []bool{true, true, true, true, false, false}},
	{"clang: callee-saved stp before mov x29", []uint32{
		0xa9bd7bfd, // stp x29, x30, [sp, #-48]!
		0xa90157f6, // stp x22, x21, [sp, #16]
		0x6d0127e8, // stp d8, d9, [sp, #16]
		0xf9000bf3, // str x19, [sp, #16]
		0x910003fd, // mov x29, sp
		0x910043e0, // add x0, sp, #16
	}, []bool{true, true, true, true, true, false}},
	{"an epilogue: callee-saved ldp; ldp x29 post; autiasp; ret", []uint32{
		0xf9400ba0, // ldr x0, [x29, #16]
		0xa94157f6, // ldp x22, x21, [sp, #16]
		0x6d4127e8, // ldp d8, d9, [sp, #16]
		0xa8c37bfd, // ldp x29, x30, [sp], #48
		0xd50323bf, // autiasp
		0xd65f03c0, // ret
	}, []bool{false, false, false, false, true, true}},
	{"a large frame's epilogue: ldp x29 offset; add sp; retaa", []uint32{
		0xa9447bfd, // ldp x29, x30, [sp, #64]
		0xf9400bf3, // ldr x19, [sp, #16]
		0x910183ff, // add sp, sp, #96
		0xd65f0bff, // retaa
	}, []bool{false, true, true, true}},
	{"a leaf with no record", []uint32{
		0x910043e0, // add x0, sp, #16
		0xf84107f3, // ldr x19, [sp], #16
		0xd65f03c0, // ret
	}, []bool{false, true, true}},
	{"an epilogue restoring x29 by ldr", []uint32{
		0xf9400bf3, // ldr x19, [sp, #16]
		0xf9400bfd, // ldr x29, [sp, #16]
		0x910183ff, // add sp, sp, #96
		0xd65f03c0, // ret
	}, []bool{false, false, true, true}},
	{"an epilogue restoring x29 and x30 in other pairs", []uint32{
		0xa9414ffd, // ldp x29, x19, [sp, #16]
		0xf84107fe, // ldr x30, [sp], #16
		0xd65f03c0, // ret
	}, []bool{false, false, true}},
	{"x29 as an ldp's second register", []uint32{
		0xa94177f3, // ldp x19, x29, [sp, #16]
		0xd65f03c0, // ret
	}, []bool{false, true}},
	{"single d registers: str d in a prologue, ldr d in an epilogue", []uint32{
		0xa9bd7bfd, // stp x29, x30, [sp, #-48]!
		0xfd000be8, // str d8, [sp, #16]
		0x910003fd, // mov x29, sp
		0xfd400be8, // ldr d8, [sp, #16]
		0xa8c37bfd, // ldp x29, x30, [sp], #48
		0xd65f03c0, // ret
	}, []bool{true, true, true, false, false, true}},
	{"the body: stores to sp before a call, and bti j", []uint32{
		0xd503249f, // bti j
		0xa90107e0, // stp x0, x1, [sp, #16]
		0xf9000bf3, // str x19, [sp, #16]
		0x94000000, // bl
		0xd65f03c0, // ret
	}, []bool{false, false, false, false, true}},
}

// TestProfEntryArm64 holds dx_a64_frameless_at to each instruction of
// a64Seqs, on any host: the function reads words, not the machine.
func TestProfEntryArm64(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the guard page is mmap's and mprotect's")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	var b strings.Builder
	b.WriteString("#include \"deox.c\"\n#include <sys/mman.h>\n#include <unistd.h>\nint main(void) {\n\tint bad = 0;\n")
	for i, s := range a64Seqs {
		if len(s.words) != len(s.want) {
			t.Fatalf("%s: %d words, %d answers", s.name, len(s.words), len(s.want))
		}
		var words []string
		for _, w := range s.words {
			words = append(words, fmt.Sprintf("0x%08xu", w))
		}
		// Padded with a word that matches no form, as a scan past the
		// sequence would find the next instruction.
		// Aligned so that no sequence, with its padding, crosses a 4 KiB
		// block, where the scan stops by design.
		fmt.Fprintf(&b, "\tstatic const uint32_t s%d[] __attribute__((aligned(64))) = { %s, 0x94000000u, 0x94000000u, 0x94000000u, 0x94000000u, 0x94000000u, 0x94000000u, 0x94000000u, 0x94000000u };\n", i, strings.Join(words, ", "))
		for j, want := range s.want {
			v := 0
			if want {
				v = 1
			}
			fmt.Fprintf(&b, "\tif (dx_a64_frameless_at(s%d + %d) != %d) { printf(\"%%s, at %d: want %d\\n\", %q); bad = 1; }\n", i, j, v, j, v, s.name)
		}
	}
	// A prologue whose mov x29, sp is on the next page, which is mapped
	// with no access: the scan must stop at the end of the block that
	// holds the instruction it starts on, and not read the next page.
	b.WriteString(`	long pg = sysconf(_SC_PAGESIZE);
	uint8_t *two = mmap(NULL, 2 * pg, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
	if (two == MAP_FAILED) { printf("mmap failed\n"); return 1; }
	uint32_t *end = (uint32_t *)(two + pg);
	end[-3] = 0xa9bd7bfdu; /* stp x29, x30, [sp, #-48]! */
	end[-2] = 0xa90157f6u; /* stp x22, x21, [sp, #16] */
	end[-1] = 0xa90153f3u; /* stp x19, x20, [sp, #16] */
	if (mprotect(two + pg, pg, PROT_NONE) != 0) { printf("mprotect failed\n"); return 1; }
	for (int k = 1; k <= 3; k++)
		if (dx_a64_frameless_at(end - k)) { printf("at the page's end - %d words: the scan answered past the page\n", k); bad = 1; }
	/* The same three words with the mov x29 inside the block: true. */
	static const uint32_t in[] __attribute__((aligned(64))) = { 0xa9bd7bfdu, 0xa90157f6u, 0xa90153f3u, 0x910003fdu };
	if (!dx_a64_frameless_at(in)) { printf("the prologue inside one block: want 1\n"); bad = 1; }
`)
	b.WriteString("\treturn bad;\n}\n")
	dir := t.TempDir()
	h, rt := Runtime()
	for name, content := range map[string]string{"deox.h": h, "deox.c": rt, "profentry.c": b.String()} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "profentry")
	args := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-o", bin, filepath.Join(dir, "profentry.c"), "-I", dir, "-lm"}
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestProfRetAddrStripsPAC signs a code address with paciasp, as a
// function under -mbranch-protection signs x30 on its way in, and checks
// that dx_ret_addr, which the profiler's signal handler and its frame
// walk apply to every return address they take, gives the address back.
// It logs whether the address was signed at all: a core without pointer
// authentication runs paciasp as a no-op, and the check holds trivially
// there (#1953, #1952).
func TestProfRetAddrStripsPAC(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "arm64" {
		t.Skip("pointer authentication is an arm64 Linux host's")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	const prog = `#include "deox.c"
static void dx_pac_target(void) {}
int main(void) {
	uintptr_t v = (uintptr_t)&dx_pac_target + 4;
	register uintptr_t r __asm__("x30") = v;
	__asm__ volatile("hint #25" : "+r"(r)); /* paciasp: x30 signed, with sp for its modifier */
	uintptr_t s = r;
	uintptr_t back = dx_ret_addr(s);
	printf("signed: %s\n", s != v ? "true" : "false");
	if (back != v) {
		printf("dx_ret_addr(%#lx) = %#lx, want %#lx\n", (unsigned long)s, (unsigned long)back, (unsigned long)v);
		return 1;
	}
	return 0;
}
`
	dir := t.TempDir()
	h, rt := Runtime()
	for name, content := range map[string]string{"deox.h": h, "deox.c": rt, "pac.c": prog} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "pac")
	args := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-o", bin, filepath.Join(dir, "pac.c"), "-I", dir, "-lm"}
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s", err, out)
	}
	out, err := exec.Command(bin).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("%v", err)
	}
}
