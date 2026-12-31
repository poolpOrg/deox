package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/poolpOrg/deox/internal/debugger"
	"github.com/poolpOrg/deox/internal/target"
)

// scriptCommand is `deox gdb-script` and `deox lldb-script`: it writes
// the debugger's script into the cache and prints its path, for
// `source` in gdb and `command script import` in lldb; with -print the
// script itself goes to standard output.
func scriptCommand(which string, args []string, stdout, stderr io.Writer) int {
	name, text := debugger.GDBName, debugger.GDBScript()
	if which == "lldb-script" {
		name, text = debugger.LLDBName, debugger.LLDBScript()
	}
	switch {
	case len(args) == 1 && args[0] == "-print":
		io.WriteString(stdout, text)
		return 0
	case len(args) != 0:
		fmt.Fprintf(stderr, "usage: deox %s [-print]\n", which)
		return 2
	}
	path, err := debugger.Install(filepath.Join(cacheDir(), "debugger"), name, text)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, path)
	return 0
}

// debuggerObject is the object that carries gdb's script inside a debug
// build (debugger.GDBSectionC), compiled once per compiler and flags and
// kept in the cache like any unit's. dir is the directory of the debug
// build's sources.
func debuggerObject(tc toolchain, cflags []string, dir, cache string) (string, error) {
	text := debugger.GDBSectionC()
	obj := filepath.Join(cache, "obj", objectKey(tc.target, tc.cc[0], cflags, "", text)+".o")
	if _, err := os.Stat(obj); err == nil {
		return obj, nil
	}
	src := filepath.Join(dir, "dxdbg.c")
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		return "", fmt.Errorf("the debugger's script: %w", err)
	}
	tmp := obj + fmt.Sprintf(".%d", os.Getpid())
	args := append(append([]string{tc.cc[0]}, cflags...), "-c", "-o", tmp, src)
	// In the directory of the build's sources, as the units are: the
	// directory the compiler runs in is in the debug information (#2417).
	if err := tc.run("compile", dir, args); err != nil {
		return "", fmt.Errorf("compiling the debugger's script into the program failed")
	}
	if err := target.PlaceCached(tmp, obj); err != nil {
		return "", fmt.Errorf("the debugger's script: %w", err)
	}
	return obj, nil
}
