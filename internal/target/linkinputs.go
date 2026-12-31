package target

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// LinkInputs names the libraries a link with args reads, as its linker
// finds them, for the key of the executable it makes (#2475): a static
// archive replaced in place, its flags the same, links another program,
// and so does an archive put ahead of the one linked before along the
// directories searched. Each -lNAME (and -l:FILE) is looked for as the
// linker looks: in the -L directories in the order given, then
// $LIBRARY_PATH's (the compiler passes them as -L after the flags'), then
// sys, the compiler's and the linker's own (LinkSearchDirs); in each
// directory the names its system's linker tries, a shared library before
// a static one unless the link is static there (-static, -Wl,-Bstatic or
// -Xlinker -Bstatic). An archive found is named with its size, its time
// of last write and its change time, which a write sets and no program
// sets back, from one stat and no read: a large system archive costs no
// more than a small one. A shared library is named by its path: it is
// read when the program runs, not when it is linked; one that is a
// linker script (glibc's libc.so and libm.so) is named with what it
// names in turn, so that libc_nonshared.a, an archive, is held. An
// archive or object the link names by its path (FILE.a, FILE.o) is named
// as an archive found is.
//
// The model of the linker's search is not the linker. Where it is short,
// a -l the link takes that it does not find, complete is false and the
// executable is not to be kept: linked every time, never a program of a
// library before (the leader's review of #2480). The libraries the
// compiler driver adds of its own (-lc, libgcc) are not in args, and are
// the compiler's, in its identity (CCIdentity).
//
// args must have no relative path (AbsLinkArgs). goos is the target's
// system, whose linker's names are tried: GNU ld's and lld's on ELF
// systems, ld64's on darwin and ios, and the PE linkers' on windows.
func LinkInputs(args, sys []string, goos string) (inputs string, complete bool) {
	var b strings.Builder
	complete = true
	for _, a := range linkerArgs(args) {
		if strings.HasPrefix(a, "@") {
			// A response file, the driver's or the linker's (-Wl,@FILE):
			// what it holds, a -l among it, is not read here, so the
			// link is not modelled whole (gpu's review of #2480).
			fmt.Fprintf(&b, "%s not read\x00", a)
			complete = false
		}
	}
	for _, in := range resolveLinks(args, sys, goos) {
		switch {
		case in.flag == "file" && isArchive(in.path):
			fmt.Fprintf(&b, "file %s\x00", archiveIdentity(in.path))
		case in.flag == "file":
			fmt.Fprintf(&b, "file %s\x00", in.path)
		case in.path == "":
			fmt.Fprintf(&b, "%s not found\x00", in.flag)
			complete = false
		case isArchive(in.path):
			fmt.Fprintf(&b, "%s %s\x00", in.flag, archiveIdentity(in.path))
		default:
			fmt.Fprintf(&b, "%s %s\x00", in.flag, in.path)
			members, placed := scriptMembers(in.path, linkDirs(args, sys), goos)
			if !placed {
				// A member the model does not find, which ld may: fail
				// safe, as for a -l not found (rename's review).
				fmt.Fprintf(&b, "  in it: a member not found\x00")
				complete = false
			}
			for _, m := range members {
				if isArchive(m) {
					fmt.Fprintf(&b, "  in it %s\x00", archiveIdentity(m))
				} else {
					fmt.Fprintf(&b, "  in it %s\x00", m)
				}
			}
		}
	}
	return b.String(), complete
}

// A linkInput is a library the link asks for, -lNAME or a file named by
// its path ("file"), and the file the search found for it, "" for none.
type linkInput struct {
	flag, path string
}

