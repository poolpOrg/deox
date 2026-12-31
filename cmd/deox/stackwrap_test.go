package main

import (
	"context"
	"crypto/sha256"
	"debug/dwarf"
	"debug/elf"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/target"
)

// TestStackWrap: a frame larger than the stack check's margin, near the
// size of a whole task stack, must end in the overflow's panic and never
// write over what lies below the stack (#2358). testdata/stackwrap's
// scenarios: a task just above a victim task in a slab of stacks, which
// has no guard page between them, calls a 256, 300 or 512 KiB local; the
// first task of a slab calls the 300 KiB one; the main task calls a
// 9 MiB one on its 8 MiB; a task calls a 300 KiB one whose wrapper
// passes on a resource and a function by value, which ASan copies into
// the wrapper's frame (params300, #2439). The check masked the stack pointer to find the
// stack's base, and a frame that took it into the neighbouring stack,
// above that stack's margin, passed and wrote over the neighbour. Under
// both backends, and under ASan, whose frames the C backend's check read
// at their top; and a debug build (-g, -O0), whose units are compiled
// by the names their #line directives use, in the debug directory, where
// a split unit must be written and nowhere else. The task stack is
// pinned to 256 KiB (DEOX_STACK), which ASan would make four times
// larger.
func TestStackWrap(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs a program per backend and sanitizer")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/stackwrap.dx")
	scenarios := []string{"victim256", "victim300", "victim512", "lowest300", "main9m", "params300"}
	for _, backend := range []string{"c", "llvm"} {
		for _, variant := range []string{"plain", "asan", "debug"} {
			t.Run(backend+"/"+variant, func(t *testing.T) {
				if backend == "llvm" {
					if _, err := exec.LookPath("clang"); err != nil {
						t.Skip("no clang")
					}
				}
				cflags := ""
				if variant == "asan" {
					cflags = "-fsanitize=address -g"
				}
				bin := filepath.Join(t.TempDir(), "stackwrap")
				args := []string{"build", "-backend=" + backend, "-o", bin, src}
				if variant == "debug" {
					args = append([]string{"build", "-g"}, args[1:]...)
				}
				cwd := t.TempDir()
				cmd := exec.Command(driver(t), args...)
				cmd.Dir = cwd
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS="+cflags)
				if out, err := cmd.CombinedOutput(); err != nil {
					if cflags != "" && strings.Contains(string(out), "sanitize") {
						t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
					}
					t.Fatalf("build: %v\n%s", err, out)
				}
				if left, _ := os.ReadDir(cwd); len(left) > 0 {
					t.Errorf("the build wrote %s and more in the directory it ran in", left[0].Name())
				}
				for _, s := range scenarios {
					ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
					run := exec.CommandContext(ctx, bin, s)
					run.Env = append(os.Environ(), "DEOX_STACK=262144", "ASAN_OPTIONS=detect_leaks=0")
					out, _ := run.CombinedOutput()
					cancel()
					text := string(out)
					if !strings.Contains(text, "panic: stack overflow\n") || strings.Contains(text, "returned ") || strings.Contains(text, "OVERWRITTEN") {
						t.Errorf("%s: want the overflow's panic, and no frame returning over another stack:\n%s", s, atomicTail(text, 12))
					}
				}
			})
		}
	}
}

