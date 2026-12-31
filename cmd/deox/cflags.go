package main

import (
	"os"
	"path/filepath"
	"strings"
)

// userCFlags is $DEOX_CFLAGS, split into words, with each relative path
// a flag names made absolute against the directory deox is run from
// (#2420). The compiles of a build do not all run there: a debug build
// compiles its units, its runtime and gdb's script in directories of the
// cache (sourceDebugDir), and testrun and the freestanding paths in
// directories of their own, so -include rel.h was read from a cache
// directory and not found ("compiling the runtime failed", with no
// directory named). The flags as resolved are what the cache's keys
// hold (objectKey): the same relative flag in two directories names two
// files, which may differ. Under -trimpath the directory is mapped to
// "." like any other path compiled from where the user stands.
func userCFlags() []string {
	flags := strings.Fields(os.Getenv("DEOX_CFLAGS"))
	wd, err := os.Getwd()
	if err != nil {
		return flags
	}
	return absPathFlags(flags, wd)
}

// The C compiler's flags whose value is a path, as gcc and clang spell
// them: a flag joins this list when a build reads a file or directory it
// names, so that a relative value is resolved where the user stands.
var (
	// The value is the next word, or joined to the flag ("-Iinc").
	pathFlagsJoinable = []string{"-I", "-isystem", "-iquote", "-idirafter", "-isysroot"}
	// The value is the next word only: "-includex.h" is not a form of it.
	// A file, which the compiler looks for where it runs first and then
	// along the include chain: resolved only where it is there, beside
	// the user, so that -I inc -include only.h still finds inc/only.h.
	pathFlagsSeparate = []string{"-include", "-imacros"}
	// The value follows "=" ("-fprofile-use" alone takes none).
	pathFlagsEquals = []string{"-fprofile-use=", "-fprofile-instr-use=", "-fprofile-sample-use=", "-fsanitize-ignorelist=", "-fsanitize-blacklist=", "--sysroot="}
)

// absPathFlags is flags with each relative path a flag of the lists
// above names joined to wd. A value that is absolute is kept, as is one
// that starts with "=" or "$SYSROOT", which the compiler reads against
// the sysroot, and "-" (standard input, or -I-); a file of
// pathFlagsSeparate is resolved only where wd holds it.
func absPathFlags(flags []string, wd string) []string {
	abs := func(p string) string {
		if p == "" || p == "-" || filepath.IsAbs(p) || strings.HasPrefix(p, "=") || strings.HasPrefix(p, "$SYSROOT") {
			return p
		}
		return filepath.Join(wd, p)
	}
	absFile := func(p string) string {
		a := abs(p)
		if a == p {
			return p
		}
		if _, err := os.Stat(a); err != nil {
			return p
		}
		return a
	}
	out := make([]string, 0, len(flags))
	for i := 0; i < len(flags); i++ {
		f := flags[i]
		separate, file := false, false
		for _, s := range pathFlagsJoinable {
			separate = separate || f == s
		}
		for _, s := range pathFlagsSeparate {
			if f == s {
				separate, file = true, true
			}
		}
		if separate && i+1 < len(flags) {
			if file {
				out = append(out, f, absFile(flags[i+1]))
			} else {
				out = append(out, f, abs(flags[i+1]))
			}
			i++
			continue
		}
		rewritten := false
		for _, s := range pathFlagsJoinable {
			if p, ok := strings.CutPrefix(f, s); ok && p != "" && !separate {
				out = append(out, s+abs(p))
				rewritten = true
				break
			}
		}
		if !rewritten {
			for _, s := range pathFlagsEquals {
				if p, ok := strings.CutPrefix(f, s); ok {
					out = append(out, s+abs(p))
					rewritten = true
					break
				}
			}
		}
		if !rewritten {
			out = append(out, f)
		}
	}
	return out
}
