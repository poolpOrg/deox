package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/target"
)

// pickBound is std/runtime/switch's pick's stack bound as the build
// prints it, which docs/freestanding.md ("A ready-made switch") gives:
// a change that moves it says so there.
const pickBound = 7376

// TestSwitchPickBound holds the bound the build prints for
// std/runtime/switch's pick, which its interrupt entries call on the
// interrupted context's stack, inside the runtime's margin under it
// (docs/freestanding.md, "A ready-made switch", #2374): the figure the
// document gives, and below the freestanding margin, 8 KiB or
// $DEOX_CFLAGS's (framesplit.FreeMargin), on the Cortex-M33 and
// riscv32 and with both backends. The bound is the build's from the
// source (internal/cgen, leaf.go), so it is the same on each.
func TestSwitchPickBound(t *testing.T) {
	// The build compiles for the target with clang and joins its objects
	// with ld.lld, the freestanding build's linker.
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	src, err := filepath.Abs(filepath.Join("testdata", "freestanding", "switchreturn"))
	if err != nil {
		t.Fatal(err)
	}
	// The margin the program is built with: $DEOX_CFLAGS's, as the
	// build reads it, else 8 KiB.
	margin := framesplit.FreeMargin(strings.Fields(os.Getenv("DEOX_CFLAGS")))
	line := regexp.MustCompile(`deox: runtime_switch_pick is @nopanic and checks no stack: it and its calls use at most (\d+) bytes below its caller\n`)
	for _, tg := range []string{"none-cortexm33/arm", "none-esp32c3/riscv32"} {
		t.Run(tg, func(t *testing.T) {
			free, err := target.Parse(tg)
			if err != nil {
				t.Fatal(err)
			}
			probe := exec.Command("clang", append([]string{"--target=" + free.Triple(), "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-"}, target.FreeArchFlags(free)...)...)
			probe.Stdin = strings.NewReader("int x;\n")
			if probe.Run() != nil {
				t.Skipf("no clang backend for %s", tg)
			}
			for _, backend := range []string{"c", "llvm"} {
				dir := t.TempDir()
				out, errs, code := cli(t, t.TempDir(), dir, "", "build", "-backend="+backend, "-target", tg, "-o", filepath.Join(dir, "switchreturn.o"), src)
				if code != 0 {
					t.Errorf("deox build -backend=%s -target %s switchreturn: exit %d\n%s%s", backend, tg, code, out, errs)
					continue
				}
				m := line.FindStringSubmatch(errs)
				if m == nil {
					t.Errorf("%s: the build does not report pick's stack:\n%s", backend, errs)
					continue
				}
				n, _ := strconv.Atoi(m[1])
				t.Logf("%s: pick's bound %d bytes, the margin %d", backend, n, margin)
				if n != pickBound {
					t.Errorf("%s: pick's bound is %d bytes; docs/freestanding.md and pickBound say %d: say the new figure in both", backend, n, pickBound)
				}
				if int64(n) >= margin {
					t.Errorf("%s: pick's bound alone, %d bytes, is not below the margin, %d", backend, n, margin)
				}
			}
		})
	}
}
