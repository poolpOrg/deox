package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestGDBNiche: the printers show an Option of a sync handle, which is
// the handle's struct with a null pointer for None (#1687), as Some or
// None, from a debug build of either backend.
func TestGDBNiche(t *testing.T) {
	src, err := filepath.Abs("testdata/dbgniche.dx")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	stop := ""
	for i, line := range strings.Split(string(data), "\n") {
		if strings.HasSuffix(line, "// stop: niche") {
			stop = strconv.Itoa(i + 1)
		}
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := llvmClang(); err != nil {
					t.Skip("no clang")
				}
			}
			dir := t.TempDir()
			bin := filepath.Join(dir, "prog")
			build := exec.Command(driver(t), "build", "-g", "-backend="+backend, "-o", bin, src)
			build.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(dir, "cache"), "DEOX_STD="+std)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("deox build -g -backend=%s: %v\n%s", backend, err, out)
			}
			out := gdbBatch(t, bin, nil, "break dbgniche.dx:"+stop, "run", "deox-locals")
			wantLines(t, out,
				`frz = Some(sync.Frozen[int])`,
				`nofrz = None`,
				`mu = Some(sync.Mutex[int])`,
			)
		})
	}
}