// TestStackUse: splitting large frames does not make a program use
// more stack (#2358). testdata/stackwrap/stackuse.dx runs six shapes in
// a fresh task and prints the deepest byte it touched: four over a 128
// KiB array (a local, a generic instance's, a parameter's, a result's),
// and two recursions of 64 KiB frames to a depth of 3, one by itself and
// one through another split function, which go through their wrappers.
// Each is held to what the same compiler makes of the same program
// unsplit, with 3% over it: a deox built with the deox_unsplit tag,
// which only this test builds, measures and splits nothing
// (internal/framesplit). Before the inline copies the split cost twice
// the frame on LLVM, four times through a generic instance's bridge, as
// each body was called rather than inlined into a split caller; the
// figures measured against gcc 16 alone held another compiler to its
// merge (gcc 13's, #2396's ready run). The task's stack is 1 MiB, so
// that every shape fits unsplit.
func TestStackUse(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per backend, split and unsplit")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/stackuse.dx")
	unsplit := unsplitDriver(t)
	shapes := []string{"local", "generic", "param", "ret", "rec", "mutual"}
	used := regexp.MustCompile(`^(\w+) -?\d+ used (\d+)\n$`)
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			measure := func(drv, name string) map[string]int {
				bin := filepath.Join(t.TempDir(), name)
				cmd := exec.Command(drv, "build", "-backend="+backend, "-o", bin, src)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(t.TempDir(), "cache"), "DEOX_STD="+std, "DEOX_CFLAGS=")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s: build: %v\n%s", name, err, out)
				}
				got := map[string]int{}
				for _, shape := range shapes {
					run := exec.Command(bin, shape, "1048576")
					run.Env = append(os.Environ(), "DEOX_STACK=1048576")
					out, err := run.CombinedOutput()
					m := used.FindStringSubmatch(string(out))
					if err != nil || m == nil || m[1] != shape {
						t.Errorf("%s %s: %v\n%s", name, shape, err, out)
						continue
					}
					got[shape], _ = strconv.Atoi(m[2])
				}
				return got
			}
			split, plain := measure(driver(t), "split"), measure(unsplit, "unsplit")
			for _, shape := range shapes {
				n, was := split[shape], plain[shape]
				if n == 0 || was == 0 {
					continue
				}
				if limit := was + was*3/100; n > limit {
					t.Errorf("%s uses %d bytes of stack split, over the %d it uses unsplit and 3%% (%d)", shape, n, was, limit)
				}
				t.Logf("%s: %d split, %d unsplit", shape, n, was)
			}
		})
	}
}

// unsplitDriver builds deox with the deox_unsplit tag, which splits no
// frame (internal/framesplit's testUnsplit), for TestStackUse's
// comparison only.
func unsplitDriver(t *testing.T) string {
	t.Helper()
	driver(t) // its skips
	unsplitOnce.Do(func() {
		dir, err := os.MkdirTemp("", "deox-unsplit-")
		if err != nil {
			unsplitErr = err
			return
		}
		unsplitPath = filepath.Join(dir, "deox"+target.Host().ExeSuffix())
		if out, err := exec.Command("go", "build", "-tags", "deox_unsplit", "-o", unsplitPath, ".").CombinedOutput(); err != nil {
			unsplitErr = fmt.Errorf("%v\n%s", err, out)
		}
	})
	if unsplitErr != nil {
		t.Fatalf("building the unsplit driver: %v", unsplitErr)
	}
	return unsplitPath
}

var (
	unsplitOnce sync.Once
	unsplitPath string
	unsplitErr  error
)

// TestStackWide: a split function of many parameters builds and runs
// in either mode (#2396): at -O0 its wrapper makes no tail call and
// passes the parameters on in an area of its own, which its allowance
// (framesplit.WrapperAllowance) counts. 64 integer parameters once gave
// "internal: frame estimate" at -fast on x86-64, where 56 passed.
func TestStackWide(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per backend and mode")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/wide.dx")
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"-fast", "-O"} {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			bin := filepath.Join(t.TempDir(), "wide")
			cmd := exec.Command(driver(t), "build", mode, "-backend="+backend, "-o", bin, src)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s %s: build: %v\n%s", backend, mode, err, out)
				continue
			}
			if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != "2017\n" {
				t.Errorf("%s %s: %v, want 2017:\n%s", backend, mode, err, out)
			}
		}
	}
}

