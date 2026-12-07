package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFloatTextInBounds: a float printed under a spec whose text runs
// past any small buffer, a %f of 1e300 or of the largest float, a
// subnormal to 200 places, reads and writes only its own memory, under
// AddressSanitizer with both backends, and gives the same text with
// each. The hosted runtime once formatted with snprintf into 128 bytes
// and pushed the length snprintf would have written, which put stack
// bytes, pointers among them, into the string.
func TestFloatTextInBounds(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs(filepath.Join("testdata", "fmtfloat.dx"))
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"1e300", "1.7976931348623157e308", "-1.7976931348623157e308", "5e-324", "2.2250738585072014e-308", "0.1", "-0", "nan", "inf"}
	dir := t.TempDir()
	var first, firstName string
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := llvmClang(); err != nil {
					t.Skip("no clang for the LLVM backend")
				}
			}
			bin := filepath.Join(dir, "fmtfloat-"+backend)
			build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
			build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address -g")
			if out, err := build.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize") {
					t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
				}
				t.Fatalf("build: %v\n%s", err, out)
			}
			run := exec.Command(bin, args...)
			run.Env = append(os.Environ(), "ASAN_OPTIONS=detect_leaks=0")
			var out, errs strings.Builder
			run.Stdout, run.Stderr = &out, &errs
			if err := run.Run(); err != nil || strings.Contains(errs.String(), "AddressSanitizer") {
				t.Fatalf("%v\n%s", err, errs.String())
			}
			text := out.String()
			if !strings.HasPrefix(text, "1000000000000000052504760255204420248704468581108159154915854115511802457988908195786371375080447864043704443832883878176942523235360430575644792184786706982848387200926575803737830233794788090059368953234970799945081119038967640880074652742780142494579258788820056842838115669472196386865459400540160.000000\n") {
				t.Errorf("1e300 under f:\n%.400s", text)
			}
			if strings.ContainsRune(text, 0) {
				t.Errorf("the text holds a NUL byte")
			}
			if first == "" {
				first, firstName = text, backend
			} else if text != first {
				t.Errorf("%s prints other text than %s", backend, firstName)
			}
		})
	}
}
