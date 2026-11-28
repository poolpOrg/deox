package checker

import (
	"os"
	"testing"
)

// TestEffects checks what the effects pass infers (effects.go): over
// testdata/err/effects.dx, whose errors TestErrors checks, the
// functions that keep @noblock are the ones whose reach never parks,
// annotated or not, and functions that call each other keep it
// together.
func TestEffects(t *testing.T) {
	name := "testdata/err/effects.dx"
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := Check(Config{StdRoot: stdRoot}, name, src)
	want := map[string]bool{
		"leaf":    false,
		"middle":  false,
		"top":     false,
		"even":    true,
		"odd":     true,
		"ping":    false,
		"pong":    false,
		"nap":     false,
		"say":     false,
		"work":    true,
		"fine":    true,
		"through": false,
		"apply":   false,
		"closes":  false,
		"waits":   false,
		"quiet":   true,
		"tick":    true,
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
		if got := info.Effects[f]&NoBlock != 0; got != w {
			t.Errorf("%s: inferred @noblock = %v, want %v", f.Name(), got, w)
		}
	}
	for n := range want {
		if !seen[n] {
			t.Errorf("%s: not found in the entry package", n)
		}
	}
	// A builtin keeps what its declaration says: the prelude's len is
	// declared @noblock, print is not.
	builtins := map[string]bool{}
	for _, f := range info.Funcs {
		if f.Builtin && f.Pkg != nil && f.Pkg.Name == "prelude" && (f.Name() == "len" || f.Name() == "print") {
			builtins[f.Name()] = info.Effects[f]&NoBlock != 0
		}
	}
	if !builtins["len"] || builtins["print"] {
		t.Errorf("prelude builtins: len @noblock = %v, print @noblock = %v", builtins["len"], builtins["print"])
	}
}