// TestStackNoPanic: a @nopanic function is never split (#2396). Its body
// goes without a check of its own, its entry checking the whole tree it
// reaches (DX_STACK_NEED), and a wrapper's check could call
// dx_stack_overflow, a panic where @nopanic promises none, in code that
// may run in an interrupt. testdata/stackwrap/nopanic.dx's quiet has a
// 40 KB local, over half the margin hosted and on none: each build
// passes the split's own check of the units it compiles, that nothing
// without a check reaches one (framesplit.CheckedReach, which refused
// all four builds while the body was split); no split body of it is in
// the program or the none/arm64 object, on both backends; and the
// program runs.
func TestStackNoPanic(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per backend and target")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/nopanic.dx")
	split := func(path string) []string {
		f, err := elf.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		syms, _ := f.Symbols()
		var bodies []string
		for _, s := range syms {
			if strings.Contains(s.Name, "quiet") && strings.Contains(s.Name, "__dxbody") {
				bodies = append(bodies, s.Name)
			}
		}
		return bodies
	}
	for _, c := range []struct{ backend, target string }{{"c", ""}, {"llvm", ""}, {"c", "none/arm64"}, {"llvm", "none/arm64"}} {
		name := c.backend
		if c.target != "" {
			name += "-" + strings.ReplaceAll(c.target, "/", "-")
		}
		t.Run(name, func(t *testing.T) {
			if c.backend == "llvm" {
				if _, err := llvmClang(); err != nil {
					t.Skipf("no clang for the LLVM backend: %v", err)
				}
			}
			if c.target != "" {
				// A freestanding build compiles with clang for the target
				// and joins its objects with ld.lld: without either, or
				// with a clang that does not build for the target, this
				// skips, and quick's edited pass runs it again with the
				// driver job's tools (TestArm64LSEAtomics's, #2396's
				// ready run).
				for _, tool := range []string{"clang", "ld.lld"} {
					if _, err := exec.LookPath(tool); err != nil {
						t.Skipf("no %s", tool)
					}
				}
				tg, err := target.Parse(c.target)
				if err != nil {
					t.Fatal(err)
				}
				probe := exec.Command("clang", "--target="+tg.Triple(), "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")
				probe.Stdin = strings.NewReader("int x;\n")
				if probe.Run() != nil {
					t.Skipf("no clang that builds for %s", tg.Triple())
				}
			}
			out := filepath.Join(t.TempDir(), "nopanic")
			args := []string{"build", "-backend=" + c.backend, "-o", out, src}
			if c.target != "" {
				args = []string{"build", "-backend=" + c.backend, "-target", c.target, "-o", out + ".o", src}
				out += ".o"
			}
			cmd := exec.Command(driver(t), args...)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=")
			if o, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, o)
			}
			if runtime.GOOS == "linux" {
				if b := split(out); len(b) > 0 {
					t.Errorf("the @nopanic function is split: %v", b)
				}
			}
			if c.target == "" {
				if o, err := exec.Command(out).CombinedOutput(); err != nil || string(o) != "1\n" {
					t.Errorf("%v, want 1:\n%s", err, o)
				}
			}
		})
	}
}

// TestNopanicBoundCall: a @nopanic generic function that calls, through
// a bound, a method that is not a leaf builds and runs (#2418). The
// method is the instance's type's own; the checker puts it in the
// @nopanic tree at each instantiation, so that the instance calls its
// body without a check and its stack is in the bound. Before, the
// instance called the method's ordinary entry, and the build stopped
// at its prologue check ("internal: frame estimate: … reaches
// dxe_main_Counter_m_step, which checks the stack"), in each shape:
// the bound's own call, a nested generic's, and a generic type's
// method's, whose type arguments are its receiver's. The order shape is
// a joined method whose own generic call is met before it joins.
func TestNopanicBoundCall(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per shape and backend")
	}
	std, _ := filepath.Abs("../../std")
	for _, shape := range []string{"direct", "nested", "bind", "order"} {
		src, _ := filepath.Abs("testdata/stackwrap/boundcall_" + shape + ".dx")
		for _, backend := range []string{"c", "llvm"} {
			t.Run(shape+"/"+backend, func(t *testing.T) {
				if backend == "llvm" {
					if _, err := llvmClang(); err != nil {
						t.Skipf("no clang for the LLVM backend: %v", err)
					}
				}
				bin := filepath.Join(t.TempDir(), "boundcall")
				cmd := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
				if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != "1999\n" {
					t.Errorf("%v, want 1999:\n%s", err, out)
				}
			})
		}
	}
}

