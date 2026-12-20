package cgen

import (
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

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestScrubLeanFrames holds scrubLean's estimate to the frames the
// compilers really give (#1453). A body that holds a secret goes
// without the scrub's mark when the estimate puts it, with every call
// under it, within scrubLeaf bytes; the scrub then reaches it only by
// the slack it wipes under the deepest mark, DX_SCRUB_SLACK. For each
// such body the test compiles the program with -fstack-usage, walks the
// chain of real frames under it through the functions it calls, and
// asserts that the chain, with the red zone under it, lies inside the
// slack: twice over at -O2, a release build's level, and once at -O0,
// a fast or debug build's, whose frames run past the estimate, which
// is taken at -O2 (docs/secrets.md, step 11, says the room left).
// Both backends on the host, the C one with the stack pointer read from
// the builtin and from the register (DX_NO_STACK_ADDRESS), and the IR
// for aarch64 as well; the 32-bit targets in C, freestanding, for
// riscv32 and the Cortex-M33, whose IR the LLVM backend does not build
// yet (a 128-bit integer between C and IR), and whose C needs no C
// library's headers, only clang's. A body that fails is to be marked:
// raise what scrubLean counts for it, or lower scrubLeaf. The chain
// runs through every function scrubLean counted, a secret's or not; the
// builtins it does not count (the wipe's explicit_bzero or memset, the
// constant-time helpers) are the C library's and the runtime's, small
// and without calls of their own, and left to the slack's margin, the
// room the test logs. Each build is a subtest, named for it, and the
// builds run in parallel.
func TestScrubLeanFrames(t *testing.T) {
	needCC(t)
	h, _ := Runtime()
	m := regexp.MustCompile(`#define DX_SCRUB_SLACK (\d+)`).FindStringSubmatch(h)
	if m == nil {
		t.Fatal("no DX_SCRUB_SLACK in the runtime")
	}
	slack, _ := strconv.Atoi(m[1])
	if 2*scrubLeaf > slack {
		t.Fatalf("scrubLeaf is %d bytes, more than half the slack of %d", scrubLeaf, slack)
	}
	_, clangErr := exec.LookPath("clang")
	type build struct {
		name    string // the subtest's
		target  string // "" for the host
		backend string
		flag    string
		redZone int
		free    bool // freestanding: scrublean.dx alone, with clang
	}
	// The x86-64 System V ABI's red zone, and Apple's on arm64; Linux
	// on arm64 and the 32-bit ABIs have none.
	hostRed := 0
	if runtime.GOARCH == "amd64" || runtime.GOOS == "darwin" {
		hostRed = 128
	}
	// The host's C builds compile with the C compiler deox build takes,
	// CC or cc; every other build compiles with clang, whatever CC is.
	builds := []build{
		{"host-c", "", "c", "", hostRed, false},
		{"host-c-no-stack-address", "", "c", "-DDX_NO_STACK_ADDRESS", hostRed, false},
		{"host-llvm", "", "llvm", "", hostRed, false},
		{"linux-arm64-llvm", "linux/arm64", "llvm", "", 0, false},
		{"riscv32-c-freestanding", "none/riscv32", "c", "", 0, true},
		{"cortexm33-c-freestanding", "none-cortexm33/arm", "c", "", 0, true},
	}
	programs := []string{"testdata/pubkey.dx", "testdata/scrublean.dx"}
	srcs := map[string][]byte{}
	for _, file := range programs {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		srcs[file] = src
	}
	// The least room left under the slack at -O0, over every build,
	// logged once they have all run.
	var leastMu sync.Mutex
	least, leastAt := slack, ""
	t.Cleanup(func() {
		t.Logf("the least room left under the slack at -O0: %d bytes, %s", least, leastAt)
	})
	// Each build is a subtest of its own, the builds in parallel: each
	// fails by itself, under its name, and the log times each.
	for _, b := range builds {
		t.Run(b.name, func(t *testing.T) {
			t.Parallel()
			logged := map[string]bool{}
			for _, file := range programs {
				src := srcs[file]
				var err error
				if b.free && file != "testdata/scrublean.dx" {
					continue
				}
				if (b.backend == "llvm" || b.free) && clangErr != nil {
					t.Logf("%s %s: no clang, not measured", file, b.target)
					continue
				}
				cfg := checker.Config{StdRoot: "../../std"}
				if b.target != "" {
					tg, err := target.Parse(b.target)
					if err != nil {
						t.Fatal(err)
					}
					if (b.backend == "llvm" || b.free) && !clangTargets(tg.Triple()) {
						// Apple's clang has no RISC-V backend (#1822): the
						// build is the cross target's, not this host's. On
						// any other host a clang without it is a CI that
						// would stop measuring the row unseen.
						if runtime.GOOS != "darwin" {
							t.Errorf("%s %s: this clang cannot build for %s", file, b.target, tg.Triple())
						} else {
							t.Logf("%s %s: this clang cannot build for %s (Apple's has no backend for it), not measured", file, b.target, tg.Triple())
						}
						continue
					}
					cfg.Target = tg
				}
				info, errs := checker.Check(cfg, file, src)
				if len(errs) > 0 {
					t.Fatalf("%s %s: %v", file, b.target, errs[0])
				}
				leans := map[string]int{}
				var graphOf func() map[string][]string
				// The sink is the package's: one generation at a time
				// tells it, the builds' compilations in parallel after.
				var c, ll string
				func() {
					scrubLeanMu.Lock()
					defer scrubLeanMu.Unlock()
					scrubLeanSink = func(name string, total int, graph func() map[string][]string) {
						leans[name], graphOf = total, graph
					}
					defer func() { scrubLeanSink = nil }()
					if b.backend == "c" {
						c, err = Generate(info)
					} else {
						c, ll, err = GenerateLLVM(info)
					}
				}()
				if err != nil {
					t.Fatal(err)
				}
				if len(leans) == 0 {
					t.Errorf("%s %s %s: no body goes without a mark", file, b.target, b.backend)
					continue
				}
				// Every function scrubLean walked under them, a secret's or
				// not, with what it calls.
				graph := graphOf()
				for _, level := range []string{"-O0", "-O2"} {
					where := strings.Join(strings.Fields(fmt.Sprintf("%s %s %s %s %s", file, b.target, b.backend, level, b.flag)), " ")
					dir := t.TempDir()
					files := map[string]string{"deox.h": h, "prog.c": c}
					compiler, unit := target.HostCCEnv(target.OnPath), "prog.c"
					args := append([]string{"-std=gnu11", level, "-fstack-usage", "-Wno-unused", "-Wno-parentheses-equality", "-I", dir}, AsmFlags(info.Target, c)...)
					if b.flag != "" {
						args = append(args, b.flag)
					}
					if b.free {
						// As deox build does for a target of no OS
						// (cmd/deox/freecmd.go): only the compiler's headers.
						fh, _ := FreestandingRuntime()
						files["deox.h"] = fh
						inc, err := exec.Command("clang", "--target="+info.Target.Triple(), "-print-file-name=include").Output()
						if err != nil {
							t.Fatal(err)
						}
						compiler = "clang"
						args = append(append([]string{"--target=" + info.Target.Triple(), "-nostdinc", "-isystem", strings.TrimSpace(string(inc))}, args...), info.Target.CFlags()...)
					}
					if ll != "" {
						files["prog.ll"] = ll
						compiler, unit = "clang", "prog.ll"
						args = []string{level, "-fstack-usage", "-Wno-override-module"}
						if b.target != "" {
							// The IR names no triple: without this, clang
							// builds it for the host, and the aarch64 pad's
							// asm is assembled as x86-64's (#1496).
							args = append(args, "--target="+info.Target.Triple())
						}
					}
					for name, content := range files {
						if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
							t.Fatal(err)
						}
					}
					// The compiler the build ran, so that a log tells
					// the builds that read CC from those that do not.
					if !logged[compiler] {
						logged[compiler] = true
						t.Logf("%s: compiled by %s", where, compilerOf(compiler))
					}
					cmd := exec.Command(compiler, append(args, "-c", unit, "-o", "prog.o")...)
					cmd.Dir = dir
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("%s: %s: %v\n%s", where, compiler, err, out)
					}
					su, err := os.ReadFile(filepath.Join(dir, "prog.su"))
					if err != nil {
						t.Fatal(err)
					}
					// file:line:col:function<TAB>bytes<TAB>kind; the IR's
					// functions are ll_ and the C name.
					frames := map[string]int{}
					for _, line := range strings.Split(string(su), "\n") {
						fields := strings.Split(line, "\t")
						if len(fields) < 2 {
							continue
						}
						name := strings.TrimPrefix(fields[0][strings.LastIndexByte(fields[0], ':')+1:], "ll_")
						frames[name], _ = strconv.Atoi(fields[1])
					}
					// A body behind an entry is NAME_sb, where the runtime
					// has one (the freestanding one); a callee the compiler
					// inlined has no line, its frame in its caller's.
					frame := func(name string) (int, bool) {
						if n, ok := frames[name+"_sb"]; ok {
							return n, true
						}
						n, ok := frames[name]
						return n, ok
					}
					var chain func(name string, depth int) int
					chain = func(name string, depth int) int {
						deepest := 0
						if depth < 64 {
							for _, c := range graph[name] {
								deepest = max(deepest, chain(c, depth+1))
							}
						}
						n, _ := frame(name)
						return n + deepest
					}
					times := 2
					if level == "-O0" {
						times = 1
					}
					seen, longest := 0, 0
					for name, total := range leans {
						if _, ok := frame(name); !ok {
							continue // inlined into a caller, whose mark covers it
						}
						seen++
						n := chain(name, 0)
						longest = max(longest, n)
						if times*n+b.redZone > slack {
							t.Errorf("%s: %s goes without a mark, estimated at %d bytes, but its chain of frames is %d bytes: %d times that and the red zone of %d is over the slack of %d; mark it (raise what scrubLean counts for it, or lower scrubLeaf)",
								where, name, total, n, times, b.redZone, slack)
						}
						leastMu.Lock()
						if room := slack - n - b.redZone; level == "-O0" && room < least {
							least, leastAt = room, fmt.Sprintf("%s, %s (chain %d)", where, name, n)
						}
						leastMu.Unlock()
					}
					t.Logf("%s: %d bodies without a mark measured, the longest chain %d bytes, %d left under the slack", where, seen, longest, slack-longest-b.redZone)
					if seen == 0 && level == "-O0" {
						t.Errorf("%s: none of the %d bodies without a mark is in the stack usage file", where, len(leans))
					}
				}
			}
		})
	}
}

