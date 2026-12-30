package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// An error of the C compiler at a place in a file, and a note of it in
// a header, gcc's and clang's alike.
var (
	ccErrorRe  = regexp.MustCompile(`^(\S+):(\d+):(\d+): error: `)
	headNoteRe = regexp.MustCompile(`^(\S+\.h:\d+):\d+: note: `)
)

// exportNameClash reads a failed compile of the unit whose C text is
// unit for an error at an @export's own C face: one the compiler puts
// on the export's C name where the generated code declares or defines
// it, a function or a value, whatever its words (gcc's "conflicting types for 'read'", clang's
// "at most one overload for a given name may lack the 'overloadable'
// attribute" over glibc's fortified headers). The C library's headers,
// which the generated C includes, declare that name. It returns deox's
// own message for each such export, the site sites gives and the header
// the compiler's note names, or "" when the failure is another (#2277).
func exportNameClash(out, unit string, sites map[string]string) string {
	src := strings.Split(unit, "\n")
	var b strings.Builder
	seen := map[string]bool{}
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
		where := ""
		for _, l := range lines[i+1:] {
			if ccErrorRe.MatchString(l) {
				break
			}
			if p := headNoteRe.FindStringSubmatch(l); p != nil {
				where = " (" + p[1] + ")"
				break
			}
		}
		fmt.Fprintf(&b, "%s: @export(%q) takes the name of C's %s, which the C library's headers declare%s, so its C face cannot be compiled, and a symbol of that name would be C's %s for the whole program; choose another name (SPEC §9)\n", site, name, name, where, name)
	}
	return b.String()
}
