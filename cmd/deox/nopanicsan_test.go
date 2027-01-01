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
// A fresh cache, so that the units are measured in this run.
func TestNopanicUnderSanitizer(t *testing.T) {
	if testing.Short() {
		t.Skip("builds std/crypto/mldsa under a sanitizer")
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
			if err != nil && !strings.Contains(text, "frame estimate") && !strings.Contains(text, "ERROR: ") && (strings.Contains(text, "asan") || strings.Contains(text, "sanitize")) {
				t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", text)
			}
			if err != nil || strings.TrimSpace(text) != "true" {
				t.Errorf("under AddressSanitizer: %v\n%s", err, text)
			}
		})
	}
}

const sanitizedSign = `import "crypto/mldsa"

fn main() {
    let sk = mldsa.generate44()
    let sig = sk.sign("hello", "") or { panic("sign") }
    println(f"{sig.len() > 0}")
}
`
