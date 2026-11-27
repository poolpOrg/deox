package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/poolpOrg/deoxlang/internal/cgen"
	"github.com/poolpOrg/deoxlang/internal/checker"
	"github.com/poolpOrg/deoxlang/internal/target"
)

// TestCrossObjects compiles, for each target clang has C library headers
// for on this machine, the runtime and every unit generated for a
// program that uses tasks, channels, the poller, files and processes, to
// object files with `clang --target=TRIPLE -c`: no linker and no
// emulator, so it shows only that the code is accepted for the target
// and that the objects are the target's. A target with no headers here
// is skipped with the compiler's reason.
func TestCrossObjects(t *testing.T) {
	slow(t, "compiles the runtime and four programs for every target clang has headers for")
	t.Parallel()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	sysroot := os.Getenv("DEOX_SYSROOT")
	targets := target.All()
	for _, a := range target.ArchNames() {
		targets = append(targets, target.Target{OS: "linux", Arch: a, Libc: "musl"})
	}
	var compiled atomic.Int32
	t.Cleanup(func() {
		if compiled.Load() == 0 {
			t.Log("no foreign target has C library headers on this machine; nothing was compiled")
		}
	})
	for _, tg := range targets {
		if tg.IsHost() || tg.IsFreestanding() {
			// none has no runtime to compile against yet
			// (docs/freestanding.md); TestStdSortsForNone checks for it.
			continue
		}
		t.Run(strings.ReplaceAll(tg.String(), "/", "_"), func(t *testing.T) {
			t.Parallel()
			tc := selectToolchain(tg, sysroot, fakeEnv(nil))
			dir := t.TempDir()
			if err := tc.preflight(dir); err != nil {
				t.Skipf("clang has no usable C library headers for %s here:\n%s", tg, firstLines(err.Error(), 1))
			}
			h, rt := cgen.Runtime()
			for name, content := range map[string]string{"deox.h": h, "deox.c": rt} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			sources := []string{"deox.c"}
			// The four programs share most of the library, and a
			// package's unit is often the same text in each: one text
			// is compiled once.
			seen, same := map[[sha256.Size]byte]bool{}, 0
			for _, prog := range []string{"../../examples/sum.dx", "../../examples/pipe.dx", "../../examples/http.dx", "../../examples/mk.dx"} {
				src, err := os.ReadFile(prog)
				if err != nil {
					t.Fatal(err)
				}
				info, errs := checker.Check(checker.Config{StdRoot: std, Target: tg}, prog, src)
				if len(errs) > 0 {
					t.Fatalf("%s for %s: %v", prog, tg, errs[0])
				}
				units, err := cgen.GeneratePackages(info, false)
				if err != nil {
					t.Fatalf("%s for %s: %v", prog, tg, err)
				}
				for i, u := range units {
					sum := sha256.Sum256([]byte(u.C))
					if seen[sum] {
						same++
						continue
					}
					seen[sum] = true
					name := fmt.Sprintf("%s_u%d.c", strings.TrimSuffix(filepath.Base(prog), ".dx"), i)
					if err := os.WriteFile(filepath.Join(dir, name), []byte(u.C), 0o644); err != nil {
						t.Fatal(err)
					}
					sources = append(sources, name)
				}
			}
			want := map[string]string{"amd64": "x86-64", "arm64": "aarch64"}[tg.Arch]
			for _, src := range sources {
				obj := strings.TrimSuffix(src, ".c") + ".o"
				args := append(append([]string{}, tc.cc[1:]...), "-std=gnu11", "-O2")
				args = append(append(args, tg.ThreadFlags()...), tg.CFlags()...)
				args = append(args, "-Wno-unused", "-Wno-parentheses-equality", "-c", "-I", ".", "-o", obj, src)
				cmd := exec.Command(tc.cc[0], args...)
				cmd.Dir = dir
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("%s for %s: %v\n%s", src, tg, err, firstLines(string(out), 20))
					continue
				}
				if out, err := exec.Command("file", "-b", filepath.Join(dir, obj)).Output(); err == nil {
					desc := strings.ToLower(string(out))
					// file(1) names the machine of a COFF object its own
					// way, and macOS's file names x86-64 with an underscore.
					if !strings.Contains(desc, want) && !(want == "aarch64" && strings.Contains(desc, "arm64")) && !(want == "x86-64" && (strings.Contains(desc, "amd64") || strings.Contains(desc, "x86_64"))) {
						t.Errorf("%s for %s is: %s", obj, tg, out)
					}
				}
			}
			t.Logf("%s: %d units compiled to objects (and %d more that were the text of one of those)", tg, len(sources), same)
			compiled.Add(1)
		})
	}
}
