package main

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// Reproducible builds (SPEC §10).
//
// A release build holds no path and no time: the generated C has no
// line directives, the runtime uses neither __FILE__ nor __DATE__, and
// objects are cached by content. The same sources, compiler and flags
// give the same executable byte for byte, whatever directory they are
// built in, whenever, and whether the cache was cold or warm.
//
// A debug build (-g) is for a debugger on this machine, so by default
// its debug information names the sources where they are, which is
// what lets `break file.aj:12` and a panic trace find them from any
// directory. -trimpath gives that up for a build that is the same
// everywhere: the sources are named relative to the module's root (or
// to the directory of a lone file), the standard library's under
// aljuna/std, and the directory of the cache where the generated C is
// compiled is the current one: a debugger started at the module's root
// finds the sources, and a panic trace names them from there.

// trimmedStd and trimmedDebugDir are what -trimpath calls the standard
// library and the directory the generated C is compiled in.
const (
	trimmedStd      = "aljuna/std"
	trimmedDebugDir = "."
)

// trimMaps is what -trimpath replaces in the paths a build of name
// would record: each pair is a directory and what stands for it, ""
// for the directory paths become relative to.
func trimMaps(name string) [][2]string {
	var maps [][2]string
	abs, err := filepath.Abs(name)
	if err == nil {
		root := abs
		if strings.HasSuffix(abs, ".aj") {
			root = filepath.Dir(abs)
		}
		if m, err := checker.FindModule(root); err == nil && m != nil {
			root = m.Root
		}
		maps = append(maps, [2]string{root, ""})
	}
	std := stdRootFor(name)
	if stdAbs, err := filepath.Abs(std); err == nil {
		maps = append(maps, [2]string{stdAbs, trimmedStd})
	}
	// The longer directory first: a standard library inside the tree
	// being built is the standard library.
	if len(maps) == 2 && len(maps[1][0]) > len(maps[0][0]) {
		maps[0], maps[1] = maps[1], maps[0]
	}
	return maps
}

// trimPaths rewrites the paths under each mapped directory in
// generated code: the line directives of C, the files of the IR's
// debug information, and anything else that spells one out.
func trimPaths(text string, maps [][2]string) string {
	for _, m := range maps {
		from := filepath.ToSlash(m[0])
		if from == "" || from == "/" {
			continue
		}
		to := m[1]
		if to != "" {
			to += "/"
		}
		text = strings.ReplaceAll(text, from+"/", to)
		if filepath.Separator != '/' {
			// C spells a backslash twice inside a string.
			text = strings.ReplaceAll(text, strings.ReplaceAll(m[0], `\`, `\\`)+`\\`, to)
		}
	}
	// A file of the IR's debug information whose name is now relative
	// is in ".", as the C compiler writes it for a unit with a relative
	// name: Apple's linker leaves out of a program's debug map a unit
	// it cannot place, and lldb, dsymutil and a panic's trace then have
	// no lines for the IR.
	return relativeDIFile.ReplaceAllString(text, `!DIFile(filename: "$1", directory: ".")`)
}

// relativeDIFile matches an IR file with a relative name and no
// directory.
var relativeDIFile = regexp.MustCompile(`!DIFile\(filename: "([^"/][^"]*)", directory: ""\)`)
