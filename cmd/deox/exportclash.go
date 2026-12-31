package main

import (
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// An error of the C compiler at a place in a file, and a note of it in
// a header, gcc's and clang's alike.
var (
	ccErrorRe  = regexp.MustCompile(`^(\S+):(\d+):(\d+): error: `)
	headNoteRe = regexp.MustCompile(`^(\S+\.h:\d+):\d+: note: `)
	// clang's note of where a macro an error is in was defined.
	macroNoteRe = regexp.MustCompile(`^(\S+\.h:\d+):\d+: note: expanded from macro '([A-Za-z_]\w*)'`)
)

// preprocessArgs is a unit's compile command, argv, as its
// preprocessor's -E -dM: less -c, and less -o FILE, apart or joined,
// where -E would write the macros instead of to standard output
// (rename's review of #2361); less what writes a dependency file (-M,
// -MM, -MD, -MMD, -MG, -MP, and -MF, -MT, -MQ with their value, joined
// or apart) or clang's compilation-database entry (-MJ FILE), which
// DEOX_CFLAGS may carry and the rerun would write again (gpu's reviews
// of #2338 and #2361).
//
// A joined -o is any argument that begins -o, as both compilers read
// it: gcc 16 and clang 23 each take -openmp and -objcmt-migrate-literals
// as an output named penmp and bjcmt-migrate-literals. clang's -object,
// a link-time flag, is the one such argument that is not an output, and
// is unused at -E, so dropping it too costs nothing, where gcc would
// take it as one (bject).
func preprocessArgs(argv []string) []string {
	var pp []string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		switch a {
		case "-c", "-M", "-MM", "-MD", "-MMD", "-MG", "-MP":
			continue
		case "-o", "-MF", "-MT", "-MQ", "-MJ":
			i++
			continue
		}
		if i > 0 && (strings.HasPrefix(a, "-o") || strings.HasPrefix(a, "-MF") || strings.HasPrefix(a, "-MT") || strings.HasPrefix(a, "-MQ") || strings.HasPrefix(a, "-MJ")) {
			continue
		}
		pp = append(pp, a)
	}
	return append(pp, "-E", "-dM")
}

// ccMacros runs a failed unit's compile, argv in dir, as its
// preprocessor's -E -dM: the names the compiler's headers define as
// macros, for that target, as it saw them. A name defined as itself
// (glibc's #define stdout stdout) is not one: what C sees is the
// declaration. It is nil when the preprocessor does not run.
func ccMacros(argv []string, dir string) map[string]bool {
	if len(argv) == 0 {
		return nil
	}
	pp := preprocessArgs(argv)
	cmd := exec.Command(pp[0], pp[1:]...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	m := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(strings.TrimPrefix(line, "#define "))
		if len(f) == 0 || !strings.HasPrefix(line, "#define ") {
			continue
		}
		name := f[0]
		if j := strings.IndexByte(name, '('); j >= 0 {
			name = name[:j]
		} else if len(f) == 2 && f[1] == name {
			continue
		}
		m[name] = true
	}
	return m
}

// exportNameClash reads a failed compile of the unit whose C text is
// unit for an error at an @export's own C face: one the compiler puts
// on the export's C name where the generated code declares or defines
// it, a function or a value, whatever its words (gcc's "conflicting types for 'read'", clang's
// "at most one overload for a given name may lack the 'overloadable'
// attribute" over glibc's fortified headers). The C library's headers,
// which the generated C includes, declare that name. It returns deox's
// own message for each such export, the site sites gives and the header
// the compiler's note names, or "" when the failure is another (#2277).
// A name macros, asked once and only then, gives is a macro the headers
// define, which the export's C face is rewritten by, and is said so
// (#2331).
func exportNameClash(out, unit string, sites map[string]string, macros func() map[string]bool) string {
	src := strings.Split(unit, "\n")
	var b strings.Builder
	seen := map[string]bool{}
	var defined map[string]bool
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		m := ccErrorRe.FindStringSubmatch(line)
		if m == nil || !strings.HasSuffix(m[1], ".c") {
			continue
		}
		ln, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		if ln < 1 || ln > len(src) || col < 1 || col > len(src[ln-1]) {
			continue
		}
		rest := src[ln-1][col-1:]
		name := rest
		if j := strings.IndexFunc(rest, func(r rune) bool {
			return !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
		}); j >= 0 {
			name = rest[:j]
		}
		// The export's C name, whole, where the error points: its C face,
		// a function's (name followed by its parameters) or a value's
		// (stdout, which a header declares too). The generated code
		// names the program's own functions by their mangled names, so
		// a C name at an error's place is the export's.
		site, ok := sites[name]
		if !ok || seen[name] || name == "" {
			continue
		}
		seen[name] = true
		if defined == nil && macros != nil {
			if defined = macros(); defined == nil {
				defined = map[string]bool{}
			}
		}
		where := ""
		for _, l := range lines[i+1:] {
			if ccErrorRe.MatchString(l) {
				break
			}
			if p := macroNoteRe.FindStringSubmatch(l); p != nil && p[2] == name {
				where = " (" + p[1] + ")"
				break
			}
			if p := headNoteRe.FindStringSubmatch(l); p != nil && !defined[name] {
				where = " (" + p[1] + ")"
				break
			}
		}
		if defined[name] {
			fmt.Fprintf(&b, "%s: @export(%q) takes the name of a macro C's headers define%s, which rewrites its C face, so it cannot be compiled; choose another name (SPEC §9)\n", site, name, where)
			continue
		}
		fmt.Fprintf(&b, "%s: @export(%q) takes the name of C's %s, which the C library's headers declare%s, so its C face cannot be compiled, and a symbol of that name would be C's %s for the whole program; choose another name (SPEC §9)\n", site, name, name, where, name)
	}
	return b.String()
}
