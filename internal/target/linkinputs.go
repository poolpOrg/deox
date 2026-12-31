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
	for _, in := range resolveLinks(args, sys, goos) {
		switch {
		case in.flag == "file":
			fmt.Fprintf(&b, "file %s\x00", archiveIdentity(in.path))
		case in.path == "":
			fmt.Fprintf(&b, "%s not found\x00", in.flag)
			complete = false
		case isArchive(in.path):
			fmt.Fprintf(&b, "%s %s\x00", in.flag, archiveIdentity(in.path))
		default:
			fmt.Fprintf(&b, "%s %s\x00", in.flag, in.path)
			for _, m := range scriptMembers(in.path, linkDirs(args, sys), goos) {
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

// linkDirs are the directories a link of args searches, in order.
func linkDirs(args, sys []string) []string {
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
	statics := static
	linkerWord := func(w string) {
		switch w {
		case "-Bstatic", "-dn", "-non_shared", "-static":
			statics = true
		case "-Bdynamic", "-dy", "-call_shared":
			statics = static
		}
	}
	var out []linkInput
	for i := 0; i < len(args); i++ {
		a := args[i]
		if words, ok := strings.CutPrefix(a, "-Wl,"); ok {
			for _, w := range strings.Split(words, ",") {
				linkerWord(w)
			}
			continue
		}
		if a == "-Xlinker" && i+1 < len(args) {
			linkerWord(args[i+1])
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
		case !strings.HasPrefix(a, "-") && (strings.HasSuffix(a, ".a") || strings.HasSuffix(a, ".lib") || strings.HasSuffix(a, ".o")):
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
	return strings.HasSuffix(p, ".a") || strings.HasSuffix(p, ".lib") || strings.HasSuffix(p, ".o")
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

// scriptWords are the words of a GNU ld script that name no file.
var scriptWords = map[string]bool{"GROUP": true, "INPUT": true, "AS_NEEDED": true, "OUTPUT_FORMAT": true, "SEARCH_DIR": true, "OUTPUT_ARCH": true}

// scriptMembers are the files a shared library that is a GNU ld script
// names (GROUP, INPUT, AS_NEEDED), -lNAME among them found along dirs;
// none for a library that is no script, which is a binary.
func scriptMembers(path string, dirs []string, goos string) []string {
	st, err := os.Stat(path)
	if err != nil || st.Size() > 64<<10 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.IndexByte(data, 0) >= 0 || !bytes.Contains(data, []byte("GROUP")) && !bytes.Contains(data, []byte("INPUT")) {
		return nil
	}
	text := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(data), " ")
	text = strings.NewReplacer("(", " ", ")", " ", ",", " ").Replace(text)
	var out []string
	for _, w := range strings.Fields(text) {
		switch {
		case scriptWords[w]:
		case strings.HasPrefix(w, "-l"):
			if f := findLibrary(w[2:], dirs, false, goos); f != "" {
				out = append(out, f)
			}
		case strings.Contains(w, "/"):
			out = append(out, w)
		}
	}
	return out
}

// AbsLinkArgs is args with each relative -L directory and each file
// named by its path made absolute against base, the directory the link
// runs in: the key and deox run's record then name the files the link
// read, wherever a lookup runs from.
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
		case !strings.HasPrefix(a, "-") && (strings.HasSuffix(a, ".a") || strings.HasSuffix(a, ".lib") || strings.HasSuffix(a, ".o")):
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
func LinkSearchDirs(cc, flags []string, goos string) []string {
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
	dirs := SearchDirs(run("-print-search-dirs"))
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
			dirs = append(dirs, LinkerSearchDirs(run(src, "-o", filepath.Join(tmp, "a.out"), verbose), sysroot)...)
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
	return out
}
