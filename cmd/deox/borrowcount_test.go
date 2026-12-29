package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// borrowDepth recurses to the depth its argument gives through a
// closure kept in a shared cell, which matches on the cell's field
// through a second handle: each level holds one more read-only borrow
// of the one object, counted in its header, and nothing modifies it
// (the syntax lane's sa04, #2233).
const borrowDepth = `import "os"
import "strings"

struct Cell { f: Option[fn(int, int) -> int] }

fn main() {
    let depth = strings.parse_int(os.args()[1]) or 10
    let c = shared Cell{ f: None }
    let k = c
    c.f = Some(fn(n: int, d: int) -> int {
        if n >= d {
            return 0
        }
        match k.f {
            Some(g) => return g(n + 1, d) + 1
            None    => return 0
        }
    })
    match c.f {
        Some(g) => println(f"{g(0, depth)}")
        None    => println("none")
    }
}
`

// The stack the deep runs are given: a level's frames are well under
// 32 KiB, so 32,767 of them fit (DEOX_MAIN_STACK, deox.c).
const borrowStack = "DEOX_MAIN_STACK=1073741824"

// The panic of a count that is full, which is no exclusivity violation:
// nothing was modified (SPEC §11.21).
const borrowFull = "panic: too many borrows of one object at once"

func borrowProgram(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "depth.dx")
	if err := os.WriteFile(src, []byte(borrowDepth), 0o644); err != nil {
		t.Fatal(err)
	}
	return src
}

func borrowBackends() []string {
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	return backends
}

// TestBorrowCountHost: on a 64-bit target an object's count of borrows
// is 32 bits wide, in what was its header's padding, so a depth past
// 32,767, where the 16-bit count used to be full and the run panicked
// as an exclusivity violation, now runs; both backends (#2233).
func TestBorrowCountHost(t *testing.T) {
	slow(t, "recurses 40,000 deep through a shared cell on both backends")
	if strconv.IntSize != 64 {
		t.Skip("the wide count is a 64-bit target's")
	}
	cache := sharedCache(t)
	src := borrowProgram(t)
	for _, backend := range borrowBackends() {
		bin := filepath.Join(t.TempDir(), "depth")
		if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-o", bin, src); err != nil {
			t.Fatalf("%s: build: %v\n%s", backend, err, out)
		}
		for _, depth := range []int{32766, 32767, 40000} {
			cmd := exec.Command(bin, strconv.Itoa(depth))
			cmd.Env = append(os.Environ(), borrowStack)
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != strconv.Itoa(depth) {
				t.Errorf("%s, depth %d: %v\n%s", backend, depth, err, out)
			}
		}
	}
}

// TestBorrowCountLimit32: a 32-bit target keeps the 16-bit count, whose
// header has no room for more, and states its limit (SPEC §11.21): 32,766
// borrows of one object at once run, the next panics as a full count,
// not as an exclusivity violation; wasi/wasm32 under wasmtime, with a
// wasm stack the depth fits in, and linux/386 and linux/arm where this
// machine builds and runs them, both backends (#2233).
func TestBorrowCountLimit32(t *testing.T) {
	slow(t, "cross-builds for 32-bit targets and recurses to their limit")
	if target.Host().OS != "linux" {
		t.Skip("cross-running is tested from Linux")
	}
	cache := sharedCache(t)
	src := borrowProgram(t)
	for _, tg := range []target.Target{{OS: "wasi", Arch: "wasm32"}, {OS: "linux", Arch: "386"}, {OS: "linux", Arch: "arm"}} {
		t.Run(tg.String(), func(t *testing.T) {
			runner, runArgs := crossRunArgs(tg)
			if tg.IsWasm() {
				if why := wasmMissing(); why != "" {
					t.Skip(why)
				}
				// wasmtime's own stack for wasm frames, 512 KiB by
				// default, holds fewer than 32,766 levels.
				runner, runArgs = "wasmtime", func(bin string) []string {
					return []string{"run", "-W", "max-wasm-stack=268435456", bin}
				}
			}
			if runner == "" {
				t.Skipf("nothing is installed to run %s here", tg)
			}
			for _, backend := range borrowBackends() {
				bin := filepath.Join(t.TempDir(), "depth")
				out, err := deox(t, cache, nil, "build", "-backend="+backend, "-target", tg.String(), "-o", bin, src)
				if err != nil {
					if strings.Contains(out, "cannot build for") || strings.Contains(out, "cannot link for") {
						t.Skipf("no cross toolchain for %s:\n%s", tg, firstLines(out, 2))
					}
					t.Fatalf("%s: build: %v\n%s", backend, err, out)
				}
				run := func(depth int) (string, error) {
					cmd := exec.Command(runner, append(runArgs(bin), strconv.Itoa(depth))...)
					cmd.Env = append(os.Environ(), borrowStack)
					o, err := cmd.CombinedOutput()
					return string(o), err
				}
				if got, err := run(32766); err != nil || strings.TrimSpace(got) != "32766" {
					t.Errorf("%s, depth 32766: %v\n%s", backend, err, got)
				}
				got, err := run(32767)
				if err == nil || !strings.Contains(got, borrowFull) || strings.Contains(got, "exclusivity violation") {
					t.Errorf("%s, depth 32767: %v, want the panic %q and no exclusivity violation:\n%s", backend, err, borrowFull, got)
				}
			}
		})
	}
}