// linkerArgs is args as the linker gets them: each -Wl,A,B list and
// -Xlinker A split into its words, in place, the rest as written, so that
// a -L, a -l and a static toggle given to the linker directly are read
// in their order with the others (gpu's review of #2480). A word the
// driver passes on is the same flag to the linker: -L dir, -Ldir,
// --library-path=dir, -lNAME, -l:FILE, -Bstatic.
func linkerArgs(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if words, ok := strings.CutPrefix(a, "-Wl,"); ok {
			out = append(out, strings.Split(words, ",")...)
			continue
		}
		if a == "-Xlinker" && i+1 < len(args) {
			out = append(out, args[i+1])
			i++
			continue
		}
		out = append(out, a)
	}
	for i, a := range out {
		if d, ok := strings.CutPrefix(a, "--library-path="); ok {
			out[i] = "-L" + d
		} else if a == "--library-path" {
			out[i] = "-L"
		}
	}
	return out
}

// linkDirs are the directories a link of args searches, in order.
func linkDirs(args, sys []string) []string {
	args = linkerArgs(args)
	var dirs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-L" && i+1 < len(args):
			dirs = append(dirs, args[i+1])
			i++
		case strings.HasPrefix(a, "-L") && len(a) > 2:
			dirs = append(dirs, a[2:])
		}
	}
	dirs = append(dirs, filepath.SplitList(os.Getenv("LIBRARY_PATH"))...)
	return append(dirs, sys...)
}

// resolveLinks is each library args ask for, in order, with the file the
// search finds for it.
func resolveLinks(args, sys []string, goos string) []linkInput {
	dirs := linkDirs(args, sys)
	static := false
	for _, a := range args {
		if a == "-static" {
			static = true
		}
	}
	args = linkerArgs(args)
	statics := static
	var out []linkInput
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-Bstatic", "-dn", "-non_shared":
			statics = true
			continue
		case "-Bdynamic", "-dy", "-call_shared":
			statics = static
			continue
		case "-L", "-o":
			i++
			continue
		}
		name := ""
		switch {
		case a == "-l" && i+1 < len(args):
			name = args[i+1]
			i++
		case strings.HasPrefix(a, "-l") && len(a) > 2:
			name = a[2:]
		case !strings.HasPrefix(a, "-") && isLinkFile(a):
			out = append(out, linkInput{flag: "file", path: a})
			continue
		default:
			continue
		}
		out = append(out, linkInput{flag: "-l" + name, path: findLibrary(name, dirs, statics, goos)})
	}
	return out
}

// libraryNames are the files a linker tries for -lNAME in a directory,
// in its order: a shared library first unless the link is static.
func libraryNames(name string, static bool, goos string) []string {
	if file, ok := strings.CutPrefix(name, ":"); ok {
		return []string{file}
	}
	switch goos {
	case "darwin", "ios":
		// ld64 searches each directory for every form before the next
		// (-search_paths_first, its default since Xcode 4).
		if static {
			return []string{"lib" + name + ".a"}
		}
		return []string{"lib" + name + ".tbd", "lib" + name + ".dylib", "lib" + name + ".so", "lib" + name + ".a"}
	case "windows":
		if static {
			return []string{"lib" + name + ".a", name + ".lib"}
		}
		return []string{"lib" + name + ".dll.a", name + ".dll.a", "lib" + name + ".a", name + ".lib", "lib" + name + ".dll", name + ".dll"}
	}
	if static {
		return []string{"lib" + name + ".a"}
	}
	return []string{"lib" + name + ".so", "lib" + name + ".a"}
}

