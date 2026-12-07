package main

import (
	"fmt"
	"io"
)

// explainCommand runs deox explain PATH: what the checker decided that
// the source does not write (SPEC §10), for the package at PATH. Today
// that is the copies: each place a value is copied where it is taken
// and its source stays in use, with why. A copy that is the last use
// of its variable is a move and is not listed.
func explainCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] == "" || args[0][0] == '-' {
		fmt.Fprintln(stderr, "usage: deox explain PATH")
		return 2
	}
	info, errs, err := checkPackage(args[0])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(stderr, e)
		}
		fmt.Fprintf(stderr, "%d error(s)\n", len(errs))
		return 1
	}
	n := 0
	for _, p := range info.Packages {
		if !p.IsMain {
			continue
		}
		for _, d := range info.Decls[p] {
			for _, cp := range info.CopiesIn(d.Decl) {
				fmt.Fprintf(stdout, "%s:%d:%d: %s\n", relPath(d.File), cp.Pos.Line, cp.Pos.Col, cp)
				n++
			}
		}
	}
	if n == 0 {
		fmt.Fprintln(stdout, "no copy is made that keeps its source")
	}
	return 0
}
