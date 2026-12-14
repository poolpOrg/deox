package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestStdJSWebTests runs std/js's own tests where they can run as
// WebAssembly: built by deox web -test and run under node with the
// deox_test.js it writes, each test in a fresh instance. Under wasmtime
// they cannot start (the module imports deox_js, JavaScript's side,
// which only a page or node gives it: deox test says so and runs
// none), so this is the one place std/js's tests run for wasi/wasm32.
// The report is the host's deox test's, times aside.
func TestStdJSWebTests(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	pkg, err := filepath.Abs(filepath.Join("..", "..", "std", "js"))
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	want, errs, code := cli(t, cache, pkg, "", "test", ".")
	if code != 0 {
		t.Fatalf("deox test std/js on this machine: exit %d\n%s%s", code, want, errs)
	}
	if !strings.Contains(want, " passed") {
		t.Fatalf("deox test std/js ran no test:\n%s", want)
	}
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "web")
			if o, errs, code := cli(t, cache, pkg, "", "web", "-test", "-backend="+backend, "-o", out, "."); code != 0 {
				t.Fatalf("deox web -test std/js: exit %d\n%s%s", code, o, errs)
			}
			if err := os.WriteFile(filepath.Join(out, "run.mjs"), []byte(nodeTests), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("node", "run.mjs")
			cmd.Dir = out
			got, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("std/js's tests under node: %v\n%s", err, got)
			}
			if sameReport(string(got)) != sameReport(want) {
				t.Errorf("the page's report is not deox test's\n--- page\n%s--- deox test\n%s", got, want)
			}
		})
	}
}
