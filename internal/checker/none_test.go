package checker

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// hostedStd are the standard packages a target with no system cannot
// have at all: what they are is the system's (docs/freestanding.md).
// net is not one: its sockets are the system's, but its IP addresses
// (ip.dx) are plain code, built for every target. Nor is sync: its
// locks, atomics and waits are the system's, but its Frozen is an
// immutable counted box, in a file of its own built for every target,
// since the crypto packages keep their key schedules in one (#608 step
// 12, part 9).
var hostedStd = []string{
	"audio", "context", "crypto/ecdh", "crypto/ecdsa", "crypto/pkey", "crypto/rand", "crypto/rsa",
	"crypto/tls", "crypto/x509", "database/sql", "database/sqlite", "flag", "gpu",
	"log", "net/http", "net/http2", "net/http3", "net/https", "net/websocket", "net/wss", "os",
	"os/process", "os/pty", "os/term", "quantum/device", "runtime/sim", "task",
	// It reads and writes files, and takes a tape of tensor/grad.
	"tensor/checkpoint",
	// Its storage is std/gpu's.
	"tensor/device",
	// Its tapes take their identities from a sync.AtomicInt.
	"tensor/grad",
	// A page's fetch: a request waits in a task scope, until a context or
	// a stop channel (docs/web-client.md).
	"web",
}

// TestStdSortsForNone checks every standard package for none/amd64,
// none/arm64, none/riscv64, none/arm, none/riscv32 and wasi/wasm32, which have the same runtime. Each either checks, or has no file for the target and is
// refused as a whole, and the refused ones are those of hostedStd:
// nothing in between, no package that half builds.
func TestStdSortsForNone(t *testing.T) {
	// In parallel (#2352): a Check shares no state (TestConcurrent), and it sets none.
	t.Parallel()
	pkgs := stdDirs(t, stdRoot)
	// WASI has files, clocks, randomness and tasks on one thread, so the
	// system's packages that need no more than those build there. So do
	// net/http's messages, its client and server being in files of
	// their own (docs/http-one-client.md, step 1).
	wasiStd := []string{}
	for _, p := range hostedStd {
		switch p {
		case "context", "flag", "log", "os", "crypto/rand", "task", "tensor/checkpoint", "tensor/grad", "web", "net/http":
		default:
			wasiStd = append(wasiStd, p)
		}
	}
	// runtime is built for WASI too, for collect_cycles and live_boxes
	// alone (cycles.dx, #2254); for none it has the contexts of a
	// program that switches its own stacks (#1057).
	// The ready-made switch has entries for the Cortex-M33 and riscv32
	// alone (#1455): no file for any other target.
	wasiStd = append(wasiStd, "runtime/switch")
	sort.Strings(wasiStd)
	for _, tg := range []target.Target{{OS: "none", Arch: "amd64"}, {OS: "none", Arch: "arm64"}, {OS: "none", Arch: "riscv64"}, {OS: "none", Arch: "arm"}, {OS: "none", Arch: "riscv32"}, {OS: "wasi", Arch: "wasm32"}} {
		// Each target in parallel (#2352): pkgs, hostedStd and wasiStd are
		// read and never changed, and a Check shares no state.
		t.Run(tg.String(), func(t *testing.T) {
			t.Parallel()
			hosted := hostedStd
			if tg.IsWasm() {
				hosted = wasiStd
			} else if tg.Arch != "arm" && tg.Arch != "riscv32" {
				hosted = append(append([]string{}, hostedStd...), "runtime/switch")
				sort.Strings(hosted)
			}
			var refused []string
			for _, name := range pkgs {
				if name == "prelude" {
					continue
				}
				dir := filepath.Join(stdRoot, filepath.FromSlash(name))
				_, errs := CheckDir(Config{StdRoot: stdRoot, Target: tg}, dir)
				switch {
				case len(errs) == 0:
				case len(errs) == 1 && strings.Contains(errs[0].Msg, "no .dx files in") && strings.HasSuffix(errs[0].Msg, "for "+tg.String()):
					refused = append(refused, name)
				default:
					t.Errorf("%s: %s half builds: %v", tg, name, errs[0])
				}
			}
			sort.Strings(refused)
			if strings.Join(refused, " ") != strings.Join(hosted, " ") {
				t.Errorf("%s refuses %v, want %v", tg, refused, hosted)
			}
		})
	}
}

// TestNoneRefusesTasks checks what needs the scheduler under none: a
// channel made, a send, a receive and a select are errors, a
// channel type alone is not, and on a system they are all fine.
func TestNoneRefusesTasks(t *testing.T) {
	src := []byte(`fn work(c: chan int) {
    c <- 1
}

fn main() {
    let c = chan int(1)
    work(c)
    let n = <-c or 0
    select {
        v = <-c => { discard v }
    }
    println(f"{n}")
}
`)
	_, errs := Check(Config{StdRoot: stdRoot, Target: target.Target{OS: "none", Arch: "amd64"}}, "m.dx", src)
	want := map[int]string{2: "a send needs tasks", 6: "a channel needs tasks", 8: "a receive needs tasks", 9: "select needs tasks"}
	for _, e := range errs {
		if w, ok := want[e.Pos.Line]; ok && strings.Contains(e.Msg, w) {
			delete(want, e.Pos.Line)
			continue
		}
		if !strings.Contains(e.Msg, "needs tasks") {
			t.Errorf("unexpected %v", e)
		}
	}
	for line, w := range want {
		t.Errorf("line %d: no error %q", line, w)
	}
	if _, errs := Check(Config{StdRoot: stdRoot, Target: target.Target{OS: "linux", Arch: "amd64"}}, "m.dx", src); len(errs) != 0 {
		t.Errorf("on linux: %v", errs)
	}
}

// stdDirs returns the packages under root, as paths relative to it
// written with slashes, crypto/sha256: the directories that hold .dx
// files, but testdata.
func stdDirs(t *testing.T, root string) []string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if !d.IsDir() || path == root {
			return nil
		}
		if dx, _ := filepath.Glob(filepath.Join(path, "*.dx")); len(dx) > 0 {
			rel, _ := filepath.Rel(root, path)
			dirs = append(dirs, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reading the standard library: %v", err)
	}
	return dirs
}
