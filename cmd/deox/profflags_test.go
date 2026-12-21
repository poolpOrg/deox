package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// shrinkWrapC is a function whose loop calls nothing but a function that
// does not return, on overflow: the shape of prof.dx's work once spin and
// cold are inlined, which gcc on arm64 gave a frame record on the
// overflow's path alone (#1953).
const shrinkWrapC = `__attribute__((noreturn)) void die(const char *);
long work(long n) {
	long t = 0;
	for (long r = 0; r < n; r++) {
		long x = 1;
		for (long i = 0; i < 2000000; i++) x = (x * 1103515245 + 12345 + i) % 2147483648;
		if (__builtin_add_overflow(t, x % 10, &t)) die("overflow");
	}
	return t;
}
`

// TestProfileFlagsKeepRecordAtEntry compiles shrinkWrapC with the flags a
// -profile build gives this machine's C compiler (profileFlags and
// noShrinkWrap) and checks that work makes its frame record before
// anything else, past the instructions a function begins with under
// -fcf-protection and -mbranch-protection.
func TestProfileFlagsKeepRecordAtEntry(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("checked on Linux, x86-64 and arm64")
	}
	cc := target.HostCCEnv(target.OnPath)
	objdump, err := exec.LookPath("objdump")
	if err != nil {
		t.Skip("no objdump")
	}
	dir := t.TempDir()
	src, obj := filepath.Join(dir, "w.c"), filepath.Join(dir, "w.o")
	if err := os.WriteFile(src, []byte(shrinkWrapC), 0o644); err != nil {
		t.Fatal(err)
	}
	flags := append([]string{"-O2"}, profileFlags...)
	flags = append(flags, noShrinkWrap(ccIsClang([]string{cc}, dir))...)
	if out, err := exec.Command(cc, append(flags, "-c", src, "-o", obj)...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", cc, flags, err, out)
	}
	out, err := exec.Command(objdump, "-d", "--no-show-raw-insn", obj).Output()
	if err != nil {
		t.Fatal(err)
	}
	var insns []string
	in := false
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasSuffix(line, "<work>:") {
			in = true
			continue
		}
		if !in {
			continue
		}
		f := strings.SplitN(strings.TrimSpace(line), ":", 2)
		if len(f) != 2 {
			break
		}
		insn := strings.Join(strings.Fields(f[1]), " ")
		switch insn {
		case "endbr64", "paciasp", "pacibsp", "bti c":
			continue
		}
		insns = append(insns, insn)
		if len(insns) == 2 {
			break
		}
	}
	want := map[string]string{"amd64": "push %rbp", "arm64": "stp x29, x30, [sp"}[runtime.GOARCH]
	if len(insns) == 0 || !strings.HasPrefix(insns[0], want) {
		t.Errorf("%s %v: work begins %q, want %s first: its frame record is not made on entry\n%s", cc, flags, insns, want, out)
	}
}
