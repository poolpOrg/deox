package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPolymorphicRecursion: a build of a generic function that calls
// itself with ever larger types stops with the checker's error at the
// call, in seconds, instead of instantiating without end; recursion in
// generic code at finitely many types still builds and runs (SPEC
// §11.21).
func TestPolymorphicRecursion(t *testing.T) {
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	cache := sharedCache(t)
	build := func(name string) (string, []byte, error) {
		bin := filepath.Join(t.TempDir(), strings.TrimSuffix(name, ".dx"))
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, driver(t), "build", "-o", bin, filepath.Join("testdata", name))
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
		out, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			t.Fatalf("deox build %s still running after 2 minutes\n%s", name, out)
		}
		return bin, out, err
	}

	_, out, err := build("polyrec.dx")
	if err == nil {
		t.Fatalf("polyrec.dx built\n%s", out)
	}
	want := "polyrec.dx:6:20: deep[T] instantiates itself with ever larger types: T becomes (T, int), then ((T, int), int)"
	if !strings.Contains(string(out), want) {
		t.Errorf("polyrec.dx: want %q in\n%s", want, out)
	}

	bin, out, err := build("polyrecfinite.dx")
	if err != nil {
		t.Fatalf("polyrecfinite.dx: %v\n%s", err, out)
	}
	got, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatalf("polyrecfinite: %v", err)
	}
	if string(got) != "10000 2000 1000\n" {
		t.Errorf("polyrecfinite printed %q, want %q", got, "10000 2000 1000\n")
	}
}
