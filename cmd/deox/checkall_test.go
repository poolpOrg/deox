package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckTree: `deox check DIR/...` checks every package below DIR
// in one process and reports each in a line: ok, FAIL with the
// package's errors on stderr as `deox check DIR` prints them, or skip
// for a package none of whose files is for the target, which fails
// nothing. The status is 1 when a package failed. One directory is
// checked as before.
func TestCheckTree(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	write := func(name, src string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("tree/good/good.dx", "pub fn one() -> int => 1\n")
	write("tree/deep/er/er.dx", "pub fn two() -> int => 2\n")
	write("tree/bare/bare.dx", "@build(os == \"none\")\n\npub fn three() -> int => 3\n")
	write("tree/testdata/skipped/skipped.dx", "this is not deox\n")
	out, errs, code := cli(t, cache, dir, "", "check", "tree/...")
	want := "ok    tree/deep/er\nok    tree/good\nok: 2 packages for "
	if code != 0 || !strings.Contains(out, "skip  tree/bare (not built for ") || !strings.Contains(out, want) || strings.Contains(out, "testdata") {
		t.Errorf("check tree/...: exit %d\n%s%s", code, out, errs)
	}
	if !strings.HasSuffix(strings.TrimSpace(out), ", 1 not built") {
		t.Errorf("the last line does not count the package that is not built:\n%s", out)
	}
	// For the target the bare package is written for, it is checked.
	if out, errs, code := cli(t, cache, dir, "", "check", "-target", "none/amd64", "tree/..."); code != 0 || !strings.Contains(out, "ok    tree/bare\n") {
		t.Errorf("check -target none/amd64 tree/...: exit %d\n%s%s", code, out, errs)
	}
	write("tree/bad/bad.dx", "pub fn four() -> int => \"four\"\n")
	out, errs, code = cli(t, cache, dir, "", "check", "tree/...")
	if code != 1 || !strings.Contains(out, "FAIL  tree/bad\n") || !strings.Contains(out, "ok    tree/good\n") || !strings.Contains(out, "FAIL: 1 of 4 packages failed for ") {
		t.Errorf("check tree/... with a package that fails: exit %d\n%s%s", code, out, errs)
	}
	if !strings.Contains(errs, "bad.dx:1:") || !strings.Contains(errs, "1 error(s)") {
		t.Errorf("the failing package's errors are not on stderr:\n%s", errs)
	}
	// One directory, as it always was.
	if out, _, code := cli(t, cache, dir, "", "check", "tree/good"); code != 0 || out != "ok\n" {
		t.Errorf("check tree/good: exit %d: %q", code, out)
	}
	if _, errs, code := cli(t, cache, dir, "", "check", "tree/bare"); code != 1 || !strings.Contains(errs, "deox check: no .dx files in ") {
		t.Errorf("check tree/bare: exit %d\n%s", code, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "check", "nothing/..."); code != 1 || errs == "" {
		t.Errorf("check nothing/...: exit %d\n%s", code, errs)
	}
}
