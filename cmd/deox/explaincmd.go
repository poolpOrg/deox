package main

import (
	"fmt"
	"io"
)

// explainCommand runs deox explain PATH: what the checker decided that
// the source does not write (SPEC §10), for the package at PATH: each
// place a value is copied where it is taken and its source stays in
// use, each parameter a body keeps and each bound a body asks with
// none written, and each function or value an adapter stands for,
// which drops what it was given after the call (#608 step 15). Each
// line says why, or the line of the body that decided it. A copy that
// is the last use of its variable is a move and is not listed.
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
			for _, nt := range info.NotesIn(d.Decl) {
				fmt.Fprintf(stdout, "%s:%d:%d: %s\n", relPath(d.File), nt.Pos.Line, nt.Pos.Col, nt.Text)
				n++
			}
		}
	}
	if n == 0 {
		fmt.Fprintln(stdout, "nothing is decided that the source does not write")
	}
	return 0
}
