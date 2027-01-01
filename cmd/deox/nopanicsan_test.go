package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestNopanicUnderSanitizer runs a program that signs with
// std/crypto/mldsa under AddressSanitizer and UndefinedBehaviorSanitizer,
// as CI's sanitizer job tests std: with deox run, whose build keeps the
// functions a release build inlines away. Its @nopanic trees (ct_groups,
// ntt_groups) take more stack as compiled there than their entry checks
// from the source, AddressSanitizer's redzones growing each frame: the
// build was refused with "frame estimate" (#2451's ready run). Measure
// now holds such a build's trees to the need and half the margin below
// the check; framesplit's TestMeasureSanitizedAllowance holds the bound.
// The C backend's row is the one that holds the allowance: with it at
// 0 that row fails, where the LLVM backend's IR frames stay within the
// needs and its row passes either way (asm's review). The LLVM row is
// kept for the build itself, the IR's trees measured under the
// sanitizers and run.
// A fresh cache, so that the units are measured in this run. It skips
// only when the C compiler cannot build and link an empty program with
// the sanitizers (sanitizersLink); any failure of the real run fails.
func TestNopanicUnderSanitizer(t *testing.T) {
	if testing.Short() {
		t.Skip("builds std/crypto/mldsa under a sanitizer")
	}
	if out, ok := sanitizersLink(t, "-fsanitize=address,undefined"); !ok {
		t.Skipf("this C compiler cannot link -fsanitize=address,undefined:\n%s", out)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	dir, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(dir, "sign.dx")
	if err := os.WriteFile(src, []byte(sanitizedSign), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"c", "llvm"} {
		t.Run(b, func(t *testing.T) {
			if b == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			cmd := exec.Command(driver(t), "run", "-backend="+b, src)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address,undefined")
			out, err := cmd.CombinedOutput()
			text := string(out)
			if err != nil || strings.TrimSpace(text) != "true" {
				t.Errorf("under AddressSanitizer: %v\n%s", err, text)
			}
		})
	}
}

// sanitizersLink builds and links an empty C program with flags, with
// the C compiler the driver uses (CC, else cc), and says whether that
// worked, with the compiler's output when it did not: whether the host
// has the sanitizers' runtimes, asked apart from the run under test, so
// that no error of that run is read as their absence.
func sanitizersLink(t *testing.T, flags string) (string, bool) {
	t.Helper()
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "empty.c")
	if err := os.WriteFile(src, []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append(strings.Fields(flags), "-o", filepath.Join(dir, "empty"), src)
	out, err := exec.Command(cc, args...).CombinedOutput()
	return string(out), err == nil
}

const sanitizedSign = `import "crypto/mldsa"

fn main() {
    let sk = mldsa.generate44()
    let sig = sk.sign("hello", "") or { panic("sign") }
    println(f"{sig.len() > 0}")
}
`
