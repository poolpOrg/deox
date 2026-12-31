package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/poolpOrg/deox/internal/target"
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
//
// A word @FILE is the words of FILE, as gcc and clang read a response
// file: deox reads it, so that the keys hold what it says, not its name,
// whose edit would otherwise be no change (#2426).
//
// They are read once for a value of $DEOX_CFLAGS and a working directory
// (userCFlagsRead): a build asks for them in several places, its keys
// and its compiles among them, and a response file edited between two
// of those reads gave a key of one text and a compile of the other
// (rename's review of #2426, part 2).
func userCFlags() []string {
	env := os.Getenv("DEOX_CFLAGS")
	wd, err := os.Getwd()
	if err != nil {
		wd = ""
	}
	key := env + "\x00" + wd
	userCFlagsMu.Lock()
	defer userCFlagsMu.Unlock()
	flags, ok := userCFlagsRead[key]
	if !ok {
		flags = expandResponseFiles(strings.Fields(env), 0)
		if wd != "" {
			flags = absPathFlags(flags, wd)
		}
		userCFlagsRead[key] = flags
	}
	// A copy: callers append to it.
	return slices.Clone(flags)
}

var (
	userCFlagsMu   sync.Mutex
	userCFlagsRead = map[string][]string{}
)

// The C compiler's flags whose value is a path, as gcc and clang spell
// them: a flag joins this list when a build reads a file or directory it
// names, so that a relative value is resolved where the user stands.
// Left out on purpose: -iprefix, -iwithprefix and -iwithprefixbefore,
// whose values are joined to one another, not to a directory, and
// output flags (-o, -MF), which deox gives itself.
var (
	// A directory, the next word or joined to the flag ("-Iinc").
	pathFlagsJoinable = []string{"-I", "-isystem", "-iquote", "-idirafter", "-isysroot", "-B"}
	// A directory, the next word only.
	pathFlagsSeparateDir = []string{"--sysroot"}
	// A file, the next word only ("-includex.h" is not a form of it).
	// The compiler looks for it in the directory it runs in, then along
	// the #include "..." chain, as gcc documents for -include ("the
	// first directory searched for file is the preprocessor's working
	// directory ... If not found there, it is searched for in the
	// remainder of the #include "..." search chain"): so it is resolved
	// only where it is there, beside the user, and -I inc -include
	// only.h still finds inc/only.h.
	pathFlagsSeparateFile = []string{"-include", "-imacros", "-include-pch"}
	// A path after "=" ("-fprofile-use" alone takes none).
	pathFlagsEquals = []string{"-fprofile-use=", "-fprofile-instr-use=", "-fprofile-sample-use=", "-fsanitize-ignorelist=", "-fsanitize-blacklist=", "--sysroot="}
	// A file after "=", which a bare name finds elsewhere (a plugin in
	// the compiler's directory of them, a specs file along -B): resolved
	// only where it is there, as -include's.
	pathFlagsEqualsFile = []string{"-specs=", "-fplugin="}
)