// scrubLeanMu holds scrubLeanSink to one generation at a time, for
// TestScrubLeanFrames's builds, which run in parallel.
var scrubLeanMu sync.Mutex

// compilerOf names the program a compiler's name runs, its path and the
// first line of its --version: cc may be gcc or clang.
func compilerOf(name string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return name + " (not found: " + err.Error() + ")"
	}
	out, _ := exec.Command(path, "--version").Output()
	first, _, _ := strings.Cut(string(out), "\n")
	return fmt.Sprintf("%s, %s: %s", name, path, strings.TrimSpace(first))
}

// clangTargets reports whether clang compiles for the triple: a clang
// is built with the backends its maker chose, and Apple's has no
// RISC-V one (#1822).
func clangTargets(triple string) bool {
	clangTargetsMu.Lock()
	defer clangTargetsMu.Unlock()
	ok, seen := clangTargetsSeen[triple]
	if !seen {
		cmd := exec.Command("clang", "--target="+triple, "-x", "c", "-c", "-o", os.DevNull, "-")
		cmd.Stdin = strings.NewReader("int x;\n")
		ok = cmd.Run() == nil
		clangTargetsSeen[triple] = ok
	}
	return ok
}

var (
	clangTargetsMu   sync.Mutex
	clangTargetsSeen = map[string]bool{}
)