// TestStackNoPanicInline: a @nopanic recursion under @bound(n) keeps to
// the bound its entry checks when a callee could be inlined into it
// (#2418). testdata/stackwrap/boundinline.dx's walk calls wide, with a
// 16 KB frame, at each of its 100 levels; the entry checks 100 of
// walk's frames and wide's once. With wide inlined into walk, as gcc
// did at -O2 and LLVM in both modes, each level paid wide's frame, and
// a 512 KiB stack that passed the check ended in SIGSEGV. Each build
// runs walk on such a stack and prints its sum twice; on none/arm and
// none/riscv32, where nothing runs, testdata/stackwrap/boundfree.dx's
// build must pass the build's own comparison of its frames with the
// bound.
func TestStackNoPanicInline(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per backend and mode")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/boundinline.dx")
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"-fast", "-O"} {
			t.Run(backend+mode, func(t *testing.T) {
				if backend == "llvm" {
					if _, err := llvmClang(); err != nil {
						t.Skipf("no clang for the LLVM backend: %v", err)
					}
				}
				bin := filepath.Join(t.TempDir(), "boundinline")
				cmd := exec.Command(driver(t), "build", mode, "-backend="+backend, "-o", bin, src)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
				const want = "201898843\n201898843\n"
				if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != want {
					t.Errorf("%v, want %q:\n%s", err, want, out)
				}
			})
		}
	}
	// On a none target nothing runs the program: the build itself holds
	// it, comparing the frames the compiler made for walk's tree with
	// the bound its entry checks (framesplit.MeasuredNeeds), which with
	// wide inlined into walk refused all four builds (193,600 bytes over
	// 139,328 on arm's C backend).
	free, _ := filepath.Abs("testdata/stackwrap/boundfree.dx")
	for _, tg := range []string{"none/arm", "none/riscv32"} {
		for _, backend := range []string{"c", "llvm"} {
			t.Run(strings.ReplaceAll(tg, "/", "-")+"/"+backend, func(t *testing.T) {
				if backend == "llvm" {
					if _, err := llvmClang(); err != nil {
						t.Skipf("no clang for the LLVM backend: %v", err)
					}
				}
				// clang for the target and ld.lld, as TestStackNoPanic's
				// none rows: without them this skips, and quick's edited
				// pass runs it again with the driver job's tools.
				for _, tool := range []string{"clang", "ld.lld"} {
					if _, err := exec.LookPath(tool); err != nil {
						t.Skipf("no %s", tool)
					}
				}
				tgt, err := target.Parse(tg)
				if err != nil {
					t.Fatal(err)
				}
				probe := exec.Command("clang", "--target="+tgt.Triple(), "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")
				probe.Stdin = strings.NewReader("int x;\n")
				if probe.Run() != nil {
					t.Skipf("no clang that builds for %s", tgt.Triple())
				}
				cmd := exec.Command(driver(t), "build", "-backend="+backend, "-target", tg, "-o", filepath.Join(t.TempDir(), "boundfree.o"), free)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
			})
		}
	}
}

// TestNopanicMarkData: a program whose data holds the text of the mark
// cgen writes in a @nopanic body, and passes a face, a checked thunk and
// a closure as a face, builds and runs on both backends, -O, -fast and
// -g (#2451, rename's, asm's and syntax's reviews): the mark counts only
// on its own line, where no string can put it, -g's IR location after
// it included; and the build's measure counts each of the three on top
// of the call it is passed to, as cgen's bound does.
func TestNopanicMarkData(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per backend and mode")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/markdata.dx")
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"-O", "-fast", "-g"} {
			t.Run(backend+mode, func(t *testing.T) {
				if backend == "llvm" {
					if _, err := llvmClang(); err != nil {
						t.Skipf("no clang for the LLVM backend: %v", err)
					}
				}
				bin := filepath.Join(t.TempDir(), "markdata")
				cmd := exec.Command(driver(t), "build", mode, "-backend="+backend, "-o", bin, src)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
				const want = "dx-np need=1 depth=1\n2000 2000 2004\n"
				if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != want {
					t.Errorf("%v, want %q:\n%s", err, want, out)
				}
			})
		}
	}
}

