package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// command describes one subcommand. The table below is the one place
// the commands are listed: usage(), `aljuna help`, the shell completions,
// the package comment of main.go and the command list of the README are
// all its text, and a test holds the last two to it.
type command struct {
	name string
	// args is the synopsis after the name; lines are what the summary
	// says, the first beside the synopsis and the rest under it.
	args  string
	lines []string
	// flags are the flags the command takes, for the completions; long
	// is the rest of `aljuna help NAME`.
	flags []string
	long  string
}

const (
	targetHelp = "-target OS/ARCH works for another platform: linux, linux-musl, darwin, openbsd, freebsd,\nnetbsd or windows on amd64 or arm64 (default: this machine, or $ALJUNA_OS/$ALJUNA_ARCH). The C compiler\nfor another target is $CC, else the mingw-w64 gcc for windows, else zig cc when zig is installed, else\nclang --target=TRIPLE; -sysroot DIR (default $ALJUNA_SYSROOT) is passed to it as --sysroot. -backend=llvm emits the user's functions\nas LLVM IR, compiled by clang."
	modeHelp   = "-fast compiles the C at -O0, with tcc when $ALJUNA_TCC names one or tcc is on PATH and $CC is\nunset, falling back to cc when tcc cannot compile it; -O (or -release) at -O2. build is -O unless told\notherwise, run and test -fast; $ALJUNA_MODE=fast or release changes that default for all three. The\nLLVM backend's builds are the same in either mode."
	jobsHelp   = "-j N (default: $ALJUNA_JOBS, else the number of processors) is how many C units are compiled at\nonce: the packages, the runtime and the IR unit of -backend=llvm."
	coverHelp  = "-cover counts the statements that run, in the package under test or, with -coverpkg, in the\npackages named (import paths, PATH/..., ./... for the module, ... for everything); -covermode=set\n(the default) records whether a block ran, count how many times. Either backend counts."
)