// findLibrary is the file the linker takes for -lNAME along dirs, ""
// when there is none.
func findLibrary(name string, dirs []string, static bool, goos string) string {
	names := libraryNames(name, static, goos)
	for _, d := range dirs {
		if d == "" {
			continue
		}
		for _, n := range names {
			p := filepath.Join(d, n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return ""
}

// isArchive says whether a library file is one the link copies from, a
// static archive, an import library or an object, rather than one read
// when the program runs.
func isArchive(p string) bool {
	for _, ext := range []string{".a", ".lib", ".o", ".obj"} {
		if strings.HasSuffix(p, ext) {
			return true
		}
	}
	return false
}

// isLinkFile says whether an argument names a file the link reads by its
// path: an archive or object (isArchive), held by its times, or a shared
// library, by its path.
func isLinkFile(p string) bool {
	if isArchive(p) {
		return true
	}
	for _, ext := range []string{".so", ".dylib", ".tbd", ".dll"} {
		if strings.HasSuffix(p, ext) || strings.Contains(p, ".so.") {
			return true
		}
	}
	return false
}

// archiveIdentity is an archive by its path, size, time of last write
// and change time (where the system keeps one), from one stat.
func archiveIdentity(p string) string {
	st, err := os.Stat(p)
	if err != nil {
		return p + " (none)"
	}
	id := fmt.Sprintf("%s %d %d", p, st.Size(), st.ModTime().UnixNano())
	if c, ok := changeTimeOf(st); ok {
		id += fmt.Sprintf(" %d", c.UnixNano())
	}
	return id
}

// memberCommands are the GNU ld script commands whose arguments name
// files; every other command's (OUTPUT_FORMAT's three names, ENTRY's
// symbol, SEARCH_DIR's directory, TARGET's format) names none.
var memberCommands = map[string]bool{"GROUP": true, "INPUT": true, "AS_NEEDED": true}

// scriptMembers are the files a shared library that is a GNU ld script
// names inside GROUP, INPUT and AS_NEEDED: a path as written, -lNAME
// found along dirs, and a bare file name found as ld finds it, in the
// script's own directory and then along dirs; none for a library that is
// no script, which is a binary. The arguments of any other command are
// not read (rename's review of #2480): taken as members, they would be
// found nowhere and keep every link on such a host out of the cache.
// placed is false when a member -lNAME or bare name is found nowhere,
// which ld may still find: the caller fails safe.
func scriptMembers(path string, dirs []string, goos string) (members []string, placed bool) {
	st, err := os.Stat(path)
	if err != nil || st.Size() > 64<<10 {
		return nil, true
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.IndexByte(data, 0) >= 0 || !bytes.Contains(data, []byte("GROUP")) && !bytes.Contains(data, []byte("INPUT")) {
		return nil, true
	}
	text := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(data), " ")
	text = strings.NewReplacer("(", " ( ", ")", " ) ", ",", " ").Replace(text)
	var out []string
	placed = true
	fields := strings.Fields(text)
	// stack holds, for each open parenthesis, whether its command's
	// arguments are members; inside is whether the innermost one's are.
	var stack []bool
	for i, w := range fields {
		inside := len(stack) > 0 && stack[len(stack)-1]
		next := ""
		if i+1 < len(fields) {
			next = fields[i+1]
		}
		switch {
		case w == "(":
			cmd := ""
			if i > 0 {
				cmd = fields[i-1]
			}
			stack = append(stack, memberCommands[cmd])
		case w == ")":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case next == "(", !inside:
			// A command's name, or an argument of a command naming no file.
		case strings.HasPrefix(w, "-l"):
			if f := findLibrary(w[2:], dirs, false, goos); f != "" {
				out = append(out, f)
			} else {
				placed = false
			}
		case strings.Contains(w, "/"):
			out = append(out, w)
		default:
			if f := findLibrary(":"+w, append([]string{filepath.Dir(path)}, dirs...), false, goos); f != "" {
				out = append(out, f)
			} else {
				placed = false
			}
		}
	}
	return out, placed
}

// AbsLinkArgs is args with each relative -L directory and each file
// named by its path made absolute against base: where deox runs, which
// relative flags are read from, as the link reads them on every system
// but macOS, whose link runs in the cache's directory and would not find
// them; the key and deox run's record then name the same files wherever
// a lookup runs from.
func AbsLinkArgs(args []string, base string) []string {
	abs := func(p string) string {
		if p == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "=") {
			return p
		}
		return filepath.Join(base, p)
	}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-L" && i+1 < len(args):
			out = append(out, a, abs(args[i+1]))
			i++
		case strings.HasPrefix(a, "-L") && len(a) > 2:
			out = append(out, "-L"+abs(a[2:]))
		case !strings.HasPrefix(a, "-") && isLinkFile(a):
			out = append(out, abs(a))
		default:
			out = append(out, a)
		}
	}
	return out
}