// absPathFlags is flags with each relative path a flag of the lists
// above names joined to wd. A value that is absolute is kept, as is one
// that starts with "=" or "$SYSROOT", which the compiler reads against
// the sysroot, and "-" (standard input, or -I-); a file of
// pathFlagsSeparateFile or pathFlagsEqualsFile is resolved only where wd
// holds it.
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
		for _, l := range [][]string{pathFlagsJoinable, pathFlagsSeparateDir} {
			for _, x := range l {
				separate = separate || f == x
			}
		}
		for _, x := range pathFlagsSeparateFile {
			if f == x {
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
			for _, s := range pathFlagsEqualsFile {
				if p, ok := strings.CutPrefix(f, s); ok {
					out = append(out, s+absFile(p))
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

// cflagsNamePaths says whether flags name a file or a directory the
// compiler reads, a flag of the lists above in any of its forms: a
// build with such flags keys its objects by the contents of what each
// compile read (target.DepCache, #2426), since an edit of a header they
// reach changes the object, and the flags do not.
func cflagsNamePaths(flags []string) bool {
	for _, f := range flags {
		for _, l := range [][]string{pathFlagsJoinable, pathFlagsSeparateDir, pathFlagsSeparateFile, pathFlagsEquals, pathFlagsEqualsFile} {
			for _, p := range l {
				if f == p || strings.HasSuffix(p, "=") && strings.HasPrefix(f, p) {
					return true
				}
			}
		}
		for _, p := range pathFlagsJoinable {
			if strings.HasPrefix(f, p) {
				return true
			}
		}
	}
	return false
}

// cflagsNamedFiles are the files flags name, as they resolve them
// (userCFlags): a file of -include, -imacros, -include-pch, -specs= or
// -fplugin=, and the profile and ignorelist files of the "=" forms,
// those that are there. A compile is checked against their bytes before
// and after it (target.DepCache.Begin, #2426): known before the compile
// reads them, they need no trust in a file's times.
func cflagsNamedFiles(flags []string) []string {
	var files []string
	add := func(p string) {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			files = append(files, p)
		}
	}
	for i := 0; i < len(flags); i++ {
		f := flags[i]
		for _, s := range pathFlagsSeparateFile {
			if f == s && i+1 < len(flags) {
				add(flags[i+1])
			}
		}
		for _, l := range [][]string{pathFlagsEquals, pathFlagsEqualsFile} {
			for _, s := range l {
				if p, ok := strings.CutPrefix(f, s); ok && s != "--sysroot=" {
					add(p)
				}
			}
		}
	}
	return files
}

// cflagsSearchDirs are the directories flags search for a header, in
// the order the compiler searches them, whatever the order of the flags:
// -iquote's, then -I's, then -isystem's, then -idirafter's (after the
// system's own), each class in the flags' order, apart or joined
// (rename's review: -isystem b -I a searches a first). A set of the
// cache holds the names a header found later along them would have had
// in each earlier one, absent (target.DepCache.Dirs, #2426): a header
// put ahead of it is a compile again.
//
// cpath and cInclude are the directories $CPATH and $C_INCLUDE_PATH
// add, which the compiler searches after the -I's and the -isystem's
// respectively.
func cflagsSearchDirs(flags []string, cpath, cInclude []string) []string {
	classes := []string{"-iquote", "-I", "-isystem", "-idirafter"}
	byClass := make([][]string, len(classes))
	for i := 0; i < len(flags); i++ {
		f := flags[i]
		for c, s := range classes {
			if f == s && i+1 < len(flags) {
				byClass[c] = append(byClass[c], flags[i+1])
				i++
				break
			}
			if f != s && strings.HasPrefix(f, s) && (s != "-I" || !strings.HasPrefix(f, "-I-")) {
				byClass[c] = append(byClass[c], strings.TrimPrefix(f, s))
				break
			}
		}
	}
	byClass[1] = append(byClass[1], cpath...)
	byClass[2] = append(byClass[2], cInclude...)
	var dirs []string
	for _, c := range byClass {
		dirs = append(dirs, c...)
	}
	return dirs
}

// responseDepth is how deep response files may name one another, as
// libiberty's expandargv stops a file that names itself.
const responseDepth = 16

// expandResponseFiles is flags with each word @FILE replaced by the
// words FILE holds, read as gcc's libiberty reads them: split at white
// space, a quote ' or " holding white space until it closes, a
// backslash taking the character after it as it is; a word @FILE among
// them is read in turn. A file that cannot be read leaves its word, as
// the compiler does, which then says so.
func expandResponseFiles(flags []string, depth int) []string {
	var out []string
	for _, f := range flags {
		name, ok := strings.CutPrefix(f, "@")
		if !ok || name == "" || depth >= responseDepth {
			out = append(out, f)
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			out = append(out, f)
			continue
		}
		out = append(out, expandResponseFiles(responseWords(string(data)), depth+1)...)
	}
	return out
}

// responseWords splits a response file's text into its words.
func responseWords(text string) []string {
	var words []string
	var word strings.Builder
	in, quote, escaped := false, rune(0), false
	for _, r := range text {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped, in = false, true
		case r == '\\':
			escaped, in = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f':
			if in {
				words = append(words, word.String())
				word.Reset()
				in = false
			}
		default:
			word.WriteRune(r)
			in = true
		}
	}
	if in {
		words = append(words, word.String())
	}
	return words
}

// depKeyed says whether a build keys its objects by what their compiles
// read (target.DepCache, #2426): when $DEOX_CFLAGS names a file or a
// directory (cflagsNamePaths), or the compiler's include variables
// (target.IncludeEnv) add directories it searches.
func depKeyed() bool {
	if cflagsNamePaths(userCFlags()) {
		return true
	}
	for _, v := range target.IncludeEnv {
		if os.Getenv(v) != "" {
			return true
		}
	}
	return false
}

// includeEnvDirs are the directories the variable v of
// target.IncludeEnv adds, in its order: an empty element is the
// directory the compiler runs in, ".", as gcc documents it.
func includeEnvDirs(v string) []string {
	val := os.Getenv(v)
	if val == "" {
		return nil
	}
	var dirs []string
	for _, d := range filepath.SplitList(val) {
		if d == "" {
			d = "."
		}
		dirs = append(dirs, d)
	}
	return dirs
}

// searchDirs are the directories a build's compiles search for a
// header, in the compiler's order: cflagsSearchDirs of the flags, with
// $CPATH's after the -I's and $C_INCLUDE_PATH's after the -isystem's.
func searchDirs(flags []string) []string {
	return cflagsSearchDirs(flags, includeEnvDirs("CPATH"), includeEnvDirs("C_INCLUDE_PATH"))
}
