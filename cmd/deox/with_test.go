package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWithChoosesFiles: a package with a file for -with blas and one
// for a build without runs the one its flags choose, through deox run,
// deox build and deox test, and the script cache keeps the two
// executables of one file apart.
func TestWithChoosesFiles(t *testing.T) {
	cache := t.TempDir()
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.dx", "fn main() {\n\tprintln(how())\n}\n")
	write("blas.dx", "@build(with(\"blas\"))\n\nfn how() -> string { return \"blas\" }\n")
	write("portable.dx", "@build(!with(\"blas\"))\n\nfn how() -> string { return \"portable\" }\n")
	write("how_test.dx", "@test fn how_is_one() {\n\tassert(how() == \"blas\" || how() == \"portable\", how())\n}\n")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"run", "."}, "portable"},
		{[]string{"run", "-with", "blas", "."}, "blas"},
		{[]string{"run", "-with", "other", "."}, "portable"},
	} {
		out, errs, code := cli(t, cache, dir, "", c.args...)
		if code != 0 || strings.TrimSpace(out) != c.want {
			t.Errorf("deox %s: %q (%s, exit %d), want %q", strings.Join(c.args, " "), out, errs, code, c.want)
		}
	}
	bin := filepath.Join(t.TempDir(), "prog")
	if _, errs, code := cli(t, cache, dir, "", "build", "-with", "blas", "-o", bin, "."); code != 0 {
		t.Fatalf("deox build -with blas: %s", errs)
	}
	if out, err := exec.Command(bin).Output(); err != nil || strings.TrimSpace(string(out)) != "blas" {
		t.Errorf("the -with blas build printed %q (%v)", out, err)
	}
	if out, errs, code := cli(t, cache, dir, "", "test", "-v", "-with", "blas", "."); code != 0 || !strings.Contains(out, "ok   how_is_one") {
		t.Errorf("deox test -with blas: %s%s", out, errs)
	}
	// A lone file, as a script: once its build without -with is in the
	// cache, the build with -with blas must not be handed it.
	script := filepath.Join(dir, "lone.dx")
	if err := os.WriteFile(script, []byte("@build(!with(\"blas\"))\n\nfn main() {\n\tprintln(\"portable\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if out, errs, code := cli(t, cache, dir, "", "run", script); code != 0 || strings.TrimSpace(out) != "portable" {
			t.Errorf("deox run lone.dx: %q (%s)", out, errs)
		}
	}
	if _, errs, code := cli(t, cache, dir, "", "run", "-with", "blas", script); code == 0 || !strings.Contains(errs, "excludes it from a build") {
		t.Errorf("deox run -with blas lone.dx: exit %d, %s; want the file refused, not the cached run", code, errs)
	}
}