var commands = []command{
	{name: "tokens", args: "FILE", lines: []string{"print the token stream"}},
	{name: "parse", args: "FILE", lines: []string{"print the syntax tree"}},
	{name: "check", args: "PATH", lines: []string{"type-check the package at PATH (a file or a directory)"},
		flags: []string{"-target", "-sysroot"}, long: targetHelp},
	{name: "emit", args: "PATH", lines: []string{"print the generated C"},
		flags: []string{"-backend=c", "-backend=llvm", "-target", "-sysroot"}, long: targetHelp},
	{name: "build", args: "PATH", lines: []string{
		"compile the package at PATH to an executable (-o NAME; -g for a debugger; -profile for exact profiles)",
		"check, emit and build take -target OS/ARCH to work for another platform"},
		flags: []string{"-o", "-g", "-trimpath", "-profile", "-fast", "-O", "-release", "-j", "-cover", "-covermode=set", "-covermode=count", "-coverpkg=", "-backend=c", "-backend=llvm", "-target", "-sysroot"},
		long:  "usage: aljuna build [-g [-trimpath]] [-profile] [-fast|-O] [-j N] [-cover] [-o OUT] [-backend=c|llvm] [-target OS/ARCH] [-sysroot DIR] PATH\n\n" + modeHelp + "\n" + jobsHelp + "\n\n-g builds without optimisation and with what a debugger needs (docs/debugging.md; under\n-backend=llvm lines and names, not yet locals); -profile keeps\nframe pointers so that a profile or a task dump walks every stack. A program built with -cover\nwrites a profile into the directory $ALJUNA_COVERDIR each time it ends.\n\nThe same sources, compiler and flags give the same executable byte for byte, wherever and whenever\nit is built. A -g build names its sources where they are; -trimpath names them relative to the\nmodule's root instead, so that a debug build is the same on every machine too.\n\n" + targetHelp + "\n\n" + coverHelp},
	{name: "run", args: "PATH [ARG...]", lines: []string{"build the package at PATH into the cache and run it with the arguments"},
		flags: []string{"-fast", "-O", "-release", "-j", "-backend=c", "-backend=llvm"},
		long:  "usage: aljuna run [-fast|-O] [-j N] [-backend=c|llvm] PATH [ARG...]\n\n" + modeHelp + "\n" + jobsHelp + "\n\nThe program gets the arguments after PATH, this process's standard streams and environment, and\nits exit status is aljuna's. The executable is kept in the cache, so a second run of the same\nsources links nothing."},
	{name: "test", args: "DIR", lines: []string{
		"build the test binary of the package at DIR and run its @test functions; DIR/... for every package below DIR",
		"-cover reports the share of the package's statements the tests ran,",
		"-coverprofile=FILE writes the profile, -coverpkg=PATH,... instruments other packages"},
		flags: []string{"-v", "-bench", "-fast", "-O", "-release", "-p", "-cover", "-covermode=set", "-covermode=count", "-coverpkg=", "-coverprofile=", "-backend=c", "-backend=llvm"},
		long:  "usage: aljuna test [-v] [-bench] [-fast|-O] [-cover] [-covermode=set|count] [-coverpkg=PATH,...] [-coverprofile=FILE] [-backend=c|llvm] [-p N] DIR\n       aljuna test [flags] DIR/...\n\n-v prints each test as it runs; -bench runs the @bench functions after the tests, and builds them\nwith -O whatever the mode; -backend=llvm builds the tests with the LLVM backend.\n\n" + modeHelp + "\n\n" + coverHelp + "\n-coverprofile=FILE keeps the profile, in the format of Go's, for aljuna cover. test runs what it\nbuilds, so it takes only this machine as its target.\n\nDIR/... (or ... for the current directory) tests every package below DIR: each directory that\nholds a .aj file, but for testdata, vendor and those whose name starts with a dot or an\nunderscore. The packages are built and run -p at a time (default: the number of processors)\nand reported a line each, in order, with the output of those that failed; the last line counts\nthem, and with -cover gives the coverage of the merged profile, which -coverprofile keeps."},
	{name: "cover", args: "-func=FILE", lines: []string{"print the coverage of each function in a profile, and the total"},
		flags: []string{"-func=", "-html=", "-o"},
		long:  "usage: aljuna cover -func=FILE\n       aljuna cover -html=FILE -o OUT.html\n\nFILE is a profile written by `aljuna test -coverprofile=FILE`, or a directory of the profiles\na program built with `aljuna build -cover` wrote into $ALJUNA_COVERDIR."},
	{name: "cover", args: "-html=FILE -o OUT", lines: []string{"write a page of the sources with what ran and what did not"}},
	{name: "fmt", args: "PATH...", lines: []string{
		"rewrite the .aj files at PATH (files or directories) in the canonical style; -l lists instead,",
		"-d prints what would change as a diff, and - formats standard input to standard output"},
		flags: []string{"-l", "-check", "-d"},
		long:  "usage: aljuna fmt [-l|-check|-d] PATH...\n       aljuna fmt -\n\n-l (or -check) lists the files that are not in the canonical style and changes nothing; -d prints\nthe change to each as a unified diff. Both exit with status 1 when any file would change, so\neither is the check of a commit hook or of CI. `aljuna fmt -` reads a file from standard input and\nwrites it formatted to standard output; a syntax error goes to standard error with status 1 and\nnothing is written."},
	{name: "get", args: "DIR", lines: []string{"fetch the git dependencies of the module above DIR and write aljuna.lock and aljuna.sum"}},
	{name: "mod", args: "tidy DIR", lines: []string{
		"drop the requirements nothing imports, then fetch; mod verify DIR checks aljuna.sum;",
		"mod download fetches what aljuna.lock pins, mod vendor copies it under vendor/, mod graph and mod why PKG explain it"},
		flags: []string{"tidy", "verify", "download", "vendor", "graph", "why"},
		long:  "usage: aljuna mod (tidy|verify|download|vendor|graph) [DIR]\n       aljuna mod why PKG [DIR]\n\ntidy      drop the requirements nothing imports, then fetch (aljuna get)\nverify    hash the dependencies again, in vendor/ or in the module cache, and compare with aljuna.sum\ndownload  fetch into the module cache what aljuna.lock pins, check it against aljuna.sum, build nothing\nvendor    copy the dependencies under vendor/, from which the module is then built, offline\ngraph     print the requirement graph: MODULE REQUIRED WHERE, an edge a line\nwhy PKG   print the shortest chain of imports from the module to the package or module PKG"},
	{name: "doc", args: "PATH", lines: []string{"print the documentation of the package at PATH, or of one NAME in it; -html -o DIR writes a site"},
		flags: []string{"-all", "-html", "-o", "-target"},
		long:  "usage: aljuna doc [-all] [-target OS/ARCH] PATH [NAME]\n       aljuna doc [-all] [-target OS/ARCH] -html -o DIR PATH...\n\n-all includes what is not exported. A standard package is named by its import path, and std is\nthe whole standard library. -target documents the files another platform builds (default: this\nmachine, or $ALJUNA_OS/$ALJUNA_ARCH)."},
	{name: "prof", args: "FILE", lines: []string{"print a profile the program wrote (ALJUNA_CPUPROFILE, ALJUNA_MEMPROFILE): -tree, -collapsed, -html OUT"},
		flags: []string{"-top", "-tree", "-collapsed", "-html", "-sample"},
		long:  "usage: aljuna prof [-top N] [-tree] [-collapsed] [-html OUT] [-sample NAME] FILE"},
	{name: "lsp", lines: []string{"serve the Language Server Protocol on standard input and output"}},
	{name: "gdb-script", lines: []string{"print the path of the script that makes gdb show a program as its source reads; lldb-script for lldb"},
		flags: []string{"-print"},
		long:  "usage: aljuna gdb-script [-print]\n       aljuna lldb-script [-print]\n\nWrites the script into the cache and prints its path; -print writes the script itself to\nstandard output. A program built with -g carries gdb's script, which gdb loads when the program\nis under its auto-load safe-path; otherwise, or for any program:\n\n  gdb:   echo \"source $(aljuna gdb-script)\" >> ~/.gdbinit\n  lldb:  echo \"command script import $(aljuna lldb-script)\" >> ~/.lldbinit\n\ndocs/debugging.md says what the scripts add."},
	{name: "lldb-script", lines: []string{"the same for lldb"},
		flags: []string{"-print"},
		long:  "usage: aljuna lldb-script [-print]\n\nSee `aljuna help gdb-script`."},
	{name: "version", lines: []string{"print the version, the commit and date it was built from, and the toolchain it will use"},
		long: "usage: aljuna version\n\nAlso -version and --version. The first line is `aljuna VERSION`: the tag of a release, or the\ncommit of a build from a checkout."},
	{name: "env", args: "[NAME]", lines: []string{"print the cache directory, the standard library, the target and the C compiler in use"},
		long: "usage: aljuna env [NAME...]\n\nPrints NAME=value lines, each a setting as this run resolves it from the environment; with names,\nthe values alone, one a line."},
	{name: "clean", lines: []string{"empty the build cache; -modcache also removes the fetched dependencies"},
		flags: []string{"-modcache", "-n"},
		long:  "usage: aljuna clean [-n] [-modcache]\n\nRemoves the compiled objects, the executables, the debug sources and the unpacked standard\nlibrary from the cache directory (`aljuna env ALJUNA_CACHE`); all of it is rebuilt on demand.\n-modcache also removes the dependencies `aljuna get` fetched, which need the network to come back.\n-n prints what would be removed and removes nothing."},
	{name: "completion", args: "SHELL", lines: []string{"print a completion script for bash, zsh or fish"},
		flags: []string{"bash", "zsh", "fish"},
		long:  "usage: aljuna completion (bash|zsh|fish)\n\n  bash:  eval \"$(aljuna completion bash)\"            in ~/.bashrc\n  zsh:   aljuna completion zsh > ~/.zfunc/_aljuna      with ~/.zfunc in $fpath\n  fish:  aljuna completion fish > ~/.config/fish/completions/aljuna.fish"},
	{name: "help", args: "[COMMAND]", lines: []string{"print this list, or the flags of one command"}},
}