// SearchDirs reads the library directories of `cc -print-search-dirs`
// output: the "libraries: =" line, its directories in order.
func SearchDirs(out string) []string {
	for _, line := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(line, "libraries: ")
		if !ok {
			continue
		}
		rest = strings.TrimPrefix(rest, "=")
		var dirs []string
		for _, d := range filepath.SplitList(rest) {
			if d != "" {
				dirs = append(dirs, filepath.Clean(d))
			}
		}
		return dirs
	}
	return nil
}

var searchDirRe = regexp.MustCompile(`SEARCH_DIR\("=?([^"]*)"\)`)

// LinkerSearchDirs reads the directories a linker searches of its own,
// after the -L ones, from what it says linking verbosely: GNU ld's
// script's SEARCH_DIRs (--verbose), with sysroot before one written
// "=DIR", and ld64's "Library search paths:" (-v).
func LinkerSearchDirs(out, sysroot string) []string {
	var dirs []string
	for _, m := range searchDirRe.FindAllStringSubmatch(out, -1) {
		d := m[1]
		if strings.HasPrefix(m[0], `SEARCH_DIR("=`) && sysroot != "" {
			d = filepath.Join(sysroot, d)
		}
		dirs = append(dirs, filepath.Clean(d))
	}
	in := false
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "Library search paths:"):
			in = true
		case in && (strings.HasPrefix(line, "\t") || strings.HasPrefix(line, " ")):
			dirs = append(dirs, filepath.Clean(strings.TrimSpace(line)))
		default:
			in = false
		}
	}
	return dirs
}

// LinkSearchDirs are the directories, after the -L ones, that a link by
// cc (the compiler and its leading arguments) under flags searches: the
// compiler's (`-print-search-dirs`, which the driver passes as -L), then
// the linker's own (LinkerSearchDirs, from a probe link of an empty
// program, verbose). $LIBRARY_PATH is left out of both, LinkInputs adding
// it itself: gcc folds it into its answer (rename's review of #2480).
// None where neither says (zig cc): the -L directories alone are then
// searched, and a library found nowhere else keeps its executable out of
// the cache (LinkInputs' complete).
//
// linkerSaid is false where the linker always lists its directories and
// this one did not: ld64's -v gives a "Library search paths:" block on
// every link, its SDK's usr/lib among them, where darwin's -lm is found.
// Without it every link on such a host is held out of the cache, which
// no test would say, so the caller reports it (the leader's review of
// #2480). GNU ld's --verbose and lld's, which has no script, are not
// held to a form.
func LinkSearchDirs(cc, flags []string, goos string) (dirs []string, linkerSaid bool) {
	env := make([]string, 0, len(os.Environ()))
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "LIBRARY_PATH=") {
			env = append(env, e)
		}
	}
	run := func(args ...string) string {
		cmd := exec.Command(cc[0], append(append(append([]string{}, cc[1:]...), flags...), args...)...)
		cmd.Env = env
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	dirs = SearchDirs(run("-print-search-dirs"))
	linkerSaid = goos != "darwin" && goos != "ios"
	if tmp, err := os.MkdirTemp("", "deox-ldprobe-"); err == nil {
		defer os.RemoveAll(tmp)
		src := filepath.Join(tmp, "m.c")
		if os.WriteFile(src, []byte("int main(void) { return 0; }\n"), 0o644) == nil {
			verbose := "-Wl,--verbose"
			if goos == "darwin" || goos == "ios" {
				verbose = "-Wl,-v"
			}
			sysroot := ""
			for i, f := range flags {
				if v, ok := strings.CutPrefix(f, "--sysroot="); ok {
					sysroot = v
				} else if f == "--sysroot" && i+1 < len(flags) {
					sysroot = flags[i+1]
				}
			}
			out := run(src, "-o", filepath.Join(tmp, "a.out"), verbose)
			if strings.Contains(out, "Library search paths:") {
				linkerSaid = true
			}
			dirs = append(dirs, LinkerSearchDirs(out, sysroot)...)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out, linkerSaid
}
