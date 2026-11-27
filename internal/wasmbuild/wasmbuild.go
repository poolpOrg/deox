// Package wasmbuild compiles and links a WebAssembly module for
// wasi/wasm32: the program's unit and the freestanding runtime compiled
// freestanding, the host of runtime/deox_wasi.c against wasi-libc, and
// the three linked by clang (docs/freestanding.md). `deox build` and
// `deox test` both build through it.
package wasmbuild

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/poolpOrg/deoxlang/internal/cgen"
	"github.com/poolpOrg/deoxlang/internal/target"
)

// Options says what to build.
type Options struct {
	C       string   // the program's unit, from cgen
	Out     string   // the module to write
	Clang   string   // the compiler; clang when empty
	Sysroot string   // wasi-libc's; Sysroot() when empty
	CFlags  []string // more flags for every unit ($DEOX_CFLAGS)
	Debug   bool     // -O0 -g rather than -O2
}

// Sysroot is where wasi-libc is found when nothing names it: named by
// $WASI_SYSROOT, or a system's package, or the wasi-sdk's. Empty when
// there is none.
func Sysroot() string {
	for _, dir := range []string{os.Getenv("WASI_SYSROOT"), "/usr/share/wasi-sysroot", "/opt/wasi-sdk/share/wasi-sysroot", "/usr/local/share/wasi-sysroot"} {
		if dir == "" {
			continue
		}
		if st, err := os.Stat(filepath.Join(dir, "include")); err == nil && st.IsDir() {
			return dir
		}
	}
	return ""
}

// Build writes the module.
func Build(o Options) error {
	t := target.Target{OS: "wasi", Arch: "wasm32"}
	clang := o.Clang
	if clang == "" {
		clang = "clang"
	}
	root := o.Sysroot
	if root == "" {
		root = Sysroot()
	}
	if root == "" {
		return fmt.Errorf("no wasi-libc for %s: name its sysroot with -sysroot or $WASI_SYSROOT (a wasi-libc package, or the wasi-sdk's share/wasi-sysroot)", t)
	}
	tmp, err := os.MkdirTemp("", "deox-wasm-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	h, rt := cgen.FreestandingRuntime()
	for name, content := range map[string]string{"deox.h": h, "deox_rt.c": rt, "prog.c": o.C, "host.c": cgen.WasiHost()} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	level := "-O2"
	if o.Debug {
		level = "-O0"
	}
	base := []string{"--target=" + t.Triple(), "--sysroot=" + root, "-std=gnu11", level, "-I", tmp, "-Wno-unused", "-Wno-parentheses-equality"}
	if o.Debug {
		base = append(base, "-g")
	}
	base = append(base, t.CFlags()...)
	base = append(base, o.CFlags...)
	var objs []string
	for _, unit := range []struct {
		name string
		free bool
	}{{"prog", true}, {"deox_rt", true}, {"host", false}} {
		obj := filepath.Join(tmp, unit.name+".o")
		args := append([]string{}, base...)
		if unit.free {
			// The program and the runtime see no C library, as for none.
			args = append(args, "-ffreestanding", "-fno-builtin")
		}
		args = append(args, "-c", filepath.Join(tmp, unit.name+".c"), "-o", obj)
		if out, err := exec.Command(clang, args...).CombinedOutput(); err != nil {
			return fmt.Errorf("compiling %s for %s failed:\n%s", unit.name, t, out)
		}
		objs = append(objs, obj)
	}
	// An 8 MiB stack, as the other systems give, at the bottom of
	// memory, below the data, where the prologue's check guards it.
	link := append(append([]string{"--target=" + t.Triple(), "--sysroot=" + root, "-o", o.Out}, objs...),
		"-Wl,-z,stack-size=8388608", "-Wl,--stack-first", "-lwasi-emulated-getpid")
	if out, err := exec.Command(clang, link...).CombinedOutput(); err != nil {
		return fmt.Errorf("linking for %s failed:\n%s", t, out)
	}
	return nil
}
