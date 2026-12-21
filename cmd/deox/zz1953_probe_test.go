package main

// A diagnostic for #1953, removed before the pull request leaves draft:
// what gcc makes of main.work in a -O -profile build on an arm64 host.

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProbe1953(t *testing.T) {
	if runtime.GOARCH != "arm64" && os.Getenv("DEOX_PROBE_1953") == "" {
		t.Skip("the #1953 diagnostic is for an arm64 host")
	}
	drv, cache := driver(t), sharedCache(t)
	src, _ := filepath.Abs("testdata/prof.dx")
	std, _ := filepath.Abs("../../std")
	bin := filepath.Join(t.TempDir(), "profile")
	cmd := exec.Command(drv, "build", "-O", "-profile", "-o", bin, src)
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	show := func(name string, args ...string) string {
		out, err := exec.Command(name, args...).CombinedOutput()
		t.Logf("$ %s %s (err %v)\n%s", name, strings.Join(args, " "), err, out)
		return string(out)
	}
	show("cc", "--version")
	show("sh", "-c", "cc -Q --help=target -O2 -fno-omit-frame-pointer -mno-omit-leaf-frame-pointer | grep -E 'omit-leaf|branch-protection|outline'")
	show("sh", "-c", "cc -Q --help=optimizers -O2 -fno-omit-frame-pointer | grep -E 'omit-frame|shrink-wrap|ipa-split|partial-inlining|ipa-sra|optimize-sibling'")
	syms := show("sh", "-c", "nm "+bin+" | grep -E 'dxe_main_f_(work|main|spin|cold)|dx_task_entry'")
	for _, line := range strings.Split(syms, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || (f[1] != "T" && f[1] != "t") {
			continue
		}
		show("sh", "-c", "objdump -d --disassemble='"+f[2]+"' "+bin+" | head -150")
	}
	// A profile of the hot mode, folded, as TestProfCommand reads it.
	prof := filepath.Join(t.TempDir(), "cpu.prof")
	run := exec.Command(bin, "hot", "40")
	run.Env = append(os.Environ(), "DEOX_CPUPROFILE="+prof, "DEOX_CPUPROFILE_HZ=250")
	if out, err := run.CombinedOutput(); err != nil {
		t.Logf("run: %v\n%s", err, out)
	}
	show(drv, "prof", "-collapsed", prof)
}
