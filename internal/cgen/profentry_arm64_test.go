//go:build linux && arm64

package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestProfRetAddrStripsPAC signs a code address with paciasp, as a
// function under -mbranch-protection signs x30 on its way in, and checks
// that dx_ret_addr, which the profiler's signal handler and its frame
// walk apply to every return address they take, gives the address back.
// It logs whether the address was signed at all: a core without pointer
// authentication runs paciasp as a no-op, and the check holds trivially
// there (#1953, #1952). The file is arm64 Linux's alone, so that no
// other host lists the test and skips it.
func TestProfRetAddrStripsPAC(t *testing.T) {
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
