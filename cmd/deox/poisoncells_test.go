package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestPoisonMessageCells is the table of what a poisoned mutex's mark
// reads (#2105's follow-up): each kind of first panic, crossed with the
// legs it runs on, each cell the last panic of its run, the head
// written H: and the fixed text FIXED.
//   - plain: a program's own message (poison.dx relock);
//   - lookalike: a program's own message that starts with the head
//     (poison.dx lookalike);
//   - chain: a waiter that holds a lock wakes to a poisoned one, whose
//     panic poisons the lock it holds (poison.dx chain);
//   - fixed: the first copy refused (allocfail/poison.dx, by site);
//   - fixedchain: the same in a chain (allocfail/poisonchain.dx).
//
// The fixed kinds run on the hosted legs alone: a refusal by site is an
// ELF build's (DX_ASITES), and a WebAssembly module has none.
//
// testdata/poison/cells.golden holds two columns: main, the runtime at
// the merge base, written once and kept, and head, which the test
// compares against. DEOX_POISON_CELLS=head rewrites the head column,
// =main the main column (run in a tree with the old runtime).
func TestPoisonMessageCells(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the program on five legs")
	}
	const golden = "testdata/poison/cells.golden"
	std, _ := filepath.Abs("../../std")
	dir := t.TempDir()
	type leg struct{ name, backend, target, cflags string }
	legs := []leg{{"c", "c", "", ""}, {"llvm", "llvm", "", ""}}
	if _, err := exec.LookPath("wasmtime"); err == nil {
		legs = append(legs, leg{"wasm", "c", "wasi/wasm32", ""})
	}
	build := func(l leg, src, cflags string) string {
		bin := filepath.Join(dir, l.name+"-"+strings.TrimSuffix(filepath.Base(src), ".dx")+cflags)
		args := []string{"build", "-backend=" + l.backend, "-o", bin}
		if l.target != "" {
			args = append(args, "-target", l.target)
			bin += ".wasm"
			args[3] = bin
		}
		abs, _ := filepath.Abs(src)
		cmd := exec.Command(driver(t), append(args, abs)...)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS="+cflags)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s for %s: %v\n%s", src, l.name, err, out)
		}
		return bin
	}
	run := func(l leg, bin string, env []string, args ...string) string {
		var cmd *exec.Cmd
		if l.target != "" {
			cmd = exec.Command("wasmtime", append([]string{"run", bin}, args...)...)
		} else {
			cmd = exec.Command(bin, args...)
		}
		cmd.Env = append(append(os.Environ(), "DEOX_WORKERS=4"), env...)
		out, _ := cmd.CombinedOutput()
		return poisonCellOutcome(string(out))
	}
	type cell struct{ kind, leg string }
	var cells []cell
	got := map[cell]string{}
	for _, l := range legs {
		bin := build(l, "testdata/poison/poison.dx", "")
		for _, k := range []struct{ kind, shape string }{{"plain", "relock"}, {"lookalike", "lookalike"}, {"chain", "chain"}} {
			c := cell{k.kind, l.name}
			cells = append(cells, c)
			got[c] = run(l, bin, nil, k.shape)
		}
		if l.target != "" || runtime.GOOS != "linux" {
			// A refusal by site is an ELF hosted build's (DX_ASITES).
			continue
		}
		for _, k := range []struct{ kind, src string }{{"fixed", "testdata/allocfail/poison.dx"}, {"fixedchain", "testdata/allocfail/poisonchain.dx"}} {
			bin := build(l, k.src, "-DDX_TEST_ALLOC_FAIL")
			c := cell{k.kind, l.name}
			cells = append(cells, c)
			got[c] = run(l, bin, []string{"DEOX_TEST_ALLOC_SITE=dx_mutex_poison_keep@1!"})
		}
	}
	type row struct{ main, head string }
	want := map[cell]row{}
	// The golden's cells in its order: a rewrite keeps the rows of legs
	// this host did not run, a WebAssembly one without wasmtime
	// (rename's review).
	var order []cell
	if data, err := os.ReadFile(golden); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			f := strings.Split(line, "|")
			if len(f) != 3 {
				t.Fatalf("%s: malformed line %q", golden, line)
			}
			k := strings.Fields(f[0])
			if len(k) != 2 {
				t.Fatalf("%s: malformed cell %q", golden, f[0])
			}
			want[cell{k[0], k[1]}] = row{strings.TrimSpace(f[1]), strings.TrimSpace(f[2])}
			order = append(order, cell{k[0], k[1]})
		}
	}
	if col := os.Getenv("DEOX_POISON_CELLS"); col != "" {
		var b strings.Builder
		b.WriteString("# kind leg | main | head: TestPoisonMessageCells (poisoncells_test.go)\n")
		for _, c := range cells {
			if _, ok := want[c]; !ok {
				order = append(order, c)
			}
		}
		for _, c := range order {
			r := want[c]
			if _, ran := got[c]; !ran {
				fmt.Fprintf(&b, "%s %s | %s | %s\n", c.kind, c.leg, r.main, r.head)
				continue
			}
			switch col {
			case "main":
				r.main = got[c]
			case "head":
				r.head = got[c]
			default:
				t.Fatalf("DEOX_POISON_CELLS=%s: want main or head", col)
			}
			fmt.Fprintf(&b, "%s %s | %s | %s\n", c.kind, c.leg, r.main, r.head)
		}
		if err := os.WriteFile(golden, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, c := range cells {
		r, ok := want[c]
		if !ok {
			t.Errorf("%v: no row in %s", c, golden)
			continue
		}
		if got[c] != r.head {
			t.Errorf("%s %s: %q, the golden head column says %q", c.kind, c.leg, got[c], r.head)
		}
		if strings.Contains(got[c], "H:H:") != (c.kind == "lookalike") {
			t.Errorf("%s %s: %q: a head twice only before a program's own message that reads like one", c.kind, c.leg, got[c])
		}
		if r.main != r.head {
			t.Logf("%s %s: %s -> %s", c.kind, c.leg, r.main, r.head)
		}
	}
}

// poisonCellOutcome is the last panic of a run, with the head written
// H: and the fixed text FIXED; "none" for a run that did not panic.
func poisonCellOutcome(out string) string {
	last := ""
	for _, l := range strings.Split(out, "\n") {
		if m, ok := strings.CutPrefix(l, "panic: "); ok {
			last = m
		}
	}
	if last == "" {
		return "none"
	}
	last = strings.ReplaceAll(last, "poisoned mutex: a function panicked holding its lock, and its message could not be kept", "FIXED")
	return strings.ReplaceAll(last, poisonHead, "H:")
}
