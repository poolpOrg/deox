package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// zeroSizeWant is what testdata/zerosize.dx prints: each container and
// operation on [0]u8 elements, counted.
const zeroSizeWant = `push 20
iterate 20
index 0
pop 19
get true true
contains true index_of Some(0)
swap remove 18
slice 3
with_capacity extend 18
filled 5
map 18
only-field struct 10
map value 2
map key 1 4
map zero entry 1 1
set 1 true 1 1
set remove 0 false
option true
deque 1
sort 18
chan true
clear 0
`

// TestZeroSizedElements: a [0]T has a size of 0, as C gives a
// zero-length array and LLVM gives [0 x T], and the runtime handles it
// (#2492). testdata/zerosize.dx takes [0]u8 elements through a list
// (push, iterate, index, pop, get, contains, index_of, swap, remove, a
// slice, with_capacity, extend, filled, map, sort, clear), a list of a
// struct whose only field is a [0]u8, a map with a [0]u8 value, one with
// a [0]u8 key, one whose key and value are both (its entry 0 bytes), a
// Set (insert, contains, remove, with_capacity, items), an Option, a
// Deque and a channel, on both backends, as built and under
// AddressSanitizer and UndefinedBehaviorSanitizer: no division by an
// element size of 0 (a list's growth divided by it, SIGFPE), no
// malloc(0) read as out of memory, and no zero-length copy at a null
// pointer, which UBSan's nonnull check reports. zerosize_oob.dx indexes
// past such a list: the check is on the count.
func TestZeroSizedElements(t *testing.T) {
	cache := sharedCache(t)
	for _, backend := range []string{"c", "llvm"} {
		for _, san := range []struct{ name, flags string }{
			{"plain", ""},
			{"asan", "-fsanitize=address,undefined -fno-sanitize-recover=undefined -g"},
		} {
			t.Run(backend+"/"+san.name, func(t *testing.T) {
				bin := buildFile(t, cache, "zerosize.dx", []string{"DEOX_CFLAGS=" + san.flags}, "-backend="+backend)
				out, err := exec.Command(bin).CombinedOutput()
				if err != nil || strings.Contains(string(out), "Sanitizer") || strings.Contains(string(out), "runtime error") || string(out) != zeroSizeWant {
					t.Fatalf("zerosize.dx: %v\n%s\nwant:\n%s", err, out, zeroSizeWant)
				}
			})
		}
		t.Run(backend+"/out-of-bounds", func(t *testing.T) {
			bin := buildFile(t, cache, "zerosize_oob.dx", nil, "-backend="+backend)
			out, err := exec.Command(bin).CombinedOutput()
			if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() == 0 || !strings.HasPrefix(string(out), "panic: index out of range") || strings.Contains(string(out), "not reached") {
				t.Fatalf("zerosize_oob.dx ended with %v and printed:\n%s\nwant an index panic", err, out)
			}
		})
	}
}

// TestFreeZeroSize: testdata/freestanding/zerosize.dx on the 32-bit
// cores, under qemu's user-mode emulation, both backends, linked with no
// library: a list of [0]u8 grown, iterated and sorted, with_capacity's
// of a list and of a map (a division by sizeof at compile time), a map
// whose key and value are zero-sized, and three @c structs holding a
// [0]T, ending in one, of one alone, and with one between two u8s,
// whose sizes, each the stride of two of deox's, must be C's sizeof of
// the same structs (zerosize.c): SPEC §11.20's layout, which a size of 1
// for [0]T would have broken (#2492). The checker's figures for them are
// internal/checker's TestZeroSizedLayout.
func TestFreeZeroSize(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the host is written for Linux's system calls")
	}
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	cache, dir := t.TempDir(), t.TempDir()
	src, _ := filepath.Abs("testdata/freestanding/zerosize.dx")
	helperC, _ := filepath.Abs("testdata/freestanding/zerosize.c")
	hostC, _ := filepath.Abs("testdata/freestanding/host.c")
	const want = "list 19 20 map 1 with_capacity 1 1\n@c struct ending in [0]u8: deox 4, C 4\n@c struct of [0]u8 alone: deox 0, C 0\n@c struct with [0]u32 between u8s: deox 8, C 8\n"
	for _, c := range []struct{ name, target, emu, cpu string }{
		{"rv32imac", "none/riscv32", "riscv32", "rv32"},
		{"cortexm33", "none-cortexm33/arm", "arm", "cortex-m33"},
		{"cortexm4", "none/arm", "arm", "cortex-m4"},
	} {
		emu := qemuUser(c.emu)
		if emu == "" {
			t.Skipf("no qemu-%s", c.emu)
		}
		tg, err := target.Parse(c.target)
		if err != nil {
			t.Fatal(err)
		}
		objs := []string{}
		for _, cs := range []string{hostC, helperC} {
			o := filepath.Join(dir, c.name+"-"+strings.TrimSuffix(filepath.Base(cs), ".c")+".o")
			args := append(append([]string{"--target=" + tg.Triple()}, target.FreeArchFlags(tg)...),
				"-std=gnu11", "-O1", "-ffreestanding", "-nostdlib", "-fno-stack-protector", "-ffunction-sections", "-c", cs, "-o", o)
			if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
				t.Skipf("this clang does not build for %s: %v\n%s", c.target, err, out)
			}
			objs = append(objs, o)
		}
		for _, backend := range []string{"c", "llvm"} {
			t.Run(c.name+"/"+backend, func(t *testing.T) {
				obj, bin := filepath.Join(dir, c.name+"-"+backend+".o"), filepath.Join(dir, c.name+"-"+backend+".elf")
				cmd := exec.Command(driver(t), "build", "-backend="+backend, "-target", c.target, "-o", obj, src)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_CFLAGS=-ffunction-sections -fdata-sections")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("deox build -target %s: %v\n%s", c.target, err, out)
				}
				link := append([]string{"-static", "--gc-sections", "-e", "_start", "-o", bin}, append(objs, obj)...)
				if out, err := exec.Command("ld.lld", link...).CombinedOutput(); err != nil {
					t.Fatalf("linking with no library: %v\n%s", err, out)
				}
				run := exec.Command(emu, "-cpu", c.cpu, bin)
				run.Dir = dir
				out, err := run.CombinedOutput()
				if err != nil || string(out) != want {
					t.Errorf("under %s -cpu %s: %v\n%s\nwant:\n%s", filepath.Base(emu), c.cpu, err, out, want)
				}
			})
		}
	}
}
