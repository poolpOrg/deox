package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// freeTrimProgram is a freestanding program with an export, which a
// host calls, and a main, which a firmware's board host does.
const freeTrimProgram = `fn add(a: u32, b: u32) -> u32 => u32.wrapping_add(a, b)

@export("entry") fn entry() -> u32 => add(1, 2)

fn main() {
}
`

// TestFreestandingTrimpath: a freestanding build -trimpath names no
// directory of the machine that built it (#2508). It compiled in a
// directory of its own, os.MkdirTemp's, with no map of it or of the one
// deox ran in, and its sources by their absolute paths: a -g object
// named all three, and two builds of one source differed. The program
// is built from two directories with two caches, on both backends, as
// an object for a core of each kind (an M33, riscv32, and amd64, a boot
// kernel's) and as firmware for two chips, the ESP32-C3's app image
// beside its ELF; with -g and without. Each pair is the same bytes, and
// none holds the directories it was built in or the build's own.
func TestFreestandingTrimpath(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("two freestanding builds a row, on both backends: skipped with -short")
	}
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		target   string
		firmware bool
		outs     []string // the extensions of what the build writes
	}
	rows := []row{
		{"none-cortexm33/arm", false, []string{".o"}},
		{"none/riscv32", false, []string{".o"}},
		{"none/amd64", false, []string{".o"}},
		{"none-cortexm33/arm", true, []string{".elf"}},
		{"none-esp32c3/riscv32", true, []string{".elf", ".bin"}},
	}
	for _, r := range rows {
		for _, backend := range []string{"c", "llvm"} {
			for _, debug := range []bool{true, false} {
				name := strings.ReplaceAll(r.target, "/", "_") + "/" + backend
				if r.firmware {
					name += "/firmware"
				}
				if debug {
					name += "/g"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					tg, err := target.Parse(r.target)
					if err != nil {
						t.Fatal(err)
					}
					probe := exec.Command("clang", "--target="+tg.Triple(), "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")
					probe.Stdin = strings.NewReader("int x;\n")
					if probe.Run() != nil {
						t.Skipf("no clang that builds for %s", tg.Triple())
					}
					root := t.TempDir()
					build := func(dir, cache, out string) map[string][]byte {
						t.Helper()
						if err := os.MkdirAll(dir, 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(dir, "free.dx"), []byte(freeTrimProgram), 0o644); err != nil {
							t.Fatal(err)
						}
						args := []string{"build", "-backend=" + backend, "-trimpath", "-target", r.target}
						if debug {
							args = append(args, "-g")
						}
						if r.firmware {
							args = append(args, "-buildmode=firmware")
						}
						args = append(args, "-o", out+r.outs[0], "free.dx")
						cmd := exec.Command(driver(t), args...)
						cmd.Dir = dir
						cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "DEOX_CFLAGS=")
						if msg, err := cmd.CombinedOutput(); err != nil {
							if r.firmware && strings.Contains(string(msg), "install the bare-metal gcc") {
								t.Skipf("no bare-metal gcc for the firmware's libgcc:\n%s", msg)
							}
							t.Fatalf("deox %s: %v\n%s", strings.Join(args, " "), err, msg)
						}
						got := map[string][]byte{}
						for _, ext := range r.outs {
							b, err := os.ReadFile(out + ext)
							if err != nil {
								t.Fatal(err)
							}
							got[ext] = b
						}
						return got
					}
					one, two := filepath.Join(root, "one", "deeper"), filepath.Join(root, "two")
					a := build(one, filepath.Join(root, "cache-one"), filepath.Join(root, "a"))
					b := build(two, filepath.Join(two, "cache-two"), filepath.Join(root, "b"))
					for _, ext := range r.outs {
						for _, bin := range [][]byte{a[ext], b[ext]} {
							for _, p := range []string{root, "deox-free-"} {
								if bytes.Contains(bin, []byte(p)) {
									t.Errorf("the %s holds %s", ext, p)
								}
							}
						}
						if !bytes.Equal(a[ext], b[ext]) {
							t.Errorf("the %s of builds in two directories, with two caches, differ (%d and %d bytes)\n%s", ext, len(a[ext]), len(b[ext]), describeDiff(a[ext], b[ext]))
						}
					}
				})
			}
		}
	}
}