// commandList is the table as text: one line per command, the synopsis
// in a column and what it does beside it. It is the block of the
// package comment and of the README.
func commandList() string {
	const col = 34
	var b strings.Builder
	for _, c := range commands {
		head := "aljuna " + c.name
		if c.args != "" {
			head += " " + c.args
		}
		for i, l := range c.lines {
			if i > 0 {
				head = ""
			}
			fmt.Fprintf(&b, "%-*s %s\n", col, head, l)
		}
	}
	return b.String()
}

// usageText is what a mistaken command line is answered with.
func usageText() string {
	return "usage: aljuna COMMAND [FLAGS] [ARGUMENTS]\n\n" + commandList() + "\n`aljuna help COMMAND` or `aljuna COMMAND -h` prints the flags of a command.\n"
}

// commandHelp is the text of `aljuna help name`, "" for no such command.
func commandHelp(name string) string {
	var b strings.Builder
	found := false
	long := ""
	for _, c := range commands {
		if c.name != name {
			continue
		}
		found = true
		head := "aljuna " + c.name
		if c.args != "" {
			head += " " + c.args
		}
		b.WriteString(head + "\n")
		for _, l := range c.lines {
			b.WriteString("    " + l + "\n")
		}
		if c.long != "" {
			long = c.long
		}
	}
	if !found {
		return ""
	}
	if long != "" {
		b.WriteString("\n" + long + "\n")
	}
	return b.String()
}

