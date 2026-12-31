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
// kept in the cache like any unit's. Its C is compiled in a directory of
// the cache named by its text (sourceDebugDir), which every program's
// object of it names: in the program's, two programs put two objects
// under its one key (#2417). trimmed is a -trimpath build, whose debug
// information calls that directory ".".
func debuggerObject(tc toolchain, cflags []string, cache string, trimmed bool) (string, error) {
	text := debugger.GDBSectionC()
	key := objectKey(tc.target, tc.cc[0], cflags, "", text)
	objDir := filepath.Join(cache, "obj")
	obj := filepath.Join(objDir, key+".o")
	if depCache != nil {
		// Under flags that name files, the object of the files as they
		// are now (#2426).
		if hit := depCache.Object(objDir, key, ".o"); hit != "" {
			return hit, nil
		}
	} else if _, err := os.Stat(obj); err == nil {
		return obj, nil
	}
	dir, err := sourceDebugDir(cache, "dbg-", [][2]string{{"dxdbg.c", text}})
	if err != nil {
		return "", fmt.Errorf("the debugger's script: %w", err)
	}
	src := filepath.Join(dir, "dxdbg.c")
	if trimmed {
		cflags = append(append([]string{}, cflags...), "-fdebug-prefix-map="+dir+"="+trimmedDebugDir)
	}
	tmp := obj + fmt.Sprintf(".%d", os.Getpid())
	args := append(append([]string{tc.cc[0]}, cflags...), "-c", "-o", tmp, src)
	var compile target.Compile
	if depCache != nil {
		args = append(args, target.DepFlags(tmp+".d")...)
		compile = depCache.Begin()
	}
	// In that directory: the one the compiler runs in is in the debug
	// information too (#2417).
	if err := tc.run("compile", dir, args); err != nil {
		return "", fmt.Errorf("compiling the debugger's script into the program failed")
	}
	if depCache != nil {
		placed, err := depCache.Place(objDir, key, ".o", tmp, tmp+".d", dir, compile)
		if err != nil {
			return "", fmt.Errorf("the debugger's script: %w", err)
		}
		if placed == tmp {
			// Not cached: linked from the build's own directory, not
			// left in the cache's (asm's review).
			placed = depCache.Uncached(tmp)
		}
		return placed, nil
	}
	if err := target.PlaceCached(tmp, obj); err != nil {
		return "", fmt.Errorf("the debugger's script: %w", err)
	}
	return obj, nil
}
