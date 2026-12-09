package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// nodeJSPIRun runs the page's module under node with the page's host,
// as a browser would, and prints what it wrote, its code and which way
// its tasks ran; with "nojspi" first, in an engine without JSPI.
const nodeJSPIRun = `import { readFileSync } from "node:fs";
if (process.argv[2] === "nojspi") delete WebAssembly.Suspending;
const { run } = await import(new URL("./deox_host.js", import.meta.url).href);
try {
  const r = await run(readFileSync(new URL("./app.wasm", import.meta.url)), { stdout: (s) => process.stdout.write(s), stderr: (s) => process.stdout.write(s) });
  console.log("code " + r.code + " jspi " + r.jspi);
} catch (e) {
  console.log("error: " + e.message);
}
`

// TestWebJSPI builds programs with tasks for a page both ways, with
// Asyncify and with -jspi, on both backends, and runs each under node
// with the page's host (deox_host.js): the same output and code either
// way, the -jspi module run through JSPI and the other not, a task's
// panic ending the page with 134, and a -jspi page in an engine without
// JSPI refused with why, where it would otherwise hang.
func TestWebJSPI(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	if out, err := exec.Command("node", "-e", `process.exit(typeof WebAssembly.Suspending === "function" && typeof WebAssembly.promising === "function" ? 0 : 1)`).CombinedOutput(); err != nil {
		v, _ := exec.Command("node", "--version").Output()
		t.Skipf("this node (%s) has no JSPI: %v %s", strings.TrimSpace(string(v)), err, out)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	run := func(t *testing.T, dir string, args ...string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(nodeJSPIRun), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("node", append([]string{"run.mjs"}, args...)...)
		cmd.Dir = dir
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	for _, c := range []struct{ prog, want string }{
		{"tasks.dx", "sum 96\ncode 0 jspi "},
		{"boom.dx", "panic: a task panics"},
	} {
		for _, backend := range wasmBackends {
			for _, jspi := range []bool{false, true} {
				name := strings.TrimSuffix(c.prog, ".dx") + "/" + backend
				args := []string{"web", "-backend=" + backend}
				if jspi {
					name += "/jspi"
					args = append(args, "-jspi")
				}
				t.Run(name, func(t *testing.T) {
					out := filepath.Join(t.TempDir(), "web")
					args := append(args, "-o", out, filepath.Join(wd, "testdata", "jspi", c.prog))
					if o, errs, code := cli(t, cache, wd, "", args...); code != 0 {
						t.Fatalf("deox %s: exit %d\n%s%s", strings.Join(args, " "), code, o, errs)
					}
					got := run(t, out)
					way := "jspi false"
					if jspi {
						way = "jspi true"
					}
					if !strings.Contains(got, c.want) {
						t.Errorf("want %q:\n%s", c.want, got)
					}
					if c.prog == "tasks.dx" && !strings.Contains(got, way) {
						t.Errorf("want %q:\n%s", way, got)
					}
					if c.prog == "boom.dx" && !strings.Contains(got, "code 134 "+way) {
						t.Errorf("want the page ended with 134, %s:\n%s", way, got)
					}
					if jspi && c.prog == "tasks.dx" {
						if got := run(t, out, "nojspi"); !strings.Contains(got, "error: this page was built with deox web -jspi and needs WebAssembly JSPI") {
							t.Errorf("without JSPI, want the page refused with why:\n%s", got)
						}
					}
				})
			}
		}
	}
}
