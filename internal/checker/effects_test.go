package checker

import (
	"os"
	"testing"
)

// TestEffects checks what the effects pass infers (effects.go): over
// testdata/err/effects.dx, whose errors TestErrors checks, the
// functions that keep @noblock are the ones whose reach never parks,
// and those that keep @noalloc the ones whose reach never allocates or
// frees, annotated or not; functions that call each other keep an
// effect together, and the two effects are inferred apart.
func TestEffects(t *testing.T) {
	name := "testdata/err/effects.dx"
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := Check(Config{StdRoot: stdRoot}, name, src)
	const both = NoBlock | NoAlloc
	want := map[string]Effect{
		"leaf":    NoAlloc,
		"middle":  NoAlloc,
		"top":     NoAlloc,
		"even":    both,
		"odd":     both,
		"ping":    NoAlloc,
		"pong":    NoAlloc,
		"nap":     0,
		"say":     0,
		"work":    both,
		"fine":    NoBlock, // a push and a spawn allocate
		"through": 0,
		"apply":   both,    // f is transparent: checked where it is passed
		"closes":  NoAlloc, // the closure it passes to apply receives
		"waits":   0,
		"quiet":   both,
		"tick":    both,
		"sums":    both,
		"grows":   NoBlock,
		"deep":    NoBlock,
		"middle2": NoBlock,
		"boxes":   NoBlock,
		"chans":   NoBlock,
		"spawns":  NoBlock,
		"formats": NoBlock,
		"concat":  NoBlock,
		"owns":    NoBlock,
		"stores":  NoBlock,
		"keeps":   both,
		"lend":    both,
		"lends":   both,
		"moves":   NoBlock,
		"lifts":   NoBlock,
		"escapes": NoBlock,
		"upper":   NoBlock,
		"spawner": NoBlock,
		"finds":   both, // memchr is declared with all four
		"rfinds":  0,    // memrchr with none
	}
	seen := map[string]bool{}
	for d, f := range info.Funcs {
		if f.Pkg == nil || !f.Pkg.IsMain || d.Receiver != nil {
			continue
		}
		w, ok := want[f.Name()]
		if !ok {
			continue
		}
		seen[f.Name()] = true
		for _, ce := range checked {
			if ce.eff == NoPanic || ce.eff == Realtime {
				continue // nopanic.dx's and realtime.dx's, below
			}
			if got := info.Effects[f]&ce.eff != 0; got != (w&ce.eff != 0) {
				t.Errorf("%s: inferred @%s = %v, want %v", f.Name(), ce.attr, got, !got)
			}
		}
	}
	for n := range want {
		if !seen[n] {
			t.Errorf("%s: not found in the entry package", n)
		}
	}
	// A builtin keeps what its declaration says: the prelude's len is
	// declared @noblock and @noalloc, print neither, push @noblock
	// alone and push_within both.
	builtins := map[string]Effect{}
	for _, f := range info.Funcs {
		if f.Builtin && f.Pkg != nil && f.Pkg.Name == "prelude" {
			switch f.Name() {
			case "print", "push_within":
				builtins[f.Name()] = info.Effects[f]
			case "len", "push":
				if f.Recv != nil && f.Recv.Obj.Name() == "List" {
					builtins[f.Name()] = info.Effects[f]
				}
			}
		}
	}
	for n, w := range map[string]Effect{"len": allChecked, "print": 0, "push": NoBlock, "push_within": allChecked} {
		if builtins[n] != w {
			t.Errorf("prelude builtin %s: effects %b, want %b", n, builtins[n], w)
		}
	}
}

// TestEffectsNoPanic reads what @nopanic inference finds in nopanic.dx:
// the functions that keep it, the ones that do not, and the reach the
// backends emit without a stack check.
func TestEffectsNoPanic(t *testing.T) {
	name := "testdata/err/nopanic.dx"
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := Check(Config{StdRoot: stdRoot}, name, src)
	keeps := map[string]bool{
		"Biquad.run": true, "fine": true, "helper": true, "guarded": true,
		"adds": false, "counts": false, "negates": false, "divides": false, "signed": false,
		"shifts": false, "narrows": false, "floors": false, "picks": false, "slices": false,
		"looks": false, "gives_up": false, "insists": false, "down": false, "tick": false,
		"tock": false, "through": false, "finds": false, "generic": true, "boxes": false,
		"pushes": false, "handle": false, "sends": false,
	}
	// The reach of the @nopanic functions that keep it: helper is
	// there because fine calls it.
	reach := map[string]bool{"Biquad.run": true, "fine": true, "helper": true, "guarded": true, "generic": true}
	seen := map[string]bool{}
	for d, f := range info.Funcs {
		if f.Pkg == nil || !f.Pkg.IsMain {
			continue
		}
		n := f.Name()
		if d.Receiver != nil && f.Recv != nil {
			n = f.Recv.Obj.Name() + "." + n
		}
		w, ok := keeps[n]
		if !ok {
			continue
		}
		seen[n] = true
		if got := info.Effects[f]&NoPanic != 0; got != w {
			t.Errorf("%s: inferred @nopanic = %v, want %v", n, got, w)
		}
		if _, got := info.NoPanicCalls[f]; got != reach[n] {
			t.Errorf("%s: in NoPanicCalls = %v, want %v", n, got, reach[n])
		}
		if n == "fine" {
			var names []string
			for _, c := range info.NoPanicCalls[f] {
				names = append(names, c.Name())
			}
			if len(names) != 1 || names[0] != "helper" {
				t.Errorf("fine calls %v, want [helper]", names)
			}
		}
	}
	for n := range keeps {
		if !seen[n] {
			t.Errorf("%s: not found in the entry package", n)
		}
	}
	for _, f := range info.Funcs {
		if f.Builtin && f.Pkg != nil && f.Pkg.Name == "math" && f.Name() == "sqrt" && info.Effects[f]&NoPanic == 0 {
			t.Errorf("math.sqrt is not @nopanic")
		}
	}
}

// TestEffectsRealtime reads what @realtime inference finds in
// realtime.dx: the Biquad and an atomic keep it, a copied string, a
// select, a lock, a system call and a trap do not, and a @realtime
// function is in the reach the backends emit without a stack check.
func TestEffectsRealtime(t *testing.T) {
	name := "testdata/err/realtime.dx"
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := Check(Config{StdRoot: stdRoot}, name, src)
	keeps := map[string]bool{
		"Biquad.run": true, "bump": true, "Copier.run": false, "polls": false,
		"locks": false, "says": false, "naps": false, "adds": false,
	}
	seen := map[string]bool{}
	for d, f := range info.Funcs {
		if f.Pkg == nil || !f.Pkg.IsMain {
			continue
		}
		n := f.Name()
		if d.Receiver != nil && f.Recv != nil {
			n = f.Recv.Obj.Name() + "." + n
		}
		w, ok := keeps[n]
		if !ok {
			continue
		}
		seen[n] = true
		if got := info.Effects[f]&Realtime != 0; got != w {
			t.Errorf("%s: inferred @realtime = %v, want %v", n, got, w)
		}
		if w && info.Effects[f]&allChecked != allChecked {
			t.Errorf("%s: keeps @realtime but not every other effect: %b", n, info.Effects[f])
		}
		// polls keeps @nopanic, and is there too.
		if _, in := info.NoPanicCalls[f]; w && !in {
			t.Errorf("%s: keeps @realtime and is not in NoPanicCalls", n)
		}
	}
	for n := range keeps {
		if !seen[n] {
			t.Errorf("%s: not found in the entry package", n)
		}
	}
}
