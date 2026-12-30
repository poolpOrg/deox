package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// staticBoxOut is what testdata/staticbox.dx prints, the same with a
// heap box and a static one.
const staticBoxOut = `green blue never
as? green
as? Never on a Color: true
turned blue, kept red, fresh red
held 2000, greens 333
loud
loud dropped
loud
loud dropped
line 3 dot
finished 35
ok 4
err worse
collected
`

// TestStaticBox runs testdata/staticbox.dx, whose values of a type with
// no data box into an interface through a static, immortal box (#1476
// (2)), on both backends: natively, under AddressSanitizer with
// LeakSanitizer on, which a free or a count of a static box would trip
// and a heap box left unreleased would leak to; and as a WASI module.
// cgen's TestStaticBoxSites pins which conversions take the static box.
func TestStaticBox(t *testing.T) {
	if testing.Short() {
		t.Skip("builds programs")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs(filepath.Join("testdata", "staticbox.dx"))
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"plain", "asan"} {
			t.Run(backend+"/"+mode, func(t *testing.T) {
				if backend == "llvm" {
					if _, err := exec.LookPath("clang"); err != nil {
						t.Skip("no clang")
					}
				}
				if mode == "asan" && runtime.GOOS != "linux" {
					t.Skip("LeakSanitizer is checked on Linux")
				}
				bin := filepath.Join(t.TempDir(), "prog")
				build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
				build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
				if mode == "asan" {
					build.Env = append(build.Env, "DEOX_CFLAGS=-fsanitize=address -g")
				}
				if out, err := build.CombinedOutput(); err != nil {
					if mode == "asan" && (strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize")) {
						t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
					}
					t.Fatalf("build: %v\n%s", err, out)
				}
				cmd := exec.Command(bin)
				cmd.Env = append(os.Environ(), "ASAN_OPTIONS=detect_leaks=1")
				var stdout, stderr strings.Builder
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				if err != nil || stdout.String() != staticBoxOut || strings.Contains(stderr.String(), "Sanitizer") {
					t.Errorf("run: %v, stdout:\n%s\nwant:\n%s\nstderr:\n%s", err, stdout.String(), staticBoxOut, lastLines(stderr.String(), 30))
				}
			})
		}
	}
	for _, backend := range wasmBackends {
		t.Run(backend+"/wasi", func(t *testing.T) {
			wasmReady(t)
			mod := filepath.Join(t.TempDir(), "prog.wasm")
			build := exec.Command(driver(t), "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", mod, src)
			build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "wasmtime", "run", mod)
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil || stdout.String() != staticBoxOut {
				t.Errorf("wasmtime: %v, stdout:\n%s\nwant:\n%s\n%s", err, stdout.String(), staticBoxOut, lastLines(stderr.String(), 12))
			}
		})
	}
}
