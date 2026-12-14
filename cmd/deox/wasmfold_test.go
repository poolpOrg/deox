package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWasmOptWithoutFold builds a page with a wasm-opt that does not
// know the pass folding functions alike (internal/wasmbuild's finish),
// as an old binaryen would not: the page is built unfolded, and runs.
func TestWasmOptWithoutFold(t *testing.T) {
	wasmReady(t)
	real, err := exec.LookPath("wasm-opt")
	if err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	if _, err := exec.LookPath("wasmtime"); err != nil {
		t.Skip("no wasmtime")
	}
	stub := t.TempDir()
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = --duplicate-function-elimination ]; then\n    echo \"Unknown option '$a'\" >&2\n    exit 1\n  fi\ndone\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(stub, "wasm-opt"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stub+string(os.PathListSeparator)+os.Getenv("PATH"))
	cache, dir := t.TempDir(), t.TempDir()
	src := "import \"time\"\n\nfn main() {\n    time.sleep(time.millisecond)\n    println(\"slept\")\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "sleeps.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if o, errs, code := cli(t, cache, dir, "", "web", "-o", "site", "sleeps.dx"); code != 0 {
		t.Fatalf("deox web with a wasm-opt that has no folding: exit %d\n%s%s", code, o, errs)
	}
	out, err := exec.Command("wasmtime", "run", filepath.Join(dir, "site", "app.wasm")).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "slept") {
		t.Errorf("the page built without folding does not run: %v\n%s", err, out)
	}
}
