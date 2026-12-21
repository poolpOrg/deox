package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	var b strings.Builder
	b.WriteString("#include \"deox.c\"\nint main(void) {\n\tint bad = 0;\n")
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
		fmt.Fprintf(&b, "\tstatic const uint32_t s%d[] = { %s, 0x94000000u, 0x94000000u, 0x94000000u, 0x94000000u, 0x94000000u, 0x94000000u, 0x94000000u, 0x94000000u };\n", i, strings.Join(words, ", "))
		for j, want := range s.want {
			v := 0
			if want {
				v = 1
			}
			fmt.Fprintf(&b, "\tif (dx_a64_frameless_at(s%d + %d) != %d) { printf(\"%%s, at %d: want %d\\n\", %q); bad = 1; }\n", i, j, v, j, v, s.name)
		}
	}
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
