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
		"apply":   0,
		"closes":  0,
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
	for n, w := range map[string]Effect{"len": both, "print": 0, "push": NoBlock, "push_within": both} {
		if builtins[n] != w {
			t.Errorf("prelude builtin %s: effects %b, want %b", n, builtins[n], w)
		}
	}
}
