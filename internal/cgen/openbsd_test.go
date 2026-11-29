package cgen

import (
	"regexp"
	"strings"
	"testing"
)

// TestRuntimeOpenBSDGuards holds the runtime to what OpenBSD enforces
// (docs/hardening.md, step 3), from its source, since no CI runner is
// an OpenBSD machine:
//
//   - every system call goes through the C library: pinsyscalls(2)
//     kills a process that makes one from anywhere else, and OpenBSD
//     7.5 removed syscall(2). So syscall( appears only where the
//     preprocessor is in a branch for Linux.
//   - no mapping is writable and executable: W^X refuses one unless
//     the program is linked -z wxneeded. So PROT_EXEC appears nowhere.
func TestRuntimeOpenBSDGuards(t *testing.T) {
	h, rt := Runtime()
	comment := regexp.MustCompile(`/\*.*?\*/|//.*$`)
	for name, src := range map[string]string{"deox.h": h, "deox.c": rt} {
		// The condition of each open #if, as its branch reads: an #else
		// or #elif branch is the other side of what was written.
		var conds []string
		inComment := false
		for i, line := range strings.Split(src, "\n") {
			if inComment {
				end := strings.Index(line, "*/")
				if end < 0 {
					continue
				}
				line, inComment = line[end+2:], false
			}
			line = comment.ReplaceAllString(line, "")
			if start := strings.Index(line, "/*"); start >= 0 {
				line, inComment = line[:start], true
			}
			d := strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(d, "#if"):
				conds = append(conds, d)
			case strings.HasPrefix(d, "#elif"), strings.HasPrefix(d, "#else"):
				if len(conds) > 0 {
					conds[len(conds)-1] = "else"
				}
			case strings.HasPrefix(d, "#endif"):
				if len(conds) > 0 {
					conds = conds[:len(conds)-1]
				}
			}
			if strings.Contains(line, "PROT_EXEC") {
				t.Errorf("%s:%d maps memory executable: %s", name, i+1, d)
			}
			if !regexp.MustCompile(`\bsyscall\(`).MatchString(line) {
				continue
			}
			linux := false
			for _, c := range conds {
				if strings.Contains(c, "defined(__linux__)") && !strings.Contains(c, "!defined(__linux__)") && !strings.Contains(c, "||") {
					linux = true
				}
			}
			if !linux {
				t.Errorf("%s:%d makes a system call of its own outside a branch for Linux, which OpenBSD kills the process for: %s", name, i+1, d)
			}
		}
	}
}
