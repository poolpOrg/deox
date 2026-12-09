package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestLLVMBackendIsSanitized builds a program whose own function writes
// past the end of what it allocated, with the LLVM backend under
// AddressSanitizer, and finds the write reported in that function
// (#501). The sanitizer's pass instruments only the functions whose
// attributes ask for it, which the IR's had none of, so the LLVM
// backend's code was never checked and the program ran to its end.
func TestLLVMBackendIsSanitized(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "overflow.dx")
	if err := os.WriteFile(src, []byte(llvmOverflowProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "overflow")
	cmd := exec.Command(driver(t), "build", "-backend=llvm", "-o", bin, src)
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address")
	built, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(built), "asan") || strings.Contains(string(built), "sanitize") {
			t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", built)
		}
		t.Fatalf("build: %v\n%s", err, built)
	}
	// The C unit, instrumented already, is not linked into the IR's
	// module, whose pass would instrument it again (a cached build
	// prints nothing either way).
	if strings.Contains(string(built), "Redundant instrumentation") {
		t.Errorf("the C unit was instrumented twice:\n%s", built)
	}
	out, err := exec.Command(bin).CombinedOutput()
	text := string(out)
	if err == nil || !strings.Contains(text, "heap-buffer-overflow") || !strings.Contains(text, "poke") {
		t.Fatalf("the write past the end, in the IR's own function, was not reported: %v\n%s", err, text)
	}
}

// TestPassSanitizer: which flags turn on a sanitizer that is a pass.
func TestPassSanitizer(t *testing.T) {
	for flags, want := range map[string]bool{
		"-fsanitize=thread":                        true,
		"-O2 -fsanitize=address,undefined":         true,
		"-fsanitize=undefined":                     false,
		"-fsanitize-recover=address":               false,
		"-fsanitize=address -fno-sanitize=address": false,
		"-O2": false,
	} {
		if got := passSanitizer(strings.Fields(flags)); got != want {
			t.Errorf("passSanitizer(%q) = %v, want %v", flags, got, want)
		}
	}
}

// TestProbeKeepsSanitizers: the probe's sanitizer attributes are among
// those put on the IR's functions.
func TestProbeKeepsSanitizers(t *testing.T) {
	ll := "define dso_local void @dx_probe() #0 {\n  ret void\n}\nattributes #0 = { nounwind sanitize_thread uwtable \"frame-pointer\"=\"all\" }\n"
	attrs, _ := parseProbe(ll)
	if len(attrs) != 1 || attrs[0] != "sanitize_thread" {
		t.Errorf("parseProbe kept %q, want [sanitize_thread]", attrs)
	}
}

const llvmOverflowProgram = `import "ffi"

extern "c" fn malloc(size: ffi.c_size_t) -> *mut i64

fn cells(n: int) -> *mut i64 {
    unsafe { return malloc((n * 8) as ffi.c_size_t) }
}

@noinline fn poke(p: *mut i64, i: int) {
    unsafe { *ffi.ptr_at[i64](ffi.address(p) + (i * 8) as int) = 7 }
}

fn main() {
    let p = cells(2)
    poke(p, 1)
    poke(p, 2)
    println("written")
}
`