// TestStackTrace checks that a split function is one line of a panic's
// trace, on both backends: the wrapper keeps the function's name and its
// body is X__dxbody (ll_X__dxbody under LLVM, with ll_X and X above it),
// and the trace once named the body as a second frame,
// main.loud[__dxbody] (#2396). Under LLVM the split once dropped the
// module's debug information, its DISubprogram attached to the wrapper
// and the body both, and the trace had no line.
func TestStackTrace(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per backend")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/trace.dx")
	traces := map[string]string{}
	for _, backend := range []string{"c", "llvm"} {
		if backend == "llvm" {
			if _, err := llvmClang(); err != nil {
				t.Logf("no clang for the LLVM backend")
				continue
			}
		}
		out := filepath.Join(t.TempDir(), "trace")
		cmd := exec.Command(driver(t), "build", "-g", "-backend="+backend, "-o", out, src)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=")
		if o, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: build: %v\n%s", backend, err, o)
		}
		if runtime.GOOS == "linux" {
			f, err := elf.Open(out)
			if err != nil {
				t.Fatal(err)
			}
			syms, _ := f.Symbols()
			f.Close()
			split := false
			for _, s := range syms {
				split = split || strings.Contains(s.Name, "loud") && strings.HasSuffix(s.Name, "__dxbody")
			}
			if !split {
				t.Errorf("%s: loud is not split, so the trace tests nothing", backend)
			}
		}
		o, err := exec.Command(out).CombinedOutput()
		if err == nil || !strings.Contains(string(o), "panic: loud") {
			t.Fatalf("%s: want a panic, got %v:\n%s", backend, err, o)
		}
		tr := strings.Join(traceLines(string(o)), "\n")
		if strings.Contains(tr, "dxbody") || strings.Count(tr, "at main.loud (") != 1 || !strings.Contains(tr, "trace.dx:21)") {
			t.Errorf("%s: want main.loud once, with its line, and no body in the trace:\n%s", backend, tr)
		}
		traces[backend] = tr
	}
	if c, ll := traces["c"], traces["llvm"]; ll != "" && c != ll {
		t.Errorf("the LLVM backend's trace is not the C one's:\nC:\n%s\nLLVM:\n%s", c, ll)
	}
}

// TestStackDebugCache: a debug build of a program with split functions,
// built twice into one cache and then by two builds at once, on both
// backends (#2396, syntax's review). Every C object of the cache names,
// in its debug information, a file that holds the text it was compiled
// from: a split unit's object a text with the split's bodies, an
// unsplit one's a text without; under LLVM each module, the split's
// and the one generated, is in a directory of its own named by it. The
// split object has the wrapper and the body; and each program's trace
// has its line. The split text was
// once written over the unit's in the program's debug directory: the
// next build wrote the unit's text back, and the split object, cached
// under the split text's key and never replaced (target.PlaceCached),
// named a file of the other text from then on, or two builds at once
// compiled the other text under that key.
func TestStackDebugCache(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program four times per backend")
	}
	if runtime.GOOS != "linux" {
		t.Skip("reads the cache's ELF objects")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/trace.dx")
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := llvmClang(); err != nil {
					t.Skipf("no clang for the LLVM backend: %v", err)
				}
			}
			cache, dir := t.TempDir(), t.TempDir()
			build := func(n int) error {
				out := filepath.Join(dir, fmt.Sprintf("trace%d", n))
				cmd := exec.Command(driver(t), "build", "-g", "-backend="+backend, "-o", out, src)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "DEOX_CFLAGS=")
				if o, err := cmd.CombinedOutput(); err != nil {
					return fmt.Errorf("build %d: %v\n%s", n, err, o)
				}
				o, _ := exec.Command(out).CombinedOutput()
				if tr := strings.Join(traceLines(string(o)), "\n"); strings.Count(tr, "at main.loud (") != 1 || !strings.Contains(tr, "trace.dx:21)") {
					return fmt.Errorf("build %d: want main.loud once, with its line:\n%s", n, o)
				}
				return nil
			}
			for n := range 2 {
				if err := build(n); err != nil {
					t.Fatal(err)
				}
			}
			errs := make([]error, 2)
			var wg sync.WaitGroup
			for n := range 2 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					errs[n] = build(2 + n)
				}()
			}
			wg.Wait()
			for _, err := range errs {
				if err != nil {
					t.Error(err)
				}
			}
			objs, _ := filepath.Glob(filepath.Join(cache, "obj", "*.o"))
			split := 0
			for _, obj := range objs {
				name, text, ok := debugSource(t, obj)
				if !ok {
					continue
				}
				su, err := os.ReadFile(framesplit.SU(obj))
				if err != nil {
					continue // not a measured unit's
				}
				want := strings.Contains(string(su), framesplit.BodySuffix)
				if got := strings.Contains(text, framesplit.BodySuffix); got != want {
					t.Errorf("%s names %s, whose text has split bodies %v; its report says %v", filepath.Base(obj), name, got, want)
				}
				if want {
					split++
					if !definesSplit(t, obj, "") {
						t.Errorf("%s, split, has no wrapper with its body", filepath.Base(obj))
					}
				}
			}
			if split == 0 {
				t.Errorf("no split C object in the cache (%d objects): the test tests nothing", len(objs))
			}
			{
				// calm's own: in the C unit, or under LLVM in the IR
				// object, whose debug information names the .dx.
				found := false
				for _, obj := range objs {
					found = found || definesSplit(t, obj, "calm")
				}
				if !found {
					t.Errorf("no object in the cache has calm's wrapper and body")
				}
			}
			if backend == "llvm" {
				// The IR's modules, the one generated and the one the split
				// made of it, each in a directory named by the text it
				// holds: the split module was once written over the other
				// in the program's directory, which builds at once share.
				dirs, _ := filepath.Glob(filepath.Join(cache, "debug", "ir-*"))
				with, without := 0, 0
				for _, d := range dirs {
					data, err := os.ReadFile(filepath.Join(d, "u.ll"))
					if err != nil {
						t.Errorf("%s holds no module: %v", d, err)
						continue
					}
					sum := sha256.New()
					fmt.Fprintf(sum, "%s\x00%d\x00%s", "u.ll", len(data), data)
					if want := "ir-" + hex.EncodeToString(sum.Sum(nil)[:16]); filepath.Base(d) != want {
						t.Errorf("%s holds the module of %s", filepath.Base(d), want)
					}
					if strings.Contains(string(data), framesplit.BodySuffix) {
						with++
					} else {
						without++
					}
				}
				if with == 0 || without == 0 {
					t.Errorf("the cache's IR modules: %d split, %d not; want both, each in its own directory", with, without)
				}
			}
		})
	}
}