// helpCommand is `aljuna help [COMMAND]`.
func helpCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stdout, usageText())
		return 0
	}
	if len(args) > 1 {
		fmt.Fprintln(stderr, "usage: aljuna help [COMMAND]")
		return 2
	}
	text := commandHelp(args[0])
	if text == "" {
		fmt.Fprintf(stderr, "aljuna help: there is no command %q; `aljuna help` lists them\n", args[0])
		return 2
	}
	fmt.Fprint(stdout, text)
	return 0
}

// isHelpFlag reports whether a is a request for help.
func isHelpFlag(a string) bool {
	return a == "-h" || a == "-help" || a == "--help"
}

// wantsHelp reports whether the arguments of a command ask for its help.
// Only the arguments of the command count: after the program of `run`,
// they are the program's.
func wantsHelp(cmd string, args []string) bool {
	for _, a := range args {
		if isHelpFlag(a) {
			return true
		}
		if cmd == "run" && !strings.HasPrefix(a, "-") {
			return false
		}
	}
	return false
}

// dispatch runs the commands that need neither a target nor a PATH, and
// answers the requests for help of all of them. It reports whether the
// command line was one of those, and the exit status.
func dispatch(args []string) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	cmd, rest := args[0], args[1:]
	if isHelpFlag(cmd) {
		return helpCommand(nil, os.Stdout, os.Stderr), true
	}
	text := commandHelp(cmd)
	if text == "" && cmd != "-version" && cmd != "--version" {
		// Before anything is read: a mistyped command is not a PATH
		// that does not exist.
		fmt.Fprintf(os.Stderr, "aljuna: there is no command %q\n\n%s", cmd, usageText())
		return 2, true
	}
	if text != "" && wantsHelp(cmd, rest) {
		fmt.Fprint(os.Stdout, text)
		return 0, true
	}
	switch cmd {
	case "help":
		return helpCommand(rest, os.Stdout, os.Stderr), true
	case "version", "-version", "--version":
		return versionCommand(rest, os.Stdout, os.Stderr), true
	}
	switch cmd {
	case "fmt":
		return formatCommand(rest, os.Stdin, os.Stdout, os.Stderr), true
	case "env":
		return envCommand(rest, os.Stdout, os.Stderr), true
	case "clean":
		return cleanCommand(rest, os.Stdout, os.Stderr), true
	case "completion":
		return completionCommand(rest, os.Stdout, os.Stderr), true
	case "run":
		return runCommand(rest), true
	case "gdb-script", "lldb-script":
		return scriptCommand(cmd, rest, os.Stdout, os.Stderr), true
	}
	return 0, false
}
