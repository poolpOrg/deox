package main

import (
	"fmt"
	"io"
	"os"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/repl"
)

// replCommand is `deox repl`: a session read from standard input
// (docs/repl.md). Its imports resolve as those of a file of the current
// directory, so a module's packages are there as well as the standard
// library's.
func replCommand(args []string, in *os.File, out, errs io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(errs, "deox repl takes no argument; got %s\nusage: deox repl\n", args[0])
		return 2
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(errs, "deox repl: %v\n", err)
		return 1
	}
	s := repl.New(checker.Config{StdRoot: stdRoot(), Target: tgt}, dir)
	cc, why := repl.HostCompiler(cacheDir())
	if why == nil && !tgt.IsHost() {
		why = fmt.Errorf("the session runs on this machine, and -target names %s", tgt)
	}
	if why == nil {
		// The host's output is the terminal's, or the file's, as a
		// program's is.
		stdout, ok1 := out.(*os.File)
		stderr, ok2 := errs.(*os.File)
		if ok1 && ok2 {
			s.Start(cc, stdout, stderr)
		} else {
			why = fmt.Errorf("the output is not a file")
		}
	}
	fmt.Fprintln(errs, repl.Banner(why))
	repl.Run(s, in, out, errs, isTerminal(in))
	return 0
}

// isTerminal reports whether f is a terminal, where a session is typed
// and prompts are wanted, rather than a file or a pipe.
func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