// debugSource is the file obj's first compilation unit names, as its
// debug information gives it (the directory and the name), and that
// file's text, for a C unit's object: ok is false for one with no debug
// information or another language's.
func debugSource(t *testing.T, obj string) (name, text string, ok bool) {
	t.Helper()
	f, err := elf.Open(obj)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	d, err := f.DWARF()
	if err != nil {
		return "", "", false
	}
	e, err := d.Reader().Next()
	if err != nil || e == nil {
		return "", "", false
	}
	name, _ = e.Val(dwarf.AttrName).(string)
	if !strings.HasSuffix(name, ".c") {
		return "", "", false
	}
	if comp, _ := e.Val(dwarf.AttrCompDir).(string); !filepath.IsAbs(name) {
		name = filepath.Join(comp, name)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Errorf("%s names %s, which is not there: %v", filepath.Base(obj), name, err)
		return name, "", false
	}
	if udir := filepath.Dir(name); strings.HasPrefix(filepath.Base(udir), "u-") {
		// A unit's directory of the cache is named by the texts it holds
		// (sourceDebugDir): it holds those, and only those, still.
		h, _ := os.ReadFile(filepath.Join(udir, "deox.h"))
		sum := sha256.New()
		for _, f := range [][2]string{{"deox.h", string(h)}, {filepath.Base(name), string(data)}} {
			fmt.Fprintf(sum, "%s\x00%d\x00%s", f[0], len(f[1]), f[1])
		}
		if want := "u-" + hex.EncodeToString(sum.Sum(nil)[:16]); filepath.Base(udir) != want {
			t.Errorf("%s names %s, in a directory whose texts are those of %s", filepath.Base(obj), name, want)
		}
	}
	return name, string(data), true
}

// definesSplit says whether obj defines both a function whose name has
// fn in it ("": any) and its split body.
func definesSplit(t *testing.T, obj, fn string) bool {
	t.Helper()
	f, err := elf.Open(obj)
	if err != nil {
		return false
	}
	defer f.Close()
	syms, _ := f.Symbols()
	defined := map[string]bool{}
	for _, s := range syms {
		if s.Section != elf.SHN_UNDEF && strings.Contains(s.Name, fn) {
			defined[s.Name] = true
		}
	}
	for name := range defined {
		if body, ok := strings.CutSuffix(name, framesplit.BodySuffix); ok && defined[body] {
			return true
		}
	}
	return false
}
