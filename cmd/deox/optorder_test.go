package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestOptionOrder runs programs that make, match, compare, format and
// evaluate at build time Options, under both backends, with the std as
// it is and with a prelude whose Option declares None before Some, and
// holds their output to be the same. Nothing in the compiler may depend
// on the order of Option's variants: the generators and the build-time
// evaluator read the tags the prelude declares (cgen's optTag, the
// evaluator's optValue), and a niche Option goes by the variant's name.
func TestOptionOrder(t *testing.T) {
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	// A std of its own whose files are the real ones but for the
	// prelude's: its directories are made here and its files linked, so
	// that a package's directory is inside it, which is what makes a
	// package std's (dirInStd resolves a linked directory).
	swapped := t.TempDir()
	err = filepath.WalkDir(std, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(std, path)
		if rel == "prelude" && d.IsDir() {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(swapped, rel), 0o755)
		}
		return os.Symlink(path, filepath.Join(swapped, rel))
	})
	if err != nil {
		t.Fatal(err)
	}
	prelude := filepath.Join(swapped, "prelude")
	if err := os.Mkdir(prelude, 0o755); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(filepath.Join(std, "prelude"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.IsDir() {
			// What is not a source file, the fuzz corpus under
			// testdata, is the real one's, linked as the other
			// packages' files are.
			if err := os.Symlink(filepath.Join(std, "prelude", f.Name()), filepath.Join(prelude, f.Name())); err != nil {
				t.Fatal(err)
			}
			continue
		}
		b, err := os.ReadFile(filepath.Join(std, "prelude", f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if f.Name() == "prelude.dx" {
			const decl = "pub enum Option[T] {\n    /// A value is there.\n    Some(T)\n    /// No value.\n    None\n}"
			if !bytes.Contains(b, []byte(decl)) {
				t.Fatal("the prelude's Option is not declared as this test swaps it")
			}
			b = bytes.Replace(b, []byte(decl), []byte("pub enum Option[T] {\n    /// No value.\n    None\n    /// A value is there.\n    Some(T)\n}"), 1)
		}
		if err := os.WriteFile(filepath.Join(prelude, f.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	backends := []string{"c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "llvm")
	}
	run := func(stdRoot, cache, backend, src string) (string, int) {
		cmd := exec.Command(driver(t), "run", "-backend="+backend, src)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+stdRoot)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		code := 0
		if err := cmd.Run(); err != nil {
			ee, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatal(err)
			}
			code = ee.ExitCode()
		}
		return out.String(), code
	}
	asIs, other := t.TempDir(), t.TempDir()
	progs := []string{"testdata/optorder.dx"}
	for _, name := range []string{"nonetest", "derivedorder", "derivedformat", "evalreflect", "evalpeg", "opborrows"} {
		progs = append(progs, filepath.Join("../../internal/checker/testdata/ok", name+".dx"))
	}
	for _, p := range progs {
		src, _ := filepath.Abs(p)
		name := strings.TrimSuffix(filepath.Base(p), ".dx")
		for _, backend := range backends {
			t.Run(name+"/"+backend, func(t *testing.T) {
				want, wcode := run(std, asIs, backend, src)
				got, gcode := run(swapped, other, backend, src)
				if got != want || gcode != wcode {
					t.Errorf("with None declared first: exit %d\n%s\nwith Some first: exit %d\n%s", gcode, got, wcode, want)
				}
				if strings.Contains(want, "does not support") || strings.Contains(want, "panic: runtime error") {
					t.Errorf("the program does not run as it is:\n%s", want)
				}
			})
		}
	}
}
