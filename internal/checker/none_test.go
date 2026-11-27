package checker

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deoxlang/internal/target"
)

// hostedStd are the standard packages a target with no system cannot
// have at all: what they are is the system's (docs/freestanding.md).
var hostedStd = []string{
	"context", "ecdh", "ecdsa", "flag", "http", "http2", "https", "log", "net", "os", "pkey", "postgres", "process", "pty",
	"rand", "rsa", "runtime", "sql", "sqlite", "sync", "term", "tls", "websocket", "wss", "x509",
}

// TestStdSortsForNone checks every standard package for none/amd64,
// none/arm64 and wasi/wasm32, which have the same runtime. Each either checks, or has no file for the target and is
// refused as a whole, and the refused ones are those of hostedStd:
// nothing in between, no package that half builds.
func TestStdSortsForNone(t *testing.T) {
	entries, err := os.ReadDir(stdRoot)
	if err != nil {
		t.Fatal(err)
	}
	// WASI has files, clocks, randomness and tasks on one thread, so the
	// system's packages that need no more than those build there.
	wasiStd := []string{}
	for _, p := range hostedStd {
		switch p {
		case "context", "flag", "log", "os", "rand", "sync":
		default:
			wasiStd = append(wasiStd, p)
		}
	}
	for _, tg := range []target.Target{{OS: "none", Arch: "amd64"}, {OS: "none", Arch: "arm64"}, {OS: "wasi", Arch: "wasm32"}} {
		hosted := hostedStd
		if tg.IsWasm() {
			hosted = wasiStd
		}
		var refused []string
		for _, e := range entries {
			if !e.IsDir() || e.Name() == "prelude" {
				continue
			}
			dir := filepath.Join(stdRoot, e.Name())
			_, errs := CheckDir(Config{StdRoot: stdRoot, Target: tg}, dir)
			switch {
			case len(errs) == 0:
			case len(errs) == 1 && strings.Contains(errs[0].Msg, "no .dx files in") && strings.HasSuffix(errs[0].Msg, "for "+tg.String()):
				refused = append(refused, e.Name())
			default:
				t.Errorf("%s: %s half builds: %v", tg, e.Name(), errs[0])
			}
		}
		sort.Strings(refused)
		if strings.Join(refused, " ") != strings.Join(hosted, " ") {
			t.Errorf("%s refuses %v, want %v", tg, refused, hosted)
		}
	}
}

// TestNoneRefusesTasks checks what needs the scheduler under none: a
// spawn, a channel made, a send, a receive and a select are errors, a
// channel type alone is not, and on a system they are all fine.
func TestNoneRefusesTasks(t *testing.T) {
	src := []byte(`fn work(c: own chan int) {
    c <- 1
}

fn main() {
    let c = chan int(1)
    spawn work(c.copy())
    let n = <-c or 0
    select {
        case v := <-c: { discard v }
    }
    print(f"{n}")
}
`)
	_, errs := Check(Config{StdRoot: stdRoot, Target: target.Target{OS: "none", Arch: "amd64"}}, "m.dx", src)
	want := map[int]string{2: "a send needs tasks", 6: "a channel needs tasks", 7: "spawn needs tasks", 8: "a receive needs tasks", 9: "select needs tasks"}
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
