package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// TestWordcount generates C for the word counter, compiles it with the
// system C compiler, runs it on two small files, and checks the output.
func TestWordcount(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	src, err := os.ReadFile("../../examples/wordcount.aj")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "wordcount.aj", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	dir := t.TempDir()
	h, rt := Runtime()
	for name, content := range map[string]string{"aj.h": h, "aj.c": rt, "prog.c": c} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "wc")
	cmd := exec.Command("cc", "-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-o", bin,
		filepath.Join(dir, "prog.c"), filepath.Join(dir, "aj.c"), "-I", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s\n--- generated C ---\n%s", err, out, c)
	}
	a := filepath.Join(dir, "a.txt")
	b := filepath.Join(dir, "b.txt")
	empty := filepath.Join(dir, "empty.txt")
	os.WriteFile(a, []byte("one two three\nfour\n"), 0o644)
	os.WriteFile(b, []byte("  five   six  "), 0o644)
	os.WriteFile(empty, nil, 0o644)
	out, err := exec.Command(bin, a, b, empty, filepath.Join(dir, "missing.txt")).CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	got := string(out)
	for _, want := range []string{a + ": 4", b + ": 2", empty + ": " + empty + ": empty", "missing.txt: not found", "total: 6"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}
