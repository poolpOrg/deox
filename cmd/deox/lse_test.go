package main

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

// arm64Atomics are the atomic instructions of an arm64 object, by kind:
// LSE's single instructions (ARMv8.1-A), and the ARMv8.0-A exclusives'
// load and store.
var arm64Atomics = map[string]*regexp.Regexp{
	"ldadd":     regexp.MustCompile(`(?m)\tldadd[a-z]*\t`),
	"ldset":     regexp.MustCompile(`(?m)\tldset[a-z]*\t`),
	"exclusive": regexp.MustCompile(`(?m)\t(ld[a]?xr|st[l]?xr)[bh]?\t`),
}

// TestArm64LSEAtomics: an arm64 host whose cores all have LSE gives
// -march=armv8.1-a through $DEOX_CFLAGS, and the freestanding build's
// atomics, the runtime's counters and a program's atomic calls, are
// then LSE's ldadd and ldset with no exclusive left; without it they
// are the exclusives, inline, and no LSE instruction
// (docs/freestanding.md, #2374). atomics.dx is built for none/arm64 by
// both backends, as the flag reaches the C units and the IR unit, and
// each object's disassembly is read.
func TestArm64LSEAtomics(t *testing.T) {
	// A freestanding build joins its objects with ld.lld, as
	// TestArmAtomics's do: without either tool this skips, and quick's
	// edited pass runs it again with the driver job's tools.
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	objdump := objdumpFor("arm64")
	if objdump == "" {
		t.Skip("no objdump for arm64")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src, _ := filepath.Abs("testdata/freestanding/atomics.dx")
	for _, backend := range []string{"c", "llvm"} {
		for _, lse := range []bool{false, true} {
			name := backend + "/exclusives"
			flags := "-ffunction-sections -fdata-sections"
			if lse {
				name = backend + "/armv8.1-a"
				flags += " -march=armv8.1-a"
			}
			t.Run(name, func(t *testing.T) {
				t.Setenv("DEOX_CFLAGS", flags)
				obj := filepath.Join(dir, filepath.Base(name)+"-"+backend+".o")
				if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "none/arm64", "-o", obj, src); code != 0 {
					t.Fatalf("deox build -target none/arm64: exit %d\n%s%s", code, out, errs)
				}
				dis, err := exec.Command(objdump, "-d", obj).Output()
				if err != nil {
					t.Fatal(err)
				}
				count := map[string]int{}
				for kind, re := range arm64Atomics {
					count[kind] = len(re.FindAll(dis, -1))
				}
				t.Logf("%s: %d ldadd, %d ldset, %d exclusive loads and stores", name, count["ldadd"], count["ldset"], count["exclusive"])
				if lse {
					if count["ldadd"] == 0 || count["ldset"] == 0 || count["exclusive"] != 0 {
						t.Errorf("with -march=armv8.1-a: %d ldadd, %d ldset and %d exclusives; want ldadd and ldset, and no exclusive", count["ldadd"], count["ldset"], count["exclusive"])
					}
				} else if count["exclusive"] == 0 || count["ldadd"] != 0 || count["ldset"] != 0 {
					t.Errorf("without it: %d exclusives, %d ldadd and %d ldset; want the exclusives alone", count["exclusive"], count["ldadd"], count["ldset"])
				}
			})
		}
	}
}
