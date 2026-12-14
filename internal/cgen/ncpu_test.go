package cgen

import (
	"github.com/poolpOrg/deox/internal/target"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestCgroupCPUs: the workers a cgroup's CPU limit allows, from the text
// of cpu.max (and of cgroup v1's quota and period, joined the same way):
// the quota over the period, rounded up, and 0 where there is no limit.
func TestCgroupCPUs(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the cgroup limit is read on Linux")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	const prog = `#include "deox.c"
int main(void) {
	static const struct { const char *text; int want; } cases[] = {
		{"max 100000\n", 0},
		{"800000 100000\n", 8},
		{"150000 100000\n", 2},
		{"100000 100000\n", 1},
		{"50000 100000\n", 1},
		{"1 100000\n", 1},
		{"3200000 100000\n", 32},
		{"-1 100000\n", 0},
		{"0 100000\n", 0},
		{"100000 0\n", 0},
		{"100000\n", 0},
		{"", 0},
		{"what\n", 0},
	};
	int bad = 0;
	for (size_t i = 0; i < sizeof cases / sizeof cases[0]; i++) {
		int got = dx_cgroup_cpus(cases[i].text);
		if (got != cases[i].want) {
			printf("dx_cgroup_cpus(\"%s\") = %d, want %d\n", cases[i].text, got, cases[i].want);
			bad = 1;
		}
	}
	return bad;
}
`
	dir := t.TempDir()
	h, rt := Runtime()
	for name, content := range map[string]string{"deox.h": h, "deox.c": rt, "ncpu.c": prog} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "ncpu")
	args := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-o", bin, filepath.Join(dir, "ncpu.c"), "-I", dir, "-lm"}
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
