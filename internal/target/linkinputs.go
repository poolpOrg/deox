package target

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LinkInputs names the libraries a link with args reads, as its linker
// finds them, for the key of the executable it makes (#2475): a static
// archive replaced in place, its flags the same, links another program,
// and so does an archive put ahead of the one linked before along the
// directories searched. Each -lNAME (and -l:FILE) is looked for as the
// linker looks: in the -L directories in the order given, then
// $LIBRARY_PATH's (the compiler passes them as -L after the flags'), then
// sys, the compiler's own (`cc -print-search-dirs`); in each directory
// the names its system's linker tries, a shared library before a static
// one unless the link is static there (-static, -Wl,-Bstatic). An
// archive found is named with its size, its time of last write and its
// change time, which a write sets and no program sets back, from one
// stat and no read: a large system archive costs no more than a small
// one. A shared library is named by its path alone: it is read when the
// program runs, not when it is linked. A library not found is named so,
// and one that comes to be found changes the key. An archive or object
// the link names by its path (FILE.a) is named the same way as a found
// archive.
//
// goos is the target's system, whose linker's names are tried: GNU ld's
// and lld's on ELF systems, ld64's on darwin and ios, and the PE
// linkers' on windows.
func LinkInputs(args, sys []string, goos string) string {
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
	dirs = append(dirs, sys...)
	static := false
	for _, a := range args {
		if a == "-static" {
			static = true
		}
	}
	var b strings.Builder
	statics := static
	for i := 0; i < len(args); i++ {
		a := args[i]
		if words, ok := strings.CutPrefix(a, "-Wl,"); ok {
			for _, w := range strings.Split(words, ",") {
				switch w {
				case "-Bstatic", "-dn", "-non_shared", "-static":
					statics = true
				case "-Bdynamic", "-dy", "-call_shared":
					statics = static
				}
			}
			continue
		}
		name := ""
		switch {
		case a == "-l" && i+1 < len(args):
			name = args[i+1]
			i++
		case strings.HasPrefix(a, "-l") && len(a) > 2:
			name = a[2:]
		case !strings.HasPrefix(a, "-") && (strings.HasSuffix(a, ".a") || strings.HasSuffix(a, ".lib")):
			fmt.Fprintf(&b, "file %s\x00", archiveIdentity(a))
			continue
		default:
			continue
		}
		found := findLibrary(name, dirs, statics, goos)
		if found == "" {
			fmt.Fprintf(&b, "-l%s not found\x00", name)
			continue
		}
		if isArchive(found) {
			fmt.Fprintf(&b, "-l%s %s\x00", name, archiveIdentity(found))
		} else {
			fmt.Fprintf(&b, "-l%s %s\x00", name, found)
		}
	}
	return b.String()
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

// isArchive says whether a library file is one the link copies from,
// a static archive or an import library, rather than one read when the
// program runs.
func isArchive(p string) bool {
	return strings.HasSuffix(p, ".a") || strings.HasSuffix(p, ".lib")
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
